// Package ingest keeps the index in step with the cluster. It watches
// CustomResourceDefinitions to decide which kinds to follow, and follows each
// kind with one stream that is decoded straight into projections.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/kubeforge-io/planespotter/internal/kube"
)

// item is what follow needs from a decoded object.
type item interface {
	resourceVersion() string
	annotation(key string) string
}

// sink receives one resource's objects.
type sink[T any] interface {
	// prepare is called before a full sync, and before the follower waits
	// for its turn to sync: for what may take a while and needs no turn.
	prepare()
	// begin starts a full sync: everything current is about to be sent.
	begin()
	upsert(obj *T)
	remove(obj *T)
	// synced ends a full sync: anything not sent since begin no longer exists.
	synced()
	// failed reports an error; follow keeps retrying unless it returns.
	failed(err error)
	// resumed says the watch is being read again after a failure, from
	// where it stopped: nothing was missed and nothing has to be listed.
	resumed()
}

type follower[T any, P interface {
	*T
	item
}] struct {
	c        *kube.Client
	path     string // collection URL, all namespaces
	selector string // label selector, or empty
	pageSize int
	// streaming is shared by every follower of one API server: once one of
	// them learns that streaming lists are not supported, none tries again.
	streaming *atomic.Bool
	sink      sink[T]
	// slots, if set, limits how many followers sync at once: sync takes
	// one for as long as it runs, and nothing else takes or gives one.
	slots chan struct{}
	// retry is the first delay after a failure; it doubles from there.
	// Zero means one second.
	retry time.Duration
	// delay is the wait before the next attempt, and failing whether the
	// last attempt failed. Only run and what it calls touch them.
	delay   time.Duration
	failing bool
}

// maxRetry bounds the delay between attempts for anything but a refusal.
const maxRetry = time.Minute

// settled is how many first delays a watch has to live before its end is
// taken for the API server's routine: with the default of one second, five.
const settled = 5

// reached records that the API server answered, and that a watch that had
// failed is back. It does not shorten the delay: an answer is not yet a
// watch that holds.
func (f *follower[T, P]) reached(watching bool) {
	if f.failing && watching {
		f.sink.resumed()
	}
	f.failing = false
}

type listOf[T any] struct {
	Metadata struct {
		ResourceVersion string `json:"resourceVersion"`
		Continue        string `json:"continue"`
	} `json:"metadata"`
	Items []T `json:"items"`
}

type eventOf[T any] struct {
	Type   string `json:"type"`
	Object T      `json:"object"`
}

const initialEventsEnd = "k8s.io/initial-events-end"

// errResync means the watch cannot continue from where it was and the
// resource must be listed again.
var errResync = errors.New("watch expired")

// run follows the resource until the context ends or the resource is gone.
// It never lists on a timer: after the first sync it only reads its watch,
// and lists again only when the API server says the watch cannot resume.
//
// Whether the next turn starts at once is decided by what this one got done,
// not by how it ended. A watch that lived a while and was then closed, or
// refused as too old, is the API server's routine: it is resumed, or listed
// again, at once. Every other turn waits first, for a delay that doubles each
// time and starts over only after such a watch: a request that failed, a list
// that broke, and also a watch that ended as soon as it began, whether it was
// closed without a word or answered that it had expired. Each of those can
// repeat for as long as its cause lasts, and each repeat is a request to the
// API server, or a list of the whole kind.
func (f *follower[T, P]) run(ctx context.Context) {
	if f.retry <= 0 {
		f.retry = time.Second
	}
	f.delay = f.retry
	rv := ""
	for ctx.Err() == nil {
		var err error
		// listing is true for as long as this turn has not got past the
		// list: what fails then failed before there was anything to resume.
		listing := rv == ""
		if listing {
			if rv, err = f.sync(ctx); err == nil {
				f.reached(false)
				listing = false
			}
		}
		var watched time.Duration
		if err == nil {
			started := time.Now()
			rv, err = f.watch(ctx, rv, false)
			watched = time.Since(started)
		}
		// closed is a watch the server ended that can resume from rv, and
		// expired one that cannot, so the kind is listed again. Neither is
		// a failure to report: what the index holds is still served.
		closed := !listing && (err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF))
		expired := !listing && (errors.Is(err, errResync) || kube.IsStatus(err, http.StatusGone))
		switch {
		case ctx.Err() != nil:
			return
		case kube.IsStatus(err, http.StatusNotFound):
			f.sink.failed(err)
			return // the kind is gone; discovery starts a new follower if it returns
		}
		if !closed {
			rv = ""
		}
		if closed || expired {
			if watched >= settled*f.retry {
				f.delay = f.retry
				continue
			}
		} else {
			f.sink.failed(err)
			f.failing = true
		}
		wait := f.delay
		if kube.IsStatus(err, http.StatusForbidden) {
			wait = 5 * time.Minute // RBAC rarely changes; ask again, but seldom
		}
		select {
		case <-time.After(wait + time.Duration(rand.Int63n(int64(wait)/2+1))):
		case <-ctx.Done():
			return
		}
		f.delay = min(f.delay*2, maxRetry)
	}
}

// sync brings the sink to the current state and returns the resourceVersion
// to watch from. It prefers a streaming list, where one request delivers the
// state and then stays open as the watch; that request is handled here until
// the initial state is complete, then handed back to run through the returned
// resourceVersion.
func (f *follower[T, P]) sync(ctx context.Context) (string, error) {
	f.sink.prepare()
	if f.slots != nil {
		select {
		case f.slots <- struct{}{}:
			// Given back however sync ends: complete, failed, or
			// abandoned because the follower was stopped.
			defer func() { <-f.slots }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	f.sink.begin()
	if f.streaming.Load() {
		rv, err := f.watch(ctx, "", true)
		switch {
		case err == nil:
			return rv, nil
		case kube.IsStatus(err, http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusNotImplemented):
			// An API server without streaming lists rejects the request.
			f.streaming.Store(false)
		default:
			return "", err
		}
	}
	cont, rv := "", ""
	for {
		q := url.Values{"limit": {strconv.Itoa(f.pageSize)}}
		if cont != "" {
			q.Set("continue", cont)
		}
		var l listOf[T]
		if err := f.getJSON(ctx, q, &l); err != nil {
			return "", err
		}
		for i := range l.Items {
			f.sink.upsert(&l.Items[i])
		}
		rv = l.Metadata.ResourceVersion
		if cont = l.Metadata.Continue; cont == "" {
			break
		}
	}
	f.sink.synced()
	return rv, nil
}

func (f *follower[T, P]) getJSON(ctx context.Context, q url.Values, into any) error {
	if f.selector != "" {
		q.Set("labelSelector", f.selector)
	}
	resp, err := f.c.Get(ctx, f.path, q)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return tolerant(json.NewDecoder(resp.Body).Decode(into))
}

// tolerant forgives a field that has another type than the one read. The
// decoder has skipped that field and filled in the rest, which is what is
// wanted: one odd object must not stop a kind from being followed.
func tolerant(err error) error {
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) {
		return nil
	}
	return err
}

// watch reads one watch stream. With initial set it asks for a streaming
// list and returns as soon as the server marks the initial state complete;
// otherwise it reads until the stream ends. It returns the last
// resourceVersion it saw.
func (f *follower[T, P]) watch(ctx context.Context, rv string, initial bool) (string, error) {
	q := url.Values{"watch": {"true"}, "allowWatchBookmarks": {"true"}}
	if initial {
		q.Set("sendInitialEvents", "true")
		q.Set("resourceVersionMatch", "NotOlderThan")
	} else {
		q.Set("resourceVersion", rv)
	}
	if f.selector != "" {
		q.Set("labelSelector", f.selector)
	}
	resp, err := f.c.Get(ctx, f.path, q)
	if err != nil {
		return rv, err
	}
	defer resp.Body.Close()
	if !initial {
		f.reached(true)
	}
	dec := json.NewDecoder(resp.Body)
	for {
		var ev eventOf[T]
		if err := tolerant(dec.Decode(&ev)); err != nil {
			if initial {
				// A streamed list that broke part-way cannot be resumed:
				// resuming would miss whatever it had not sent yet.
				return "", fmt.Errorf("streaming list ended early: %w", err)
			}
			return rv, err
		}
		obj := P(&ev.Object)
		switch ev.Type {
		case "ADDED", "MODIFIED":
			f.sink.upsert(&ev.Object)
		case "DELETED":
			f.sink.remove(&ev.Object)
		case "BOOKMARK":
			if initial && obj.annotation(initialEventsEnd) == "true" {
				f.sink.synced()
				return obj.resourceVersion(), nil
			}
		default: // ERROR: the resourceVersion is too old, or the server gave up
			return "", errResync
		}
		if v := obj.resourceVersion(); v != "" {
			rv = v
		}
	}
}

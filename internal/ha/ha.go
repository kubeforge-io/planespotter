// Package ha lets several replicas share one set of watches. One replica
// holds a Lease and does the work; the others forward what they are asked to
// it. Nothing is replicated between them.
//
// This package holds the only write Planespotter makes to a cluster: the
// Lease in its own namespace. See "What it may do in your cluster" in the
// README.
package ha

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coordinationv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

// Options name the Lease and this replica.
type Options struct {
	Namespace string
	LeaseName string
	PodName   string
	// Address is where other replicas reach this one: its pod IP and port.
	Address string
}

// Elector says which replica leads.
type Elector struct {
	opts Options
	log  *slog.Logger
	lock *resourcelock.LeaseLock
	// leader is the address of the current leader, or "" when unknown.
	leader  atomic.Value
	leading atomic.Bool
	proxy   *httputil.ReverseProxy
}

func New(cfg *rest.Config, log *slog.Logger, o Options) (*Elector, error) {
	c, err := coordinationv1.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	e := &Elector{opts: o, log: log}
	e.leader.Store("")
	// The identity carries the address, so a standby learns where the
	// leader is from the Lease it is already watching.
	e.lock = &resourcelock.LeaseLock{
		LeaseMeta:  metav1.ObjectMeta{Namespace: o.Namespace, Name: o.LeaseName},
		Client:     c,
		LockConfig: resourcelock.ResourceLockConfig{Identity: o.PodName + "@" + o.Address},
	}
	e.proxy = &httputil.ReverseProxy{
		FlushInterval: -1, // the live stream must not be buffered
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: "http", Host: e.leader.Load().(string)})
			r.Out.Header.Set(forwardedHeader, "1")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "the leading replica did not answer: "+err.Error(), http.StatusBadGateway)
		},
	}
	return e, nil
}

// forwardedHeader marks a request one replica passed to another, so a
// request is never passed on twice while leadership is changing hands.
const forwardedHeader = "X-Planespotter-Forwarded"

// Run campaigns until the context ends. lead is called when this replica
// becomes the leader, with a context that ends when it stops leading; when
// lead returns after losing the Lease, Run returns so the process can
// restart with an empty index.
func (e *Elector) Run(ctx context.Context, lead func(context.Context)) {
	leaderelection.RunOrDie(ctx, leaderelection.LeaderElectionConfig{
		Lock:            e.lock,
		LeaseDuration:   15 * time.Second,
		RenewDeadline:   10 * time.Second,
		RetryPeriod:     2 * time.Second,
		ReleaseOnCancel: true, // on SIGTERM, hand over at once instead of letting the Lease expire
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: func(ctx context.Context) {
				e.log.Info("leading")
				e.leading.Store(true)
				lead(ctx)
			},
			OnStoppedLeading: func() {
				e.leading.Store(false)
				e.log.Info("no longer leading")
			},
			OnNewLeader: func(identity string) {
				_, addr, _ := strings.Cut(identity, "@")
				e.leader.Store(addr)
				e.log.Info("leader", "identity", identity)
			},
		},
	})
}

// Leading reports whether this replica holds the Lease.
func (e *Elector) Leading() bool { return e.leading.Load() }

// Ready reports whether this replica can answer: it leads, or it knows who does.
func (e *Elector) Ready() bool { return e.Leading() || e.leader.Load().(string) != "" }

// Handler serves with next on the leader and forwards to the leader elsewhere.
func (e *Elector) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case e.Leading():
			next.ServeHTTP(w, r)
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Planespotter is read-only", http.StatusMethodNotAllowed)
		case r.Header.Get(forwardedHeader) != "" || e.leader.Load().(string) == "" || e.leader.Load().(string) == e.opts.Address:
			w.Header().Set("Retry-After", "2")
			http.Error(w, "no replica is leading yet; try again shortly", http.StatusServiceUnavailable)
		default:
			e.proxy.ServeHTTP(w, r)
		}
	})
}

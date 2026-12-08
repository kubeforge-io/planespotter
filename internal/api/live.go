package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/kubeforge-io/planespotter/internal/index"
)

const (
	// streamInterval is how often a browser is told the index changed, at
	// most. A browser refetches what it shows on each notice, so this
	// bounds the read load one open tab can cause, whatever the churn.
	streamInterval = 2 * time.Second
	// streamKeepAlive keeps idle connections from being closed by proxies.
	streamKeepAlive = 20 * time.Second
	errorsLimit     = 200
)

// stream is a Server-Sent Events feed that says when the index has changed.
// It carries no data: the browser asks again for what it is showing. That
// keeps one code path for reading, and a reconnect needs no replay.
func stream(ix *index.Index, w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported here")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer
	last := ix.Revision()
	fmt.Fprintf(w, "retry: 3000\ndata: %d\n\n", last)
	flusher.Flush()

	tick := time.NewTicker(streamInterval)
	defer tick.Stop()
	idle := time.Now()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			switch rev := ix.Revision(); {
			case rev != last:
				last, idle = rev, time.Now()
				fmt.Fprintf(w, "data: %d\n\n", rev)
			case time.Since(idle) > streamKeepAlive:
				idle = time.Now()
				fmt.Fprint(w, ": keep-alive\n\n")
			default:
				continue
			}
			flusher.Flush()
		}
	}
}

func errorClusters(ix *index.Index, w http.ResponseWriter, _ *http.Request) {
	clusters, total := ix.Errors(errorsLimit)
	writeJSON(w, http.StatusOK, map[string]any{"clusters": clusters, "total": total})
}

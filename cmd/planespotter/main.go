// Planespotter is a read-only web UI for Crossplane.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/kubeforge-io/planespotter/internal/api"
	"github.com/kubeforge-io/planespotter/internal/ha"
	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/ingest"
	"github.com/kubeforge-io/planespotter/internal/kube"
	"github.com/kubeforge-io/planespotter/internal/ui"
)

var version = "dev"

const usage = `Planespotter is a read-only web UI for Crossplane.

Usage:
  planespotter serve [flags]   Run in a cluster, as the Helm chart does
  planespotter local [flags]   Run against a kubeconfig, serving on this machine only
  planespotter version

Run "planespotter local -h" for flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		if err := serve(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "planespotter:", err)
			os.Exit(1)
		}
	case "local":
		if err := local(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "planespotter:", err)
			os.Exit(1)
		}
	case "version", "--version":
		fmt.Println(version)
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func local(args []string) error {
	fs := flag.NewFlagSet("local", flag.ExitOnError)
	kubeconfig := fs.String("kubeconfig", "", "kubeconfig file (default: $KUBECONFIG, then ~/.kube/config)")
	kubeContext := fs.String("context", "", "kubeconfig context (default: the current context)")
	port := fs.Int("port", 8080, "port to serve on, on 127.0.0.1 only")
	qps := fs.Float64("qps", 50, "API server requests per second, at most")
	fs.Parse(args)

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, cluster, err := kube.ConfigFromKubeconfig(*kubeconfig, *kubeContext)
	if err != nil {
		return err
	}
	client, err := kube.New(cfg, kube.Options{QPS: *qps, Burst: int(*qps) * 2})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ix := index.New()
	go ingest.New(client, ix, log, ingest.Options{}).Run(ctx)
	log.Info("serving", "url", "http://"+ln.Addr().String(), "cluster", cluster, "version", version)
	return run(ctx, ln, api.LocalOnly(api.New(ix, client, ui.Files(), api.Info{Version: version, Cluster: cluster})))
}

// serve runs in a pod. With --leader-elect, replicas share one set of
// watches: the one holding the Lease ingests and answers, the others forward
// to it.
// memoryLimitEnv carries the container's memory limit in bytes; the chart
// sets it from the pod's own limit.
const memoryLimitEnv = "PLANESPOTTER_MEMORY_LIMIT"

// runtimeLimit is the limit the Go runtime is given for a container limit:
// a tenth under it. The runtime then collects harder as it gets close,
// before the kernel, which also counts memory the runtime does not know of
// (socket buffers, the page cache, the binary itself), ends the container.
// Zero means no limit is set: there is none to follow, the value is not a
// number of bytes, or GOMEMLIMIT says what the limit should be.
func runtimeLimit(container, gomemlimit string) int64 {
	n, err := strconv.ParseInt(container, 10, 64)
	if err != nil || n <= 0 || gomemlimit != "" {
		return 0
	}
	return n / 10 * 9
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("listen", ":8080", "address to serve on")
	qps := fs.Float64("qps", 50, "API server requests per second, at most")
	cluster := fs.String("cluster-name", "", "name shown in the UI")
	elect := fs.Bool("leader-elect", false, "share one set of watches between replicas through a Lease")
	lease := fs.String("lease-name", "planespotter", "name of the Lease, in the pod's namespace")
	kubeconfig := fs.String("kubeconfig", "", "for development: use this kubeconfig instead of the pod's ServiceAccount")
	fs.Parse(args)

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if n := runtimeLimit(os.Getenv(memoryLimitEnv), os.Getenv("GOMEMLIMIT")); n > 0 {
		debug.SetMemoryLimit(n)
	}
	cfg, err := kube.ConfigInCluster()
	if *kubeconfig != "" {
		cfg, _, err = kube.ConfigFromKubeconfig(*kubeconfig, "")
	}
	if err != nil {
		return err
	}
	client, err := kube.New(cfg, kube.Options{QPS: *qps, Burst: int(*qps) * 2})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ix := index.New()
	app := api.New(ix, client, ui.Files(), api.Info{Version: version, Cluster: *cluster})
	ingester := ingest.New(client, ix, log, ingest.Options{})
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	// ready says whether this pod should receive traffic.
	ready := func() bool { return ix.Status().State == "ready" }
	// released is closed once the Lease, if any, has been given up.
	released := make(chan struct{})

	if *elect {
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		el, err := ha.New(cfg, log, ha.Options{Namespace: os.Getenv("POD_NAMESPACE"), LeaseName: *lease,
			PodName: os.Getenv("POD_NAME"), Address: net.JoinHostPort(os.Getenv("POD_IP"), port)})
		if err != nil {
			return err
		}
		go func() {
			defer close(released)
			el.Run(ctx, func(leading context.Context) {
				ingester.Run(leading)
			})
			// Leadership ended. The index may be stale and its watches are
			// gone, so start again clean rather than repair in place.
			stop()
		}()
		// A standby is ready as soon as it knows the leader: it forwards.
		// A leader is ready at once too, and shows its sync progress,
		// because after a failover there is nobody better to ask.
		ready = el.Ready
		mux.Handle("/", el.Handler(app))
	} else {
		close(released)
		go ingester.Run(ctx)
		mux.Handle("/", app)
	}
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
	})
	log.Info("serving", "address", ln.Addr().String(), "version", version, "leaderElect", *elect)
	err = run(ctx, ln, mux)
	// Exiting before the Lease is released would make the next leader wait
	// for it to expire.
	select {
	case <-released:
	case <-time.After(5 * time.Second):
	}
	return err
}

func run(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		// Requests in flight get to finish. Event streams never do, so
		// after the grace period whatever is left is closed.
		shut, cancel := context.WithTimeout(context.Background(), drainTimeout)
		defer cancel()
		if srv.Shutdown(shut) != nil {
			srv.Close()
		}
	}()
	// Serve returns as soon as Shutdown begins, not when it is done.
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-drained
	return nil
}

// drainTimeout is how long requests in flight have to finish at shutdown.
// The chart's termination grace period is longer.
var drainTimeout = 5 * time.Second

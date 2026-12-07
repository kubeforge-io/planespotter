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
	"strconv"
	"syscall"
	"time"

	"github.com/kubeforge-io/planespotter/internal/api"
	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/ingest"
	"github.com/kubeforge-io/planespotter/internal/kube"
	"github.com/kubeforge-io/planespotter/internal/ui"
)

var version = "dev"

const usage = `Planespotter is a read-only web UI for Crossplane.

Usage:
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Local mode has no authentication, so it listens on loopback only.
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	ix := index.New()
	go ingest.New(client, ix, log, ingest.Options{}).Run(ctx)

	srv := &http.Server{Handler: api.New(ix, ui.Files(), api.Info{Version: version, Cluster: cluster}),
		ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Info("serving", "url", "http://"+ln.Addr().String(), "cluster", cluster, "version", version)
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

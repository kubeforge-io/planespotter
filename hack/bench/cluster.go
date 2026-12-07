package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// runCluster starts kube-apiserver and etcd with envtest, writes an admin
// kubeconfig and blocks until it is signalled. There are no nodes, no
// controllers and no Crossplane: the harness only needs an API server that
// stores and serves objects.
func runCluster(args []string) error {
	fs := flag.NewFlagSet("cluster", flag.ExitOnError)
	out := fs.String("kubeconfig-out", "bench.kubeconfig", "where to write the admin kubeconfig")
	dataDir := fs.String("data-dir", "", "etcd data directory; if set it survives a restart, so a filled cluster can be reused")
	watchList := fs.Bool("watch-list", true, "enable the WatchList feature gate on the API server")
	fs.Parse(args)

	env := &envtest.Environment{}
	// 50k upjet-sized objects are roughly 1 GiB before compaction; the default
	// 2 GiB etcd quota is too close for comfort.
	env.ControlPlane.Etcd = &envtest.Etcd{DataDir: *dataDir}
	env.ControlPlane.Etcd.Configure().Set("quota-backend-bytes", "17179869184")
	if *watchList {
		env.ControlPlane.GetAPIServer().Configure().Set("feature-gates", "WatchList=true")
	}
	cfg, err := env.Start()
	if err != nil {
		return err
	}
	defer env.Stop()

	kc := clientcmdapi.NewConfig()
	kc.Clusters["bench"] = &clientcmdapi.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	kc.AuthInfos["admin"] = &clientcmdapi.AuthInfo{ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData}
	kc.Contexts["bench"] = &clientcmdapi.Context{Cluster: "bench", AuthInfo: "admin"}
	kc.CurrentContext = "bench"
	if err := clientcmd.WriteToFile(*kc, *out); err != nil {
		return err
	}
	fmt.Printf("cluster up at %s, kubeconfig %s\n", cfg.Host, *out)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	return nil
}

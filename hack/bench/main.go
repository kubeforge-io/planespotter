// Command bench runs the Planespotter M0 measurements. Each subcommand is one
// experiment and prints a JSON result; run.sh runs them all in order.
//
//	bench cluster   start a throwaway kube-apiserver and etcd (envtest)
//	bench bytes     bytes per object, full and stripped
//	bench ingest    one ingestion strategy: time, memory, API requests
//	bench graph     health rollup and subtree reads, in memory vs SQLite
//	bench query     filtered, faceted lists, in memory vs SQLite
//	bench store     snapshot and history costs in SQLite
//	bench ssar      cost of one SelfSubjectAccessReview per kind
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: bench cluster|bytes|ingest|graph|query|store|ssar [flags]")
		os.Exit(2)
	}
	cmds := map[string]func([]string) error{
		"cluster": runCluster,
		"bytes":   runBytes,
		"ingest":  runIngest,
		"graph":   runGraph,
		"query":   runQuery,
		"store":   runStore,
		"ssar":    runSSAR,
	}
	fn, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "bench: unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
	if err := fn(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

// emit prints a result as indented JSON and, if out is set, writes it there.
func emit(out string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	if out == "" {
		return nil
	}
	return os.WriteFile(out, append(b, '\n'), 0o644)
}

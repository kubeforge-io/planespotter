package main

import (
	"context"
	"flag"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

type ssarResult struct {
	Kinds        int     `json:"kinds"`
	SequentialMs float64 `json:"sequential_ms"`
	Parallel16Ms float64 `json:"parallel_16_ms"`
	PerReviewMs  float64 `json:"per_review_ms"`
}

// runSSAR measures the startup access check: one SelfSubjectAccessReview per
// discovered kind, asking whether this identity may list it.
func runSSAR(args []string) error {
	fs := flag.NewFlagSet("ssar", flag.ExitOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to the kubeconfig")
	out := fs.String("out", "", "write the JSON result to this file")
	fs.Parse(args)
	cfg, _, err := loadConfig(*kubeconfig)
	if err != nil {
		return err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx := context.Background()
	targets, err := discover(ctx, dyn)
	if err != nil {
		return err
	}
	review := func(i int) error {
		t := targets[i]
		_, err := cs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authv1.SelfSubjectAccessReview{
			Spec: authv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authv1.ResourceAttributes{
				Group: t.GVR.Group, Version: t.GVR.Version, Resource: t.GVR.Resource, Verb: "list"}},
		}, metav1.CreateOptions{})
		return err
	}
	res := ssarResult{Kinds: len(targets)}
	start := time.Now()
	if err := parallelDo(1, len(targets), review); err != nil {
		return err
	}
	res.SequentialMs = float64(time.Since(start).Milliseconds())
	res.PerReviewMs = round(res.SequentialMs / float64(len(targets)))
	start = time.Now()
	if err := parallelDo(16, len(targets), review); err != nil {
		return err
	}
	res.Parallel16Ms = float64(time.Since(start).Milliseconds())
	return emit(*out, res)
}

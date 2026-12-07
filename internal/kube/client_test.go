package kube

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"k8s.io/client-go/rest"
)

func TestSecretsAreRefusedBeforeAnyRequest(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	c, err := New(&rest.Config{Host: srv.URL}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/v1/secrets", "/api/v1/namespaces/team-a/secrets", "/api/v1/namespaces/team-a/secrets/db", "/api/v1/secrets/"} {
		if _, err := c.Get(context.Background(), p, nil); !errors.Is(err, ErrSecret) {
			t.Errorf("%s: got %v", p, err)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached the server", hits.Load())
	}
	// A namespace that happens to be called "secrets" is not a Secret.
	for _, p := range []string{"/api/v1/namespaces/secrets/configmaps", "/apis/secrets.crossplane.io/v1alpha1/storeconfigs"} {
		resp, err := c.Get(context.Background(), p, nil)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		resp.Body.Close()
	}
}

func TestOnlyGETIsSent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
	}))
	defer srv.Close()
	c, _ := New(&rest.Config{Host: srv.URL}, Options{})
	resp, err := c.Get(context.Background(), "/apis/example.org/v1/things", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestThrottledRequestIsRetried(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()
	c, _ := New(&rest.Config{Host: srv.URL}, Options{})
	resp, err := c.Get(context.Background(), "/apis/example.org/v1/things", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if n.Load() != 3 {
		t.Errorf("%d attempts", n.Load())
	}
}

func TestForbiddenIsAStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	c, _ := New(&rest.Config{Host: srv.URL}, Options{})
	if _, err := c.Get(context.Background(), "/apis/example.org/v1/things", nil); !IsStatus(err, http.StatusForbidden) {
		t.Errorf("got %v", err)
	}
}

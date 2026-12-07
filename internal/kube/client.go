// Package kube is Planespotter's only door to the Kubernetes API, and it
// opens one way. The client can issue GET requests and nothing else: there is
// no method here that creates, changes or deletes anything, so no bug
// elsewhere in the program can turn into a write.
package kube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// ErrSecret is returned for any request that would read a Secret.
var ErrSecret = errors.New("kube: reading Secrets is not allowed")

// StatusError is a non-200 answer from the API server.
type StatusError struct {
	Code int
	Path string
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("GET %s: %d %s", e.Path, e.Code, strings.TrimSpace(e.Body))
}

// IsStatus reports whether err is a StatusError with one of the codes.
func IsStatus(err error, codes ...int) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	for _, c := range codes {
		if se.Code == c {
			return true
		}
	}
	return false
}

// Client issues GET requests against one API server.
type Client struct {
	hc   *http.Client
	base string
	lim  *rate.Limiter
}

// Options tune the client.
type Options struct {
	// QPS and Burst limit how fast requests are started. Open watches do not
	// count once they are established.
	QPS   float64
	Burst int
}

// New builds a client from a rest.Config, which carries the credentials:
// a ServiceAccount token in a cluster, a kubeconfig user on a laptop.
func New(cfg *rest.Config, o Options) (*Client, error) {
	cfg = rest.CopyConfig(cfg)
	cfg.Timeout = 0 // watches are long-lived; requests are bounded by their context
	cfg.UserAgent = "planespotter"
	hc, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	if o.QPS <= 0 {
		o.QPS = 50
	}
	if o.Burst <= 0 {
		o.Burst = 100
	}
	return &Client{hc: hc, base: strings.TrimRight(cfg.Host, "/"), lim: rate.NewLimiter(rate.Limit(o.QPS), o.Burst)}, nil
}

// ConfigFromKubeconfig loads a kubeconfig the way kubectl does: the given
// path or $KUBECONFIG or ~/.kube/config, and the given or current context.
func ConfigFromKubeconfig(path, kubeContext string) (*rest.Config, string, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = path
	cc := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: kubeContext})
	cfg, err := cc.ClientConfig()
	if err != nil {
		return nil, "", err
	}
	name := kubeContext
	if raw, err := cc.RawConfig(); err == nil && name == "" {
		name = raw.CurrentContext
	}
	return cfg, name, nil
}

// ConfigInCluster loads the ServiceAccount configuration of the pod.
func ConfigInCluster() (*rest.Config, error) { return rest.InClusterConfig() }

// maxThrottleRetries bounds how long Get waits out 429 responses.
const maxThrottleRetries = 120

// Get issues one GET. The caller closes the body. A 429 is the API server
// asking for patience, usually while it fills its own cache, so Get waits for
// the interval the server names and tries again.
func (c *Client) Get(ctx context.Context, path string, q url.Values) (*http.Response, error) {
	if isSecretPath(path) {
		return nil, ErrSecret
	}
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	for attempt := 0; ; attempt++ {
		if err := c.lim.Wait(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := c.hc.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests || attempt == maxThrottleRetries {
			return nil, &StatusError{Code: resp.StatusCode, Path: path, Body: string(body)}
		}
		wait := time.Second
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = time.Duration(s) * time.Second
		}
		wait += time.Duration(rand.Int63n(int64(wait)/4 + 1)) // jitter, so kinds do not retry in step
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// isSecretPath reports whether a path addresses core/v1 Secrets, as a
// collection or a single object, in one namespace or all of them.
func isSecretPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/v1/")
	if !ok {
		return false
	}
	seg := strings.Split(strings.Trim(rest, "/"), "/")
	if len(seg) >= 3 && seg[0] == "namespaces" {
		seg = seg[2:]
	}
	return len(seg) > 0 && seg[0] == "secrets"
}

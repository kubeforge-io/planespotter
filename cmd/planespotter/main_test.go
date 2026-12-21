package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// A request that is being answered when the process is told to stop gets
// its answer.
func TestShutdownLetsRequestsFinish(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		time.Sleep(150 * time.Millisecond)
		w.Write([]byte("whole answer"))
	})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, ln, h) }()

	got := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			got <- err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		got <- string(b)
	}()
	<-started
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not return")
	}
	// run has returned, which is when the process would exit: the answer
	// must already be with the client.
	select {
	case body := <-got:
		if body != "whole answer" {
			t.Errorf("the request got %q", body)
		}
	case <-time.After(time.Second):
		t.Error("run returned before the request was answered")
	}
}

func TestRuntimeLimitLeavesRoomUnderTheContainers(t *testing.T) {
	for _, c := range []struct {
		container, gomemlimit string
		want                  int64
	}{
		{"536870912", "", 483183819}, // 512Mi: a tenth is left to what the runtime does not count
		{"536870912", "400MiB", 0},   // GOMEMLIMIT is the operator's own choice, and stays
		{"", "", 0},                  // outside the chart there is no limit to follow
		{"0", "", 0},                 // a container without a limit
		{"512Mi", "", 0},             // not a number of bytes
		{"9223372036854775807", "", 8301034833169298220},
	} {
		if got := runtimeLimit(c.container, c.gomemlimit); got != c.want {
			t.Errorf("container limit %q, GOMEMLIMIT %q: %d, want %d", c.container, c.gomemlimit, got, c.want)
		}
	}
}

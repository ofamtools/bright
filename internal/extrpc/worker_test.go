package extrpc

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestPoolGivesTheSameWorkerBackUntilItsTimeIsOver(t *testing.T) {
	ctx, p := context.Background(), NewPool()
	defer p.Close()
	cfg := ClientConfig{Binary: "o-none", Args: []string{"a"}}
	take := func(id string, cfg ClientConfig) *Worker {
		t.Helper()
		w, err := p.Take(ctx, id, cfg, false)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := take("one", cfg)
	p.Put(w, time.Hour)
	if take("two", cfg) == w || take("one", ClientConfig{Binary: "o-none", Args: []string{"b"}}) == w {
		t.Fatal("another page or other arguments got the worker")
	}
	if take("one", cfg) != w {
		t.Fatal("the same page got another worker")
	}

	p.Put(w, time.Hour)
	shut := cfg
	shut.Gate = func(context.Context, string, []string) error { return io.EOF }
	if _, err := p.Take(ctx, "one", shut, false); err == nil || take("one", cfg) == w {
		t.Fatalf("a gate that is shut must refuse and end the warm worker: %v", err)
	}

	for _, ttl := range []time.Duration{0, time.Millisecond} {
		w = take("one", cfg)
		p.Put(w, ttl)
		for end := time.Now().Add(5 * time.Second); w.Alive(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("still there after %v", ttl)
			}
		}
	}
}

func TestClientClosesInTheMiddleOfACall(t *testing.T) {
	asked, never := make(chan struct{}), make(chan struct{})
	defer close(never)
	cl := startFakeServeBright(t, func(RPCRequest) RPCResponse { close(asked); <-never; return RPCResponse{} })
	done := make(chan error, 1)
	go func() { _, err := cl.Spec(context.Background()); done <- err }()
	<-asked
	if !cl.Alive() { // must not wait for the call
		t.Fatal("not alive while it works")
	}
	_ = cl.Close()
	select {
	case err := <-done:
		if err == nil || cl.Alive() {
			t.Fatalf("err %v, alive %v", err, cl.Alive())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the call went on after Close")
	}
}

package extrpc

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Pool keeps the workers of pages that were left, so that coming back starts no new process.
type Pool struct {
	mu     sync.Mutex
	idle   map[string]*Worker
	timers map[string]*time.Timer
}

func NewPool() *Pool { return &Pool{idle: map[string]*Worker{}, timers: map[string]*time.Timer{}} }

// Take is the idle worker of the same page, binary and arguments, or a new one. The gate is asked
// for both: a tool that became off limits does not go on, and its idle worker ends.
func (p *Pool) Take(ctx context.Context, pageID string, cfg ClientConfig, inline bool) (*Worker, error) {
	key := strings.Join(append([]string{pageID, cfg.Binary, fmt.Sprint(inline)}, cfg.Args...), "\x00")
	w := p.remove(key)
	if cfg.Gate != nil {
		if err := cfg.Gate(ctx, cfg.Binary, cfg.Args); err != nil {
			if w != nil {
				w.Drop()
			}
			return nil, err
		}
	}
	if w != nil {
		if w.Alive() {
			w.Return()
			return w, nil
		}
		w.Drop()
	}
	return NewWorker(key, cfg, inline), nil
}

// Put takes back the worker of a page that was left. It ends after ttl, or at once if that is zero.
func (p *Pool) Put(w *Worker, ttl time.Duration) {
	w.Leave()
	key := w.Key()
	if ttl <= 0 || key == "" || !w.Alive() {
		w.End()
		return
	}
	old := p.remove(key)
	p.mu.Lock()
	p.idle[key], p.timers[key] = w, time.AfterFunc(ttl, func() { p.expire(key, w) })
	p.mu.Unlock()
	if old != nil {
		old.End()
	}
}

func (p *Pool) remove(key string) *Worker {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.idle[key]
	if w != nil {
		p.timers[key].Stop()
		delete(p.idle, key)
		delete(p.timers, key)
	}
	return w
}

func (p *Pool) expire(key string, w *Worker) {
	p.mu.Lock()
	same := p.idle[key] == w
	if same {
		delete(p.idle, key)
		delete(p.timers, key)
	}
	p.mu.Unlock()
	if same { // else it was taken in the meantime
		w.End()
	}
}

// Close ends all idle workers and waits for them. The pool can be used again.
func (p *Pool) Close() {
	p.mu.Lock()
	idle := p.idle
	for _, t := range p.timers {
		t.Stop()
	}
	p.idle, p.timers = map[string]*Worker{}, map[string]*time.Timer{}
	p.mu.Unlock()
	for _, w := range idle {
		_ = w.Close()
	}
}

package daemon

import (
	"bytes"
	"errors"
	"sync"

	"ofam.dev/mabuchii/internal/mux"
)

// KeyQueue serializes one window's keys, paste boundaries and verbatim paste
// payloads. The worker owns the connection. It exits whenever the FIFO empties.
type KeyQueue struct {
	mu      sync.Mutex
	pending []func() error
	running bool
	closed  bool
	workers sync.WaitGroup
	input   *Client
}

// Send copies the decoder's bytes before returning. send also runs any
// old-daemon fallback on the same pipe, before the next key.
func (q *KeyQueue) Send(backend mux.Backend, paneID string, raw []byte, send func(mux.Backend, string, []byte) error, failed func(error)) error {
	if backend == nil {
		return errors.New("no pane backend")
	}
	if !backend.IsRemote() {
		return send(backend, paneID, raw)
	}
	data := bytes.Clone(raw)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return errors.New("daemon client detached")
	}
	if client, ok := backend.(*Client); ok {
		if q.input == nil {
			q.input = client.inputConnection()
		}
		backend = q.input
	}
	q.pending = append(q.pending, func() error {
		err := send(backend, paneID, data)
		if err != nil && failed != nil {
			failed(err)
		}
		return err
	})
	if !q.running {
		q.running = true
		q.workers.Go(q.run)
	}
	return nil
}

func (q *KeyQueue) run() {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		next := q.pending[0]
		q.pending[0] = nil
		q.pending = q.pending[1:]
		q.mu.Unlock()
		if err := next(); err != nil {
			// A stalled daemon must not cost a timeout per queued key on exit.
			q.mu.Lock()
			if q.closed {
				q.pending = nil
			}
			q.mu.Unlock()
		}
	}
}

// Close drains accepted keys until completion or the first failure, then detaches.
func (q *KeyQueue) Close() {
	q.mu.Lock()
	q.closed = true
	input := q.input
	q.mu.Unlock()
	q.workers.Wait()
	if input != nil {
		_ = input.Detach()
	}
}

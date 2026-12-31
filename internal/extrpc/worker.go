package extrpc

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// Call names the call that a Reply answers.
type Call string

const (
	CallStart Call = "start" // the tool could not be started
	CallSpec  Call = "page.spec"
	CallRead  Call = "page.read"
	CallDo    Call = "page.do"
	CallSync  Call = "host.sync"
)

// Reply is what came of one call. Only the part that Call names is filled.
type Reply struct {
	Call   Call
	Spec   PageSpec
	Read   ReadResult
	Action ActionResult
	Err    error
}

// job is one call that waits for its turn. Visit and read say whom its reply is for.
type job struct {
	call        Call
	due         time.Time
	visit, read uint64
	run         func(context.Context, *Client) Reply
}

// Worker owns one tool process and makes its calls one after another, away from the goroutine that
// asks. Replies wait in it until they are taken. An inline worker makes each call before Ask
// returns, for owners who switched the background calls off.
type Worker struct {
	mu                            sync.Mutex
	key                           string
	cfg                           ClientConfig
	client                        *Client
	inline                        bool // never changes
	running, warm, ending, closed bool
	synced                        bool // the tool has keys of ours
	visit, reads                  uint64
	queue                         []job
	replies                       []Reply
	readyAt                       time.Time
}

// NewWorker starts nothing yet: the first call does.
func NewWorker(key string, cfg ClientConfig, inline bool) *Worker {
	return &Worker{key: key, cfg: cfg, inline: inline}
}

// NewAttachedWorker works with a client that runs already. No pool keeps it.
func NewAttachedWorker(c *Client, inline bool) *Worker { return &Worker{client: c, inline: inline} }

func (w *Worker) AskSpec() {
	w.ask(CallSpec, 0, func(ctx context.Context, c *Client) (r Reply) { r.Spec, r.Err = c.Spec(ctx); return r })
}

// AskRead takes the place of every read before it: one that still waits is not made, and the reply
// of one under way is dropped. It is made after wait, unless another read comes first.
func (w *Worker) AskRead(p ReadParams, wait time.Duration) {
	w.ask(CallRead, wait, func(ctx context.Context, c *Client) (r Reply) { r.Read, r.Err = c.Read(ctx, p); return r })
}
func (w *Worker) AskDo(req ActionRequest) {
	w.ask(CallDo, 0, func(ctx context.Context, c *Client) (r Reply) { r.Action, r.Err = c.Do(ctx, req); return r })
}

// AskSync has no reply. A message without keys is only sent to take back earlier ones: a warm tool
// still has those.
func (w *Worker) AskSync(msg HostSyncMessage) {
	w.mu.Lock()
	given := len(msg.Bindings) > 0 || len(msg.Theme) > 0
	needed := given || w.synced
	w.synced = given
	w.mu.Unlock()
	if !needed {
		return
	}
	w.ask(CallSync, 0, func(ctx context.Context, c *Client) Reply { return Reply{Err: c.Sync(ctx, msg)} })
}

func (w *Worker) ask(call Call, wait time.Duration, run func(context.Context, *Client) Reply) {
	if w.inline {
		wait = 0
	}
	w.mu.Lock()
	if w.closed || w.ending {
		w.mu.Unlock()
		return
	}
	if call == CallRead {
		w.reads++
		w.queue = slices.DeleteFunc(w.queue, func(j job) bool { return j.call == CallRead })
	}
	w.queue = append(w.queue, job{call: call, due: time.Now().Add(wait), visit: w.visit, read: w.reads, run: run})
	w.mu.Unlock()
	w.pump()
}

func (w *Worker) pump() {
	if w.inline {
		w.work()
	} else {
		go w.work()
	}
}

// work makes the calls that are due. Only one goroutine at a time does it.
func (w *Worker) work() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		return
	}
	w.running = true
	for !w.closed {
		now := time.Now()
		i := slices.IndexFunc(w.queue, func(j job) bool { return !j.due.After(now) })
		if i < 0 {
			break
		}
		j := w.queue[i]
		w.queue = slices.Delete(w.queue, i, i+1)
		w.mu.Unlock()
		r := w.perform(j)
		w.mu.Lock()
		w.keep(j, r)
	}
	w.running = false
	if w.closed {
		return
	}
	if len(w.queue) > 0 { // only a read that waits for the end of the typing
		time.AfterFunc(time.Until(w.queue[0].due), w.work)
	} else if w.ending {
		c := w.client
		w.closed, w.client = true, nil
		if c != nil {
			w.mu.Unlock()
			_ = c.Close()
			w.mu.Lock()
		}
	}
}

func (w *Worker) perform(j job) Reply {
	c, err := w.connect()
	if err != nil {
		return Reply{Call: CallStart, Err: err}
	}
	r := j.run(context.Background(), c)
	if r.Err != nil && j.call == CallSpec && w.forget(c) {
		return w.perform(j)
	}
	r.Call = j.call
	return r
}

// connect is the running client, or a new one.
func (w *Worker) connect() (*Client, error) {
	w.mu.Lock()
	c, cfg, closed := w.client, w.cfg, w.closed
	w.mu.Unlock()
	if closed {
		return nil, errors.New("extrpc: worker closed")
	}
	if c != nil {
		return c, nil
	}
	c, err := Start(context.Background(), cfg)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	if closed = w.closed; !closed {
		w.client = c
	}
	w.mu.Unlock()
	if closed { // while it started
		_ = c.Close()
		return nil, errors.New("extrpc: worker closed")
	}
	return c, nil
}

// forget ends a warm client that does not answer any more: its tool may have ended while nobody
// looked. It says whether a fresh one is worth a try.
func (w *Worker) forget(c *Client) bool {
	w.mu.Lock()
	stale := w.warm && !w.closed
	if stale {
		w.warm, w.client = false, nil
	}
	w.mu.Unlock()
	if stale {
		_ = c.Close()
	}
	return stale
}

// keep saves a reply, if the page that asked for it still waits for it. It needs the lock.
func (w *Worker) keep(j job, r Reply) {
	switch {
	case r.Call == CallStart:
		w.closed, w.queue = true, nil
	case r.Call == CallSync, j.visit != w.visit, r.Call == CallRead && j.read != w.reads:
		return
	case r.Call == CallSpec:
		w.warm = false
	}
	w.replies, w.readyAt = append(w.replies, r), time.Now()
}

// Replies hands over what came in since the last time.
func (w *Worker) Replies() (out []Reply) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out, w.replies, w.readyAt = w.replies, nil, time.Time{}
	return out
}

// ReadyAt is when the newest reply that nobody took came in, or zero.
func (w *Worker) ReadyAt() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.readyAt }

// Alive is also true while the tool has yet to start.
func (w *Worker) Alive() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.closed && !w.ending && (w.client == nil || w.client.Alive())
}
func (w *Worker) Key() string { return w.key }

// Leave ends a visit: what only the page wanted is dropped, actions that wait are still made.
func (w *Worker) Leave() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.visit++
	w.replies, w.readyAt = nil, time.Time{}
	w.queue = slices.DeleteFunc(w.queue, func(j job) bool { return j.call == CallRead || j.call == CallSpec })
}

// Return begins another visit. If the first spec fails now, the tool is started again once.
func (w *Worker) Return() { w.mu.Lock(); w.warm = true; w.mu.Unlock() }

// End closes the worker after the calls that still wait.
func (w *Worker) End() { w.mu.Lock(); w.ending = true; w.mu.Unlock(); w.pump() }

// Drop closes the worker now. Only an inline one waits until the tool is gone.
func (w *Worker) Drop() {
	if w.inline {
		_ = w.Close()
	} else {
		go func() { _ = w.Close() }()
	}
}

// Close ends the tool, also in the middle of a call, and waits until it is gone.
func (w *Worker) Close() error {
	w.mu.Lock()
	c := w.client
	w.closed, w.client, w.queue = true, nil, nil
	w.mu.Unlock()
	if c != nil {
		return c.Close()
	}
	return nil
}

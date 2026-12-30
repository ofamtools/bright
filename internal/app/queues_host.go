package app

import (
	"context"
	"slices"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/queues"
)

const pageQueues pageID = "queues"

// queuesHost keeps what the Queues page shows. It is read in the background, and only while the
// page is on the screen and a record changed.
type queuesHost struct {
	reads backgroundRead[queues.Found]

	mu    sync.Mutex
	found queues.Found
	ready bool
	pane  string // the one whose messages are in it
}

func (h *queuesHost) due(epoch int64, pane string, now time.Time) bool {
	h.mu.Lock()
	first := !h.ready || pane != h.pane
	h.mu.Unlock()
	return h.reads.begin(epoch, first, now)
}

func (h *queuesHost) finish(f queues.Found, pane string) {
	h.mu.Lock()
	h.found, h.ready, h.pane = f, true, pane
	h.mu.Unlock()
	h.reads.finish(f)
}

func (h *queuesHost) records() (queues.Found, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.found, h.ready
}

// QueueRecords is the queues.Reader capability.
func (d pageSnapshot) QueueRecords() (queues.Found, bool) { return d.over.queueRecords() }

func (o *overlays) queueRecords() (queues.Found, bool) { return o.hosted.queueReads().records() }

func (h *pageHost) queueReads() *queuesHost { return &h.queues }

// feedQueues runs before each frame of the page and starts the next read when one is due.
func (a *App) feedQueues(now time.Time) {
	if !a.ui.onPage(pageQueues) || a.store == nil {
		return
	}
	f, _ := a.factsOf(pageQueues)
	entry, _ := a.shownRecordFor(domain.Ref{Kind: "queue_entry", ID: f.Extra["queue_entry"]})
	pane := entry.StringProp("paneId")
	if !a.hosted.queueReads().due(a.store.Epoch(), pane, now) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), coordinationTimeout)
		defer cancel()
		found, err := a.lib.readQueues(ctx, pane)
		if err != nil {
			found.Problem = err.Error()
		}
		found.Stamp = time.Now().UnixNano()
		a.hosted.queueReads().finish(found, pane)
		a.markDirty()
	}()
}

func (l *library) readQueues(ctx context.Context, pane string) (queues.Found, error) {
	var out queues.Found
	list := func(q domain.Query, into *[]domain.Record) error {
		recs, err := l.store.List(ctx, q)
		*into = append(*into, recs...)
		return err
	}
	for _, read := range []struct {
		kind string
		into *[]domain.Record
	}{{"queue", &out.Queues}, {"queue_entry", &out.Entries}, {"answer", &out.Answers}, {"run", &out.Runs}} {
		if err := list(domain.Query{Kind: read.kind}, read.into); err != nil {
			return out, err
		}
	}
	out.Runs = queues.Near(out.Queues, out.Entries, out.Runs)
	var made []string
	for _, q := range out.Queues {
		if kind := queues.Makes(q); kind != "" && !slices.Contains(made, kind) {
			made = append(made, kind)
			if err := list(domain.Query{Kind: kind}, &out.Made); err != nil {
				return out, err
			}
		}
	}
	if pane != "" {
		return out, list(domain.Query{Kind: "message", Filters: map[string]string{"paneId": pane}, SortBy: "createdAt", Desc: true}, &out.Told)
	}
	return out, nil
}

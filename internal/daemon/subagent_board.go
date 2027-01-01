package daemon

// The one list of subagents. It is made again when something that it is made of changes, or when
// one of its entries changes by time alone; nothing reads the store while a window draws.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/subagents"
)

// subagentJoinGap is the least time between two joins, so that a busy pane causes few of them.
const subagentJoinGap = 100 * time.Millisecond

// subagentBoard holds the list and makes it again. Zero exported fields.
type subagentBoard struct {
	join    func() (subagents.Output, bool) // false: the data is not to be read now
	publish func([]domain.Subagent)
	dirty   chan struct{}
	quit    chan struct{}
	ended   chan struct{}
	records *subagentRecords
	making  sync.Mutex // one join at a time, so that an older list never follows a newer one

	mu      sync.Mutex
	list    []domain.Subagent
	sent    string // what was last published
	panes   string // what of the live panes the list was made of
	stale   bool
	running bool
	timer   *time.Timer
}

func newSubagentBoard(records *subagentRecords, join func() (subagents.Output, bool), publish func([]domain.Subagent)) *subagentBoard {
	return &subagentBoard{records: records, join: join, publish: publish, stale: true,
		dirty: make(chan struct{}, 1)}
}

func (b *subagentBoard) start() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.running {
		b.running = true
		// New ones: Start is called again after an upgrade that did not happen.
		b.quit, b.ended = make(chan struct{}), make(chan struct{})
		go b.run(b.quit, b.ended)
	}
}

func (b *subagentBoard) run(quit <-chan struct{}, ended chan<- struct{}) {
	defer close(ended)
	for {
		select {
		case <-quit:
			return
		case <-b.dirty:
		}
		b.refresh()
		select {
		case <-quit:
			return
		case <-time.After(subagentJoinGap):
		}
	}
}

func (b *subagentBoard) stop() {
	b.mu.Lock()
	running, quit, ended := b.running, b.quit, b.ended
	b.running = false
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	if running {
		close(quit)
		<-ended
	}
}

// mark says that the list may have changed. It never waits.
func (b *subagentBoard) mark() {
	b.mu.Lock()
	b.stale = true
	b.mu.Unlock()
	select {
	case b.dirty <- struct{}{}:
	default:
	}
}

// recordChanged marks the list for a change of a record that it is made of.
func (b *subagentBoard) recordChanged(ref domain.Ref) {
	switch {
	case ref.Kind == "pane", ref.Kind == "turn", ref.Kind == "lane",
		ref.Kind == "setting" && ref.ID == domain.SubagentDoneSecondsSetting:
		b.records.changed(ref)
		b.mark()
	}
}

// reader gives the records for a join. Only a join, one at a time, may call it.
func (b *subagentBoard) reader(ctx context.Context, now time.Time) subagents.Records {
	return b.records.reader(ctx, now)
}

// panesChanged marks the list if the live panes differ in what it shows of them.
func (b *subagentBoard) panesChanged(panes []mux.PaneInfo) {
	var sig strings.Builder
	for _, p := range panes {
		fmt.Fprintln(&sig, p.ID, p.Alive, p.Status, p.Harness, p.Title, p.LastOutput.Truncate(time.Minute).Unix())
	}
	b.mu.Lock()
	same := b.panes == sig.String()
	b.panes = sig.String()
	b.mu.Unlock()
	if !same {
		b.mark()
	}
}

// ListSubagents is the list as it is now. It is always the whole one.
func (b *subagentBoard) ListSubagents() ([]domain.Subagent, bool, error) {
	b.mu.Lock()
	stale := b.stale
	b.mu.Unlock()
	if stale {
		b.refresh()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]domain.Subagent{}, b.list...), true, nil
}

func (b *subagentBoard) refresh() {
	b.making.Lock()
	defer b.making.Unlock()
	b.mu.Lock()
	b.stale = false
	b.mu.Unlock()
	out, ok := b.join()
	if !ok {
		b.mu.Lock()
		b.stale = true
		b.mu.Unlock()
		return
	}
	var sig strings.Builder
	for _, s := range out.List {
		s.LastOutput = s.LastOutput.Truncate(time.Minute)
		fmt.Fprintf(&sig, "%+v\n", s)
	}
	b.mu.Lock()
	changed := b.sent != sig.String()
	b.list, b.sent = out.List, sig.String()
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if !out.Next.IsZero() && b.running {
		b.timer = time.AfterFunc(time.Until(out.Next), b.mark)
	}
	b.mu.Unlock()
	if changed {
		b.publish(out.List)
	}
}

func (s *Server) joinSubagents() (subagents.Output, bool) {
	if s.store == nil || s.mux == nil || s.signals == nil || !s.work.begin() {
		return subagents.Output{}, false
	}
	defer s.work.end()
	ctx := context.Background()
	now := time.Now()
	keep := time.Duration(max(0, s.store.SettingInt(ctx, domain.SubagentDoneSecondsSetting, domain.DefaultSubagentDoneSeconds))) * time.Second
	return subagents.Collect(s.subBoard.reader(ctx, now), s.mux.List(), s.signals.ListedSubagents(now, keep), now, keep), true
}

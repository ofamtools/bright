package app

import (
	"context"
	"fmt"
	"io"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

// countingMux counts what a frame asks of the panes. missed are the Gets for panes that are
// not in the list: the daemon's client makes a blocking call for each of those.
type countingMux struct {
	hubMux
	gets, missed, lists int
}

func (m *countingMux) List() []mux.PaneInfo {
	m.lists++
	return m.hubMux.List()
}

func (m *countingMux) Get(id string) (mux.PaneInfo, bool) {
	m.gets++
	p, ok := m.hubMux.Get(id)
	if !ok {
		m.missed++
	}
	return p, ok
}

func (m *countingMux) reset() { m.gets, m.missed, m.lists = 0, 0, 0 }

// newCountedFeed is the app on Feed over a countingMux.
func newCountedFeed(tb testing.TB) (*App, *store.Store, *countingMux) {
	tb.Helper()
	a, st, _ := newFeedTestRig(tb)
	m := &countingMux{hubMux: hubMux{recent: map[string][]string{}}}
	cat := a.catalog
	pipe := pipeline.NewEngine(st, m, nil)
	a = New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, m, pipe)})
	a.SetSize(200, 56)
	a.ui.page = pageFeed
	return a, st, m
}

// watchedSnapshot counts how often Feed goes through the turns, which it does only to work
// its groups out again.
type watchedSnapshot struct {
	pageSnapshot
	scans *int
	reply domain.Ref
}

func (s watchedSnapshot) Records(kind string) iter.Seq[domain.Record] {
	if kind == "turn" {
		*s.scans++
	}
	return s.pageSnapshot.Records(kind)
}

func (s watchedSnapshot) Replying() (domain.Ref, bool) { return s.reply, !s.reply.IsZero() }

// lookAtFeed is the cards of Feed by their turn after what it is told, and whether the groups
// were made anew.
func lookAtFeed(a *App, reply domain.Ref, told ...page.Intent) (cards []string, rebuilt bool) {
	p, _ := a.hosted.page(pageFeed)
	scans := 0
	s := watchedSnapshot{pageSnapshot: newPageSnapshot(a), scans: &scans, reply: reply}
	for _, in := range told {
		p.Do(in, s)
	}
	for i := range p.Facts(s).Cursor.Size {
		p.Do(page.Select{Index: i}, s)
		cards = append(cards, p.Facts(s).Focused.ID)
	}
	p.Do(page.Select{Index: 0}, s)
	return cards, scans > 0
}

func TestLiveFeedAsksNothingOfTheDaemon(t *testing.T) {
	ctx := context.Background()
	a, st, m := newCountedFeed(t)
	for _, id := range []string{"runs", "exited", "gone"} {
		_, _ = st.Create(ctx, "pane", id, map[string]any{"title": "Pane " + id})
		_, _ = st.Create(ctx, "turn", "turn-"+id, map[string]any{"paneId": id, "prompt": id, "status": "done"})
	}
	_, _ = st.Create(ctx, "turn", "turn-unknown", map[string]any{"paneId": "never-saved", "prompt": "x", "status": "done"})
	m.add("runs", "Pane runs", "", "idle")
	m.add("exited", "Pane exited", "", "exited")

	a.tell(pageFeed, feed.Filter("live"))
	_, _, _ = a.RenderFrame(io.Discard)
	m.reset()
	_, _, _ = a.RenderFrame(io.Discard)
	if m.missed != 0 {
		t.Errorf("a frame asked for %d panes that are not in the list, want 0", m.missed)
	}
	m.reset()
	a.drawHostedPage(render.Rect{X: 0, Y: 1, W: 160, H: 50}, render.DefaultPalette())
	if m.gets != 0 {
		t.Errorf("drawing Feed made %d Get calls, want 0", m.gets)
	}
	if got, _ := lookAtFeed(a, domain.Ref{}); !slices.Equal(got, []string{"turn-runs"}) {
		t.Errorf("Live lists %v, want only the turn of the running pane", got)
	}
}

func TestFeedKeepsItsGroupsUntilTheyChange(t *testing.T) {
	ctx := context.Background()
	a, st, m := newCountedFeed(t)
	create := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Create(ctx, kind, id, props); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // the order goes by the time of creation
	}
	set := func(kind, id, key string, value any) {
		t.Helper()
		if _, err := st.SetProperty(ctx, domain.Ref{Kind: kind, ID: id}, key, value); err != nil {
			t.Fatal(err)
		}
	}
	turn := func(id, pane string) {
		create("turn", id, map[string]any{"paneId": pane, "prompt": id, "status": "done"})
	}
	for _, id := range []string{"task-1", "task-2"} {
		create("task", id, map[string]any{"title": id})
	}
	for _, id := range []string{"pane-a", "pane-b", "pane-c"} {
		create("pane", id, map[string]any{"title": id})
		m.add(id, id, "", "idle")
	}
	turn("a1", "pane-a")
	turn("a2", "pane-a")
	turn("b1", "pane-b")
	turn("c1", "pane-c")
	create("scope", "only-b", map[string]any{"title": "Only B", "paneIds": []string{"pane-b"}})
	filter := func(name string) []page.Intent { return []page.Intent{feed.Filter(name)} }

	_, _, _ = a.RenderFrame(io.Discard)
	before := a.recordsVersion("turn")
	for range 3 {
		_, _, _ = a.RenderFrame(io.Discard)
	}
	if after := a.recordsVersion("turn"); after != before {
		t.Errorf("idle frames moved the version of the turns from %d to %d", before, after)
	}

	for _, step := range []struct {
		name    string
		change  func()
		told    []page.Intent
		rebuilt bool
		cards   string
	}{
		{"nothing", func() {}, nil, false, "c1 b1 a2"},
		{"a document is written", func() { create("document", "doc", map[string]any{"title": "Doc"}) }, nil, false, "c1 b1 a2"},
		{"a turn arrives", func() { turn("a3", "pane-a") }, nil, true, "a3 c1 b1"},
		{"a turn is unread", func() { set("turn", "b1", "unread", true) }, nil, true, "a3 c1 b1"},
		{"the Unread filter", func() {}, filter("unread"), true, "b1"},
		{"another turn is unread", func() { set("turn", "c1", "unread", true) }, nil, true, "c1 b1"},
		{"all again", func() {}, filter("reset"), true, "a3 c1 b1"},
		{"a turn is archived", func() { set("turn", "a3", "archived", true) }, nil, true, "c1 b1 a2"},
		{"the Task filter", func() { a.composer.SetTask("task-1") }, filter("task"), true, ""},
		{"a pane gets the task", func() { set("pane", "pane-a", "taskId", "task-1") }, nil, true, "a2"},
		{"the composer has another task", func() { a.composer.SetTask("task-2") }, nil, true, ""},
		{"all once more", func() {}, filter("reset"), true, "c1 b1 a2"},
		{"the Live filter", func() {}, filter("live"), true, "c1 b1 a2"},
		{"a document with Live on", func() { create("document", "doc-2", map[string]any{"title": "Doc"}) }, nil, false, "c1 b1 a2"},
		{"a pane exits", func() { m.panes[2].Alive, m.panes[2].Status = false, "exited" }, nil, true, "b1 a2"},
		{"a pane starts", func() { turn("d1", "pane-d"); m.add("pane-d", "D", "", "running") }, nil, true, "d1 b1 a2"},
		{"a scope", func() { set("setting", "scope.active", "value", "only-b") }, nil, true, "b1"},
		{"the scope has another pane", func() { set("scope", "only-b", "paneIds", []string{"pane-a"}) }, nil, true, "a2"},
	} {
		step.change()
		a.refreshCacheIfNeeded()
		cards, rebuilt := lookAtFeed(a, domain.Ref{}, step.told...)
		if rebuilt != step.rebuilt || strings.Join(cards, " ") != step.cards {
			t.Errorf("%s: rebuilt=%v with cards %v, want %v with [%s]", step.name, rebuilt, cards, step.rebuilt, step.cards)
		}
	}
}

// The groups do not cover an archived pane by the version of the loaded ones.
func TestFeedSeesAChangeOfAnArchivedPane(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newCountedFeed(t)
	_, _ = st.Create(ctx, "pane", "old", map[string]any{"title": "Old", "archived": true})
	_, _ = st.Create(ctx, "turn", "t1", map[string]any{"paneId": "old", "prompt": "x", "status": "done"})
	a.refreshCacheIfNeeded()
	a.tell(pageFeed, feed.Filter("starred"))
	if cards, _ := lookAtFeed(a, domain.Ref{}); len(cards) != 0 {
		t.Fatalf("Starred lists %v before anything has a star", cards)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "pane", ID: "old"}, "starred", true); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	if cards, _ := lookAtFeed(a, domain.Ref{}); !slices.Equal(cards, []string{"t1"}) {
		t.Fatalf("Starred lists %v, want the turn of the starred pane", cards)
	}
}

func TestPagingAndReplyingPickFromTheKeptGroups(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newCountedFeed(t)
	for _, id := range []string{"a1", "a2", "a3"} {
		_, _ = st.Create(ctx, "turn", id, map[string]any{"paneId": "pane-a", "prompt": id, "status": "done"})
		time.Sleep(2 * time.Millisecond)
	}
	a.refreshCacheIfNeeded()
	look := func(what, want string, reply domain.Ref, rebuilt bool) {
		t.Helper()
		if cards, anew := lookAtFeed(a, reply); !slices.Equal(cards, []string{want}) || anew != rebuilt {
			t.Errorf("%s: cards %v, rebuilt=%v, want [%s] and %v", what, cards, anew, want, rebuilt)
		}
	}
	look("first", "a3", domain.Ref{}, true)
	a.tell(pageFeed, page.Column{Step: -1})
	look("paged back", "a2", domain.Ref{}, false)
	look("replying to the oldest", "a1", domain.Ref{Kind: "turn", ID: "a1"}, false)
	look("reply closed", "a2", domain.Ref{}, false)
	a.tell(pageFeed, page.Column{Step: 1})
	look("paged forward", "a3", domain.Ref{}, false)
}

// BenchmarkFeedIdleFrame draws Feed again and again while nothing changes: 650 turns of 50
// panes, 76 saved panes, 6 of them live.
func BenchmarkFeedIdleFrame(b *testing.B) {
	for _, mode := range []string{"normal", "live"} {
		b.Run(mode, func(b *testing.B) {
			ctx := context.Background()
			a, st, m := newCountedFeed(b)
			for i := range 76 {
				id := fmt.Sprintf("bench-pane-%02d", i)
				if _, err := st.Create(ctx, "pane", id, map[string]any{"title": "Pane " + id, "harness": "claude", "runStatus": "exited", "alive": false}); err != nil {
					b.Fatal(err)
				}
				if i < 6 {
					m.add(id, "Pane "+id, "", "idle")
				}
			}
			answer := strings.Repeat("The answer says what was changed and why. ", 30)
			for i := range 650 {
				if _, err := st.Create(ctx, "turn", fmt.Sprintf("bench-turn-%03d", i), map[string]any{
					"paneId": fmt.Sprintf("bench-pane-%02d", i%50), "prompt": fmt.Sprintf("Prompt %d", i),
					"response": answer, "status": "done", "captureSource": "hook",
				}); err != nil {
					b.Fatal(err)
				}
			}
			if mode == "live" {
				a.tell(pageFeed, feed.Filter("live"))
			}
			for range 3 {
				_, _, _ = a.RenderFrame(io.Discard)
			}
			m.reset()
			b.ReportAllocs()
			for b.Loop() {
				_, _, _ = a.RenderFrame(io.Discard)
			}
			b.ReportMetric(float64(m.lists)/float64(b.N), "lists/op")
			b.ReportMetric(float64(m.missed)/float64(b.N), "missed-gets/op")
		})
	}
}

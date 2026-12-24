package focus

import (
	"iter"
	"reflect"
	"slices"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

type data struct {
	page.Snapshot // the methods that this page does not use
	records       []domain.Record
	live          []domain.Record
	dot           domain.DotSpec
}

func (d data) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range d.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}
func (d data) Current(ref domain.Ref) (domain.Record, bool) {
	i := slices.IndexFunc(d.records, func(r domain.Record) bool { return r.Ref() == ref })
	if i < 0 {
		return domain.Record{}, false
	}
	return d.records[i], true
}
func (d data) LivePanes() iter.Seq[domain.Record]    { return slices.Values(d.live) }
func (d data) TaskTitle(id string) string            { return id }
func (d data) ProjectTitle(rec domain.Record) string { return rec.StringProp("projectId") }
func (d data) FocusedDot() (domain.DotSpec, bool)    { return d.dot, !d.dot.Ref.IsZero() }

func rec(kind, id string, props map[string]any) domain.Record {
	r := domain.Record{Kind: kind, ID: id, UpdatedAt: time.Unix(1, 0), Props: map[string]any{"title": id}}
	for k, v := range props {
		r.Props[k] = v
	}
	return r
}

type props = map[string]any

func sample() data {
	return data{
		records: []domain.Record{
			rec("summary_report", "z-task", props{"projectId": "p", "taskId": "z"}),
			rec("summary_report", "read", props{"projectId": "p", "taskId": "a", "read": true}),
			rec("summary_report", "unread", props{"projectId": "p", "taskId": "a", "paneId": "p1"}),
			rec("summary_report", "ignored", props{"projectId": "p", "sourceKind": "Pane", "sourceId": "p9"}),
			rec("service", "off", props{"status": "stopped", "paneId": "p1"}),
			rec("service", "svc", props{"status": "running", "paneId": "p1"}),
			rec("question", "q", props{"status": "open"}),
			rec("question", "q-ignored", props{"status": "open"}),
			rec("task", "t1", nil), rec("task", "t2", nil), rec("task", "t3", nil), rec("task", "t4", nil), rec("task", "t5", nil),
			rec("pane", "saved", props{"title": "stored"}),
			rec("link", "l", nil),
			rec("setting", "summary.ignored_sources", props{"value": "pane:P9, question:q-ignored"}),
		},
		live: []domain.Record{rec("pane", "saved", nil), rec("pane", "new", nil)},
	}
}

func views() (full, preview page.Page) {
	f, p := Specs()
	return f.New(), p.New()
}

func do(p page.Page, s page.Snapshot, commands ...string) (out []page.Effect) {
	for _, c := range commands {
		out = p.Do(page.Command{Name: c}, s)
	}
	return out
}

func ids(all []item) (out []string) {
	for _, it := range all {
		out = append(out, it.record.ID)
	}
	return out
}

func TestFilters(t *testing.T) {
	s := sample()
	for f, want := range map[filter][]string{
		showAll:      {"unread", "read", "z-task", "svc", "q", "t1", "t2", "t3", "t4", "saved", "new", "l"},
		showUnread:   {"unread", "z-task", "svc"},
		showRead:     {"read"},
		showServices: {"svc"},
		showIgnored:  {"ignored"},
	} {
		if got := ids(items(f, s)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", f.name(), got, want)
		}
	}
	quiet := data{records: []domain.Record{rec("task", "t1", nil)}}
	if got := ids(items(showUnread, quiet)); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("with nothing unread: %v, want the recent work", got)
	}
}

func TestIgnoredTypes(t *testing.T) {
	got := ignoredSources(data{records: []domain.Record{rec("setting", "summary.ignored_types", props{"value": " Pane,,turn"})}})
	if !got.has("pane", "x") || !got.has("TURN", "") || got.has("task", "x") || got.has("", "") {
		t.Fatalf("ignored: %v", got)
	}
}

func TestLivePaneShowsItsStoredRecord(t *testing.T) {
	for _, it := range items(showAll, sample()) {
		if it.record.ID == "saved" && it.record.Title() != "stored" {
			t.Fatalf("title %q", it.record.Title())
		}
	}
}

func TestFilterStartsAtTheTop(t *testing.T) {
	s := sample()
	p, _ := views()
	p.Do(page.Select{Index: 7}, s)
	do(p, s, "filter")
	if f := p.Facts(s); f.Cursor.At != 0 || f.Cursor.Size != 3 {
		t.Fatalf("cursor %+v", f.Cursor)
	}
}

func TestCursorStaysOnScreen(t *testing.T) {
	s := sample()
	p := &Page{}
	const h = 24
	for i := range items(showAll, s) {
		p.Do(page.Select{Index: i}, s)
		p.Do(page.Settle{W: 80, H: h}, s)
		lines, all := 0, items(showAll, s)
		for row := p.cursor.Top(); row <= i; row++ {
			lines += height(all, row, row == p.cursor.Top())
		}
		if lines > h-listTop-listBottom {
			t.Errorf("row %d needs %d lines from the top row %d", i, lines, p.cursor.Top())
		}
	}
}

func TestOpening(t *testing.T) {
	s := sample()
	p, v := views()
	first, _ := s.Current(domain.Ref{Kind: "summary_report", ID: "unread"})
	expect(t, do(p, s, "open"), page.Follow{Record: first})
	expect(t, do(p, s, "preview"), page.OpenModal{Kind: "summary", Record: first})

	v.Do(page.Show{Record: first}, s)
	expect(t, do(v, s, "open"), page.Close{}, page.Follow{Record: first})
	expect(t, do(v, s, "back"), page.Close{})
	s.dot = domain.DotSpec{Ref: domain.Ref{Kind: "task", ID: "t1"}}
	expect(t, do(v, s, "open"), page.Close{}, page.OpenDot{Ref: s.dot.Ref})
	expect(t, do(v, s, "back"), page.StepDots{})
}

func TestPreviewActions(t *testing.T) {
	s := sample()
	_, v := views()
	run := func(action string, args map[string]any) page.Run { return page.Run{Action: action, Args: args} }
	show := func(kind, id string) { v.Do(page.Show{Record: rec(kind, id, nil)}, s) }

	show("summary_report", "unread")
	expect(t, do(v, s, "read"), run("summary.toggle_read", props{"id": "unread"}))
	expect(t, do(v, s, "ignore"), run("summary.dont_care", props{"id": "unread", "scope": "type"}), page.Close{})
	expect(t, do(v, s, "stop"), run("service.stop", props{"id": "svc"}))
	expect(t, do(v, s, "ask"), run("service.ask_stop", props{"id": "svc"}))
	expect(t, do(v, s, "visit"))

	show("service", "off")
	expect(t, do(v, s, "visit"), run("service.open", props{"id": "off"}))
	expect(t, do(v, s, "stop"), run("service.stop", props{"id": "off"}))
	expect(t, do(v, s, "read"))
	expect(t, do(v, s, "ignore"), run("summary.dont_care", props{"sourceKind": "service", "scope": "type"}), page.Close{})
}

func TestPreviewOfAMissingRecord(t *testing.T) {
	s := sample()
	_, v := views()
	v.Do(page.Show{Record: rec("task", "gone", nil)}, s)
	if got := v.Facts(s).Focused.ID; got != "unread" {
		t.Fatalf("previews %q, want the page's focused item", got)
	}
	expect(t, v.Do(page.Settle{W: 60, H: 20}, data{}), page.Close{})
}

func TestPreviewScrollStopsAtTheEnd(t *testing.T) {
	long := rec("task", "long", props{"body": "1\n2\n3\n4\n5\n6\n7\n8\n9\n10"})
	s := data{records: []domain.Record{long}}
	v := &Preview{page: &Page{}}
	v.Do(page.Show{Record: long}, s)
	v.Do(page.Command{Name: "scroll", N: -1}, s)
	if v.scroll != 0 {
		t.Fatalf("scroll %d above the start", v.scroll)
	}
	v.Do(page.Command{Name: "scroll", N: 99}, s)
	v.Do(page.Settle{W: 40, H: 14}, s) // room for 6 of the 10 lines
	if v.scroll != 4 {
		t.Fatalf("scroll %d, want 4", v.scroll)
	}
}

func expect(t *testing.T, got []page.Effect, want ...page.Effect) {
	t.Helper()
	if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("effects %+v, want %+v", got, want)
	}
}

func TestFocusViewportAndJumpRootSections(t *testing.T) {
	s := sample()
	p, _ := views()
	// Items in showAll:
	// 0..2: STATUS UPDATES · p (unread, read, z-task)
	// 3: RUNNING SERVICES (svc)
	// 4: NEEDS YOUR INPUT (q)
	// 5..8: RECENT TASKS (t1..t4)
	// 9..10: LIVE PANES (saved, new)
	// 11: LINKS (l)
	p.Do(page.Select{Index: 11}, s)
	p.Do(page.Settle{W: 80, H: 18}, s)
	f := p.Facts(s)
	if !f.Cursor.HasViewport || f.Cursor.ViewTop <= 0 || f.Cursor.ViewBottom != 11 || f.Cursor.ViewTop > f.Cursor.At {
		t.Fatalf("scrolled focus viewport = (%d..%d at=%d has=%v)", f.Cursor.ViewTop, f.Cursor.ViewBottom, f.Cursor.At, f.Cursor.HasViewport)
	}

	// JumpRoot across sections: 0 -> 3 -> 4 -> 5 -> 9 -> 11 (clamps).
	p.Do(page.Select{Index: 0}, s)
	for _, want := range []int{3, 4, 5, 9, 11, 11} {
		p.Do(page.JumpRoot{Delta: 1}, s)
		if got := p.Facts(s).Cursor.At; got != want {
			t.Fatalf("} landed at %d, want %d", got, want)
		}
	}
	// From mid-section (row 7 = t3), { lands on section start 5 (t1), then 2{ lands on 3 (svc).
	p.Do(page.Select{Index: 7}, s)
	p.Do(page.JumpRoot{Delta: -1}, s)
	if got := p.Facts(s).Cursor.At; got != 5 {
		t.Fatalf("{ from row 7 = %d, want 5", got)
	}
	p.Do(page.JumpRoot{Delta: -2}, s)
	if got := p.Facts(s).Cursor.At; got != 3 {
		t.Fatalf("2{ from row 5 = %d, want 3", got)
	}
	// Clamp at start.
	p.Do(page.JumpRoot{Delta: -5}, s)
	if got := p.Facts(s).Cursor.At; got != 0 {
		t.Fatalf("5{ = %d, want 0", got)
	}
}

func TestPreviewReadlineScrollAndDeleteKey(t *testing.T) {
	_, previewSpec := Specs()
	hasKey := func(name, when string, wantCmd string, wantN int) bool {
		for _, k := range previewSpec.Keys {
			c, ok := k.Intent.(page.Command)
			if k.Name == name && k.When == when && ok && c.Name == wantCmd && c.N == wantN {
				return true
			}
		}
		return false
	}
	if !hasKey("ctrl+n", "", "scroll", 1) {
		t.Fatal("previewKeys missing ctrl+n -> scroll +1")
	}
	if !hasKey("ctrl+p", "", "scroll", -1) {
		t.Fatal("previewKeys missing ctrl+p -> scroll -1")
	}
	if !hasKey("d", "hasRecord", "delete", 0) {
		t.Fatal("previewKeys missing d (When: hasRecord) -> delete")
	}

	s := sample()
	v := previewSpec.New()
	v.Do(page.Show{Record: rec("summary_report", "unread", nil)}, s)
	if f := v.Facts(s); f.Extra["hasRecord"] != "true" {
		t.Fatalf("preview Facts missing hasRecord=true: %+v", f.Extra)
	}
	expect(t, v.Do(page.Command{Name: "delete"}, s), page.Bound{Action: "record.delete"})
}

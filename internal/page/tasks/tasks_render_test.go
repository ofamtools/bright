package tasks

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type commentTestSnap struct {
	*fakeSnap
	commentIcon string
}

func newCommentTestSnap() *commentTestSnap {
	return &commentTestSnap{
		fakeSnap:    newFakeSnap(),
		commentIcon: "❞",
	}
}

func (s *commentTestSnap) Find(kind, _ string) []domain.Record {
	return s.records[kind]
}

func (s *commentTestSnap) Style(kind string) (string, string) {
	if kind == "comment" {
		return s.commentIcon, "cyan"
	}
	return s.fakeSnap.Style(kind)
}

func TestTaskNotesGutterInlineExpandAndHubOverview(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.flags["ui.tasks_root_spacing"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{
			"title":    "Ship notes UI",
			"status":   "in_progress",
			"priority": "p1",
			"level":    1,
			"notes":    "Check gutter icon and hub details block",
		}),
		rec("task", "t2", map[string]any{
			"title":    "Plain task without notes",
			"status":   "todo",
			"priority": "p2",
			"level":    1,
		}),
	}

	// Split layout: notes gutter icon shows on row 1, notes appear in right Hub overview,
	// and inline notes stay collapsed by default.
	scr := renderScreen(p, s, 140, 26)
	plain := screenPlain(scr)
	leftW := tasksSplitWidth(140, s)
	left := sliceColumns(plain, 0, leftW)
	right := sliceColumns(plain, leftW, 140)
	// The strip under a task counts its notes with the same glyph, so look at the row itself.
	titleRow := func(scr *render.Screen) string {
		_, row := findRowContaining(scr, "Ship notes UI")
		return sliceColumns(row, 0, leftW)
	}
	if row := titleRow(scr); !strings.Contains(row, notesGutterGlyph) {
		t.Fatalf("expected notes gutter glyph %q on the task row, got %q:\n%s", notesGutterGlyph, row, left)
	}
	if strings.Contains(left, "Check gutter icon") {
		t.Fatalf("inline notes should start collapsed by default:\n%s", left)
	}
	if !strings.Contains(right, "Check gutter icon") {
		t.Fatalf("expected task notes in right Hub overview:\n%s", right)
	}

	// Toggle inline notes on focused task expands notes in the list.
	p.Do(ToggleNotes(""), s)
	scrExp := renderScreen(p, s, 140, 26)
	leftExp := sliceColumns(screenPlain(scrExp), 0, leftW)
	if !strings.Contains(leftExp, "Check gutter icon") {
		t.Fatalf("expected expanded inline notes after ToggleNotes:\n%s", leftExp)
	}

	// Opt-out settings hide notes gutter and hub notes cleanly.
	p.Do(ToggleNotes("t1"), s)
	s.flags["ui.tasks_notes_gutter"] = false
	s.flags["ui.tasks_hub_notes"] = false
	scrOff := renderScreen(p, s, 140, 26)
	plainOff := screenPlain(scrOff)
	if strings.Contains(titleRow(scrOff), notesGutterGlyph) {
		t.Fatalf("ui.tasks_notes_gutter=false should suppress gutter icon:\n%s", plainOff)
	}
	if strings.Contains(sliceColumns(plainOff, leftW, 140), "Check gutter icon") {
		t.Fatalf("ui.tasks_hub_notes=false should hide notes in hub overview:\n%s", plainOff)
	}
}

func renderCommentScreen(p page.Page, s *commentTestSnap, w, h int) *render.Screen {
	s.w, s.h, s.fw = w, h, w
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	return scr
}

func TestUniversalCommentsDirectAndThreadedUnreadGutter(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newCommentTestSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.flags["ui.tasks_root_spacing"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Direct read plus threaded unread", "status": "todo", "priority": "p1", "level": 1}),
		rec("task", "t2", map[string]any{"title": "All comments read", "status": "todo", "priority": "p2", "level": 1}),
	}
	s.records["document"] = []domain.Record{
		rec("document", "doc1", map[string]any{"title": "Spec Doc", "taskId": "t1"}),
	}
	s.records["comment"] = []domain.Record{
		// Direct read comment on t1.
		rec("comment", "c1", map[string]any{"title": "Direct", "targetKind": "task", "targetId": "t1", "taskId": "t1", "relationScope": "direct", "unread": false}),
		// Indirect/threaded unread comment attached to doc1 (related to t1).
		rec("comment", "c2", map[string]any{"title": "On doc", "targetKind": "document", "targetId": "doc1", "relationScope": "threaded", "unread": true}),
		// Direct read comment on t2.
		rec("comment", "c3", map[string]any{"title": "Read note", "targetKind": "task", "targetId": "t2", "taskId": "t2", "relationScope": "direct", "unread": false}),
	}

	scr := renderCommentScreen(p, s, 100, 16)
	pal := render.DefaultPalette()

	// t1 has 2 total comments (1 direct read + 1 threaded unread) -> bold Amber "❞2".
	y1, row1 := findRowContaining(scr, "Direct read plus threaded unread")
	if y1 < 0 || !strings.Contains(row1, "❞2") {
		t.Fatalf("expected ❞2 comment badge on t1, got row=%q\n%s", row1, screenPlain(scr))
	}
	c1Cell := scr.CellAt(colOf(row1, "❞2"), y1)
	if c1Cell.FG != pal.Amber || c1Cell.Attrs&vt.AttrBold == 0 {
		t.Fatalf("unread comment badge cell = FG:%v attrs:%v, want bold Amber (%v)", c1Cell.FG, c1Cell.Attrs, pal.Amber)
	}

	// t2 has 1 read comment -> non-bold read color "❞".
	y2, row2 := findRowContaining(scr, "All comments read")
	if y2 < 0 || !strings.Contains(row2, "❞") {
		t.Fatalf("expected ❞ comment badge on t2, got row=%q\n%s", row2, screenPlain(scr))
	}
	c2Cell := scr.CellAt(colOf(row2, "❞"), y2)
	if c2Cell.FG == pal.Amber || c2Cell.Attrs&vt.AttrBold != 0 {
		t.Fatalf("all-read comment badge cell = FG:%v attrs:%v, want muted non-bold", c2Cell.FG, c2Cell.Attrs)
	}

	// Opt-out hides comment gutter indicator cleanly.
	s.flags["ui.tasks_comment_gutter"] = false
	scrOff := renderCommentScreen(p, s, 100, 16)
	for _, title := range []string{"Direct read plus threaded unread", "All comments read"} {
		if y, row := findRowContaining(scrOff, title); y < 0 || strings.Contains(row, "❞") {
			t.Fatalf("ui.tasks_comment_gutter=false should hide the comment indicator of %q:\n%s", title, screenPlain(scrOff))
		}
	}
}

func TestSynced40ColorRunningAgentGradientAndSpeedModes(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = false
	s.flags["ui.tasks_root_spacing"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Alpha running task", "status": "in_progress", "priority": "p1", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Bravo running task", "status": "in_progress", "priority": "p1", "level": 1}),
		rec("task", "t3", map[string]any{"title": "Idle static task", "status": "todo", "priority": "p2", "level": 1}),
	}
	p1 := rec("pane", "p1", map[string]any{"title": "Agent 1", "alive": true, "runStatus": "running", "taskId": "t1"})
	p2 := rec("pane", "p2", map[string]any{"title": "Agent 2", "alive": true, "runStatus": "working", "taskId": "t2"})
	s.panes = []page.Pane{{Record: p1, Task: "t1"}, {Record: p2, Task: "t2"}}

	pal := render.DefaultPalette()
	scr0 := renderScreen(p, s, 100, 16)
	y1, row1 := findRowContaining(scr0, "Alpha running task")
	y2, row2 := findRowContaining(scr0, "Bravo running task")
	col1 := colOf(row1, "Alpha running task")
	col2 := colOf(row2, "Bravo running task")
	if col1 != col2 {
		t.Fatalf("expected aligned start columns, got col1=%d col2=%d", col1, col2)
	}

	// Both active tasks MUST share the exact same color at every screen column and follow (frame + col) % 40.
	frame0 := p.gradient.frameIndex()
	for offset := range 10 {
		cx := col1 + offset
		got1 := scr0.CellAt(cx, y1).FG
		got2 := scr0.CellAt(cx, y2).FG
		want := gradientColorAt(frame0, cx, pal)
		if got1 != want || got2 != want {
			t.Fatalf("col %d: got1=%v got2=%v, want %v (frame=%d)", cx, got1, got2, want, frame0)
		}
		if got1 == pal.Focus || got1 == pal.FocusBg {
			t.Fatalf("gradient color leaked pal.Focus at col %d: %v", cx, got1)
		}
	}

	// Frame mode autoincrements on the next settle tick and schedules a WakeAt.
	if p.WakeAt().IsZero() {
		t.Fatal("expected non-zero WakeAt when running-agent tasks are visible")
	}
	s.now = s.now.Add(gradientFrameStep)
	scr1 := renderScreen(p, s, 100, 16)
	if p.gradient.frameIndex() != (frame0+1)%40 {
		t.Fatalf("frame mode did not autoincrement: got %d, want %d", p.gradient.frameIndex(), (frame0+1)%40)
	}
	if scr1.CellAt(col1, y1).FG != gradientColorAt(p.gradient.frameIndex(), col1, pal) {
		t.Fatalf("frame 1 color mismatch at col %d", col1)
	}

	// Half-second mode waits 500ms before stepping.
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_gradient_speed", map[string]any{"value": "half_sec"}),
	}
	beforeHalf := p.gradient.frameIndex()
	s.now = s.now.Add(200 * time.Millisecond)
	renderScreen(p, s, 100, 16)
	if p.gradient.frameIndex() != beforeHalf {
		t.Fatalf("half_sec stepped too early after 200ms: got %d, want %d", p.gradient.frameIndex(), beforeHalf)
	}
	s.now = s.now.Add(350 * time.Millisecond)
	renderScreen(p, s, 100, 16)
	if p.gradient.frameIndex() != (beforeHalf+1)%40 {
		t.Fatalf("half_sec did not step after 550ms: got %d, want %d", p.gradient.frameIndex(), (beforeHalf+1)%40)
	}

	// Opt-out disables gradient and clears WakeAt.
	s.flags["ui.tasks_running_gradient"] = false
	renderScreen(p, s, 100, 16)
	if !p.WakeAt().IsZero() {
		t.Fatalf("ui.tasks_running_gradient=false must clear WakeAt, got %v", p.WakeAt())
	}
}

// A reply keeps its links to the task (comment_on, and the taskId that the store turns into a
// relation), but it counts as threaded. The same goes for a comment on a linked record.
func TestCommentIndexCountsRepliesAsThreaded(t *testing.T) {
	s := newCommentTestSnap()
	s.records["comment"] = []domain.Record{
		rec("comment", "first", map[string]any{"targetKind": "task", "targetId": "t1", "taskId": "t1", "relationScope": "direct"}),
		rec("comment", "reply", map[string]any{"targetKind": "task", "targetId": "t1", "taskId": "t1", "relationScope": "threaded", "parentCommentId": "first", "unread": true}),
		rec("comment", "on-doc", map[string]any{"targetKind": "document", "targetId": "d1", "taskId": "t1", "relationScope": "threaded"}),
		rec("comment", "by-hand", nil),
	}
	task := domain.Ref{Kind: "task", ID: "t1"}
	link := func(id, edge string, to domain.Ref) {
		s.relations = append(s.relations, domain.Relation{From: domain.Ref{Kind: "comment", ID: id}, Edge: edge, To: to})
	}
	for _, id := range []string{"first", "reply", "on-doc"} {
		link(id, "taskId", task)
	}
	link("first", edgeCommentOn, task)
	link("first", edgeDirectComment, task)
	link("reply", edgeCommentOn, task)
	link("reply", edgeThreadedComment, task)
	link("reply", edgeReplyTo, domain.Ref{Kind: "comment", ID: "first"})
	link("on-doc", edgeThreadedComment, task)
	link("by-hand", edgeCommentOn, task)

	sums, _ := buildCommentIndex(s, nil)
	want := taskCommentSummary{directCount: 2, threadedCount: 2, totalCount: 4, unreadCount: 1, hasUnread: true}
	if got := sums["t1"]; got != want {
		t.Fatalf("comments of t1 = %+v, want %+v", got, want)
	}
}

type pillTestSnap struct{ *fakeSnap }

func (pillTestSnap) FindRef(_, id string) (refpill.Target, bool) {
	return refpill.Target{Ref: domain.Ref{Kind: "task", ID: id}, Label: "Linked"}, id == "task-1234abcd"
}

// A title with a pill still runs in the gradient. Only the pill keeps the look of a link.
func TestRunningTaskWithAPillKeepsTheGradient(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	s := pillTestSnap{newFakeSnap()}
	s.flags["ui.tasks_hub_split"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Before /ref:task-1234abcd after", "status": "in_progress", "level": 1}),
	}
	s.panes = []page.Pane{{Record: rec("pane", "p1", map[string]any{"alive": true, "runStatus": "running", "taskId": "t1"}), Task: "t1"}}
	s.w, s.h, s.fw = 100, 16, 100
	p.Do(page.Settle{W: 100, H: 16}, s)
	pal := render.DefaultPalette()
	scr := render.NewScreen(100, 16)
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 100, H: 16}, Palette: pal, Live: true}, s)

	y, row := findRowContaining(scr, "Before Linked after")
	if y < 0 {
		t.Fatalf("no pill in the title:\n%s", screenPlain(scr))
	}
	for _, word := range []string{"Before", "after"} {
		x := colOf(row, word)
		if got, want := scr.CellAt(x, y).FG, gradientColorAt(p.gradient.frameIndex(), x, pal); got != want {
			t.Errorf("%q has color %v, want the gradient %v", word, got, want)
		}
	}
	if got := scr.CellAt(colOf(row, "Linked"), y).FG; got != pal.Cyan {
		t.Errorf("the pill has color %v, want %v", got, pal.Cyan)
	}
}

func TestTaskNotesReadAsMarkdownInTheHubAndTheDrawer(t *testing.T) {
	task := rec("task", "t1", map[string]any{"title": "Ship notes UI", "status": "todo", "level": 1, "notes": "Check the **gutter** icon"})
	for _, style := range []string{"modern", "classic"} {
		fullSpec, _ := Specs()
		p, s := fullSpec.New(), newFakeSnap()
		s.records["task"] = []domain.Record{task}
		s.records["setting"] = []domain.Record{rec("setting", "ui.tasks_hub_style", map[string]any{"value": style})}
		hub := sliceColumns(screenPlain(renderScreen(p, s, 140, 26)), tasksSplitWidth(140, s), 140)
		if !strings.Contains(hub, notesGutterGlyph+" Check the gutter icon") {
			t.Errorf("%s hub does not show the notes:\n%s", style, hub)
		}
	}

	s := newFakeSnap()
	for _, on := range []bool{true, false} {
		s.flags["ui.tasks_hub_notes"] = on
		var text []string
		for _, ln := range drawerBodyLinesWithNotes(s, task, refpill.For(s), 60) {
			text = append(text, ln.Text())
		}
		if got := strings.Contains(strings.Join(text, "\n"), "Check the gutter icon"); got != on {
			t.Errorf("ui.tasks_hub_notes=%v: drawer shows %q", on, text)
		}
	}
}

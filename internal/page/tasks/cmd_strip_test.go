package tasks

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type cmdStripSnap struct {
	*fakeSnap
	styles  map[string][2]string
	schemas []domain.NounSchema
}

func newCmdStripSnap() *cmdStripSnap {
	return &cmdStripSnap{
		fakeSnap: newFakeSnap(),
		styles: map[string][2]string{
			"task":     {"◆", "amber"},
			"pane":     {"▸", "violet"},
			"turn":     {"●", "cyan"},
			"document": {"▤", "emerald"},
			"link":     {"↗", "cyan"},
			"pr":       {"⎇", "magenta"},
			"decision": {"?", "amber"},
			"snippet":  {"⌘", "violet"},
			"service":  {"⚡", "emerald"},
		},
	}
}

func (s *cmdStripSnap) Style(kind string) (string, string) {
	if st, ok := s.styles[kind]; ok {
		return st[0], st[1]
	}
	return "◆", "cyan"
}

func (s *cmdStripSnap) Schemas() []domain.NounSchema {
	return s.schemas
}

func (s *cmdStripSnap) Find(kind, _ string) []domain.Record {
	return s.records[kind]
}

func renderOutlinerScreen(t *testing.T, s page.Snapshot, sel, w, h int) (*render.Screen, string, int) {
	t.Helper()
	fullSpec, _ := Specs()
	p := fullSpec.New()
	p.Do(SelectTask(sel), s)
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	outW := tasksSplitWidth(w, s)
	var sb strings.Builder
	for y := 1; y < h; y++ {
		var line strings.Builder
		for x := range outW - 1 {
			c := scr.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			line.WriteRune(r)
		}
		sb.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
	return scr, sb.String(), outW
}

func findOutlinerRow(t *testing.T, scr *render.Screen, outW, h int, needle string) int {
	t.Helper()
	for y := 1; y < h; y++ {
		var line strings.Builder
		for x := range outW - 1 {
			c := scr.CellAt(x, y)
			if c.Width != 0 && c.Rune != 0 {
				line.WriteRune(c.Rune)
			} else if c.Width != 0 {
				line.WriteByte(' ')
			}
		}
		if strings.Contains(line.String(), needle) {
			return y
		}
	}
	t.Fatalf("row %q not found in outliner", needle)
	return -1
}

func rowText(scr *render.Screen, y, outW int) string {
	var line strings.Builder
	for x := range outW - 1 {
		c := scr.CellAt(x, y)
		if c.Width == 0 {
			continue
		}
		if c.Rune == 0 {
			line.WriteByte(' ')
		} else {
			line.WriteRune(c.Rune)
		}
	}
	return strings.TrimRight(line.String(), " ")
}

func TestCmdStripRunningPanesProjectStyleAndNeutralFallback(t *testing.T) {
	s := newCmdStripSnap()
	s.flags["ui.tasks_gutter_styling"] = false
	projAlpha := rec("project", "proj-alpha", map[string]any{"title": "Alpha", "color": "emerald"})
	projBeta := rec("project", "proj-beta", map[string]any{"title": "Beta", "color": "cyan"})
	s.records["project"] = []domain.Record{projAlpha, projBeta}

	tProj := rec("task", "t-proj", map[string]any{"title": "Projected task", "status": "in_progress", "priority": "p1", "level": 1, "order": 10})
	tNeutral := rec("task", "t-neutral", map[string]any{"title": "Neutral task", "status": "todo", "priority": "p1", "level": 1, "order": 20})
	s.records["task"] = []domain.Record{tProj, tNeutral}
	s.projects[tProj.Ref()] = []domain.Record{projBeta}

	pRun := rec("pane", "p-run", map[string]any{"title": "Runner", "alive": true, "runStatus": "running", "taskId": "t-proj"})
	pIdle := rec("pane", "p-idle", map[string]any{"title": "Idler", "alive": true, "runStatus": "idle", "taskId": "t-proj"})
	pDead := rec("pane", "p-dead", map[string]any{"title": "Exited", "alive": false, "runStatus": "exited", "taskId": "t-proj"})
	pNeut := rec("pane", "p-neut", map[string]any{"title": "Neutral agent", "alive": true, "runStatus": "needs_input", "taskId": "t-neutral"})
	s.projects[pRun.Ref()] = []domain.Record{projAlpha}
	s.panes = []page.Pane{
		{Record: pRun, Task: "t-proj"},
		{Record: pIdle, Task: "t-proj"},
		{Record: pDead, Task: "t-proj"},
		{Record: pNeut, Task: "t-neutral"},
	}

	scr, plain, outW := renderOutlinerScreen(t, s, 0, 140, 24)
	pal := render.DefaultPalette()

	yProj := findOutlinerRow(t, scr, outW, 24, "Projected task")
	subProj := rowText(scr, yProj+1, outW)
	if got := strings.Count(subProj, "▸"); got != 2 {
		t.Fatalf("expected 2 live pane icons under Projected task (excluding exited), got %d in %q\n%s", got, subProj, plain)
	}

	// Collect the two '▸' cells on yProj+1 and verify colors + bold attributes.
	var projCells []vt.Cell
	for x := range outW - 1 {
		c := scr.CellAt(x, yProj+1)
		if c.Rune == '▸' {
			projCells = append(projCells, c)
		}
		if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
			t.Fatalf("cmd strip cell at x=%d must never use Focus colors", x)
		}
	}
	if len(projCells) != 2 {
		t.Fatalf("found %d pane cells, want 2", len(projCells))
	}
	if projCells[0].FG != pal.Emerald || projCells[0].Attrs&vt.AttrBold == 0 {
		t.Errorf("pane 1 (Alpha, running): FG=%v bold=%v, want Emerald bold", projCells[0].FG, projCells[0].Attrs&vt.AttrBold != 0)
	}
	if projCells[1].FG != pal.Cyan || projCells[1].Attrs&vt.AttrBold != 0 {
		t.Errorf("pane 2 (fallback Beta, idle): FG=%v bold=%v, want Cyan regular", projCells[1].FG, projCells[1].Attrs&vt.AttrBold != 0)
	}

	// Neutral task has 0 lanes and no project -> allocates sub-line and draws bold neutral TextDim icon.
	yNeut := findOutlinerRow(t, scr, outW, 24, "Neutral task")
	var neutCell vt.Cell
	foundNeut := false
	for x := range outW - 1 {
		c := scr.CellAt(x, yNeut+1)
		if c.Rune == '▸' {
			neutCell = c
			foundNeut = true
			break
		}
	}
	if !foundNeut {
		t.Fatalf("expected live pane icon under unprojected Neutral task:\n%s", plain)
	}
	if neutCell.FG != pal.TextDim || neutCell.Attrs&vt.AttrBold == 0 {
		t.Errorf("neutral pane cell: FG=%v bold=%v, want TextDim bold", neutCell.FG, neutCell.Attrs&vt.AttrBold != 0)
	}

	// Verify indicators are recorded for g ? Indicators Help.
	inds := scr.SnapshotIndicators()
	paneInds := 0
	for _, ind := range inds {
		if strings.HasPrefix(ind.Key, "tasks.cmd_strip.pane.") {
			paneInds++
		}
	}
	if paneInds != 3 {
		t.Errorf("recorded %d pane cmd_strip indicators, want 3", paneInds)
	}
}

func TestCmdStripModesFocusedAlwaysAndOff(t *testing.T) {
	setup := func(mode string) *cmdStripSnap {
		s := newCmdStripSnap()
		s.flags["ui.tasks_gutter_styling"] = false
		if mode != "" {
			s.records["setting"] = []domain.Record{
				rec("setting", "ui.tasks_cmd_strip", map[string]any{"value": mode}),
			}
		}
		s.schemas = []domain.NounSchema{
			{Kind: "note", Plural: "Notes", Icon: "✎", Color: "amber"},
		}
		s.records["task"] = []domain.Record{
			rec("task", "t1", map[string]any{"title": "Focused task", "status": "in_progress", "priority": "p1", "level": 1, "order": 10, "notes": "inline note"}),
			rec("task", "t2", map[string]any{"title": "Second task", "status": "todo", "priority": "p1", "level": 1, "order": 20, "notes": "second note"}),
		}
		s.records["note"] = []domain.Record{
			rec("note", "n1", map[string]any{"title": "Extra note", "taskId": "t1"}),
		}
		s.records["turn"] = []domain.Record{
			rec("turn", "tr1", map[string]any{"prompt": "p1", "taskId": "t1"}),
			rec("turn", "tr2", map[string]any{"prompt": "p2", "taskId": "t1"}),
			rec("turn", "tr3", map[string]any{"prompt": "p3", "unread": true, "taskId": "t1"}),
			rec("turn", "tr4", map[string]any{"prompt": "p4", "taskId": "t2"}),
		}
		s.records["document"] = []domain.Record{
			rec("document", "d1", map[string]any{"title": "Doc 1", "taskId": "t1"}),
			rec("document", "d2", map[string]any{"title": "Doc 2", "taskId": "t1"}),
		}
		s.records["link"] = []domain.Record{
			rec("link", "l1", map[string]any{"title": "Link 1", "taskId": "t1"}),
		}
		s.records["pr"] = []domain.Record{
			rec("pr", "pr1", map[string]any{"title": "PR 1", "taskId": "t1"}),
		}
		s.records["decision"] = []domain.Record{
			rec("decision", "q1", map[string]any{"title": "Open?", "status": "open", "taskId": "t1"}),
		}
		p1 := rec("pane", "p1", map[string]any{"title": "Agent 1", "alive": true, "runStatus": "running", "taskId": "t1"})
		p2 := rec("pane", "p2", map[string]any{"title": "Agent 2", "alive": true, "runStatus": "running", "taskId": "t2"})
		s.panes = []page.Pane{{Record: p1, Task: "t1"}, {Record: p2, Task: "t2"}}
		return s
	}

	// Default ("focused"): focused task shows pane + grouped noun counts; unfocused task shows pane only.
	scr, plain, outW := renderOutlinerScreen(t, setup(""), 0, 140, 24)
	y1 := findOutlinerRow(t, scr, outW, 24, "Focused task")
	sub1 := rowText(scr, y1+1, outW)
	for _, want := range []string{"▸", "2✎", "3≡", "?", "2▤", "↗", "⎇"} {
		if !strings.Contains(sub1, want) {
			t.Errorf("focused sub-line %q missing %q\n%s", sub1, want, plain)
		}
	}
	// Verify unread turns chip "3≡" is bold Amber.
	pal := render.DefaultPalette()
	turnCol := strings.Index(sub1, "3≡")
	if turnCol >= 0 {
		// Convert byte offset to cell X.
		cellX := len([]rune(sub1[:turnCol]))
		c := scr.CellAt(cellX, y1+1)
		if c.FG != pal.Amber || c.Attrs&vt.AttrBold == 0 {
			t.Errorf("unread turns chip cell = FG:%v bold:%v, want Amber bold", c.FG, c.Attrs&vt.AttrBold != 0)
		}
	}
	y2 := findOutlinerRow(t, scr, outW, 24, "Second task")
	sub2 := rowText(scr, y2+1, outW)
	if !strings.Contains(sub2, "▸") {
		t.Errorf("unfocused task in focused mode should still show running pane icon: %q", sub2)
	}
	if strings.Contains(sub2, "✎") || strings.Contains(sub2, "≡") {
		t.Errorf("unfocused task in focused mode must hide noun-count chips: %q", sub2)
	}

	// "always": unfocused task ALSO shows noun-count chips.
	scrA, _, outWA := renderOutlinerScreen(t, setup("always"), 0, 140, 24)
	y2A := findOutlinerRow(t, scrA, outWA, 24, "Second task")
	sub2A := rowText(scrA, y2A+1, outWA)
	for _, want := range []string{"▸", "✎", "≡"} {
		if !strings.Contains(sub2A, want) {
			t.Errorf("unfocused task in always mode missing %q in %q", want, sub2A)
		}
	}

	// "off": neither pane icons nor noun-count chips appear.
	scrO, plainO, outWO := renderOutlinerScreen(t, setup("off"), 0, 140, 24)
	y1O := findOutlinerRow(t, scrO, outWO, 24, "Focused task")
	sub1O := rowText(scrO, y1O+1, outWO)
	if strings.Contains(sub1O, "▸") || strings.Contains(sub1O, "✎") || strings.Contains(sub1O, "≡") {
		t.Errorf("off mode must hide cmd strip, got %q\n%s", sub1O, plainO)
	}
}

func TestCmdStripCoexistsWithLaneStripAndOptOut(t *testing.T) {
	s := newCmdStripSnap()
	s.flags["ui.tasks_gutter_styling"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Combo task", "status": "in_progress", "priority": "p1", "level": 1, "order": 10, "notes": "has notes"}),
	}
	s.records["lane"] = []domain.Record{
		rec("lane", "l-root", map[string]any{"title": "Root", "laneStatus": "running", "taskId": "t1"}),
		rec("lane", "l-sub", map[string]any{"title": "Sub", "laneStatus": "done", "parentId": "l-root", "taskId": "t1"}),
	}
	s.records["document"] = []domain.Record{
		rec("document", "d1", map[string]any{"title": "Spec", "taskId": "t1"}),
	}
	p1 := rec("pane", "p1", map[string]any{"title": "Builder", "alive": true, "runStatus": "running", "taskId": "t1"})
	s.panes = []page.Pane{{Record: p1, Task: "t1"}}

	scr, plain, outW := renderOutlinerScreen(t, s, 0, 140, 20)
	y := findOutlinerRow(t, scr, outW, 20, "Combo task")
	sub := rowText(scr, y+1, outW)
	if !strings.Contains(sub, "▪▪") {
		t.Fatalf("expected lane squares ▪▪ first on %q\n%s", sub, plain)
	}
	if strings.Count(plain, "▪") != 2 {
		t.Errorf("expected exactly 2 ▪ squares, got %d\n%s", strings.Count(plain, "▪"), plain)
	}
	if !strings.Contains(sub, "▸") || !strings.Contains(sub, "✎") || !strings.Contains(sub, "▤") {
		t.Errorf("expected pane and noun chips after lane strip on %q", sub)
	}
	// Lane strip must precede pane icon, which must precede chips.
	idxLane := strings.Index(sub, "▪▪")
	idxPane := strings.Index(sub, "▸")
	idxNote := strings.Index(sub, "✎")
	if !(idxLane < idxPane && idxPane < idxNote) {
		t.Errorf("order wrong in %q (lane=%d pane=%d note=%d)", sub, idxLane, idxPane, idxNote)
	}

	// Turning ui.tasks_lane_strip off removes ▪▫ while keeping pane icon and chips.
	s.flags["ui.tasks_lane_strip"] = false
	s.version++
	scrOff, plainOff, outWOff := renderOutlinerScreen(t, s, 0, 140, 20)
	yOff := findOutlinerRow(t, scrOff, outWOff, 20, "Combo task")
	subOff := rowText(scrOff, yOff+1, outWOff)
	if strings.ContainsAny(plainOff, "▪▫") {
		t.Errorf("lane strip opt-out must suppress ▪/▫:\n%s", plainOff)
	}
	if !strings.Contains(subOff, "▸") || !strings.Contains(subOff, "✎") || !strings.Contains(subOff, "▤") {
		t.Errorf("cmd strip should remain when lane strip is opted out: %q", subOff)
	}

	// Verify chips are ordered deterministically (notes -> turns -> question -> document -> ...).
	var memo hubMemo
	memo.of(s)
	data := memo.cmdStrip("t1")
	var kinds []string
	for _, ch := range data.chips {
		kinds = append(kinds, ch.kind)
	}
	if want := []string{"note", "document"}; !slices.Equal(kinds, want) {
		t.Errorf("chip kinds = %v, want %v", kinds, want)
	}
}

func TestCmdStripSteadyFrameBudget(t *testing.T) {
	s := newCmdStripSnap()
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_lane_strip"] = true
	const numTasks = 230
	for i := range numTasks {
		id := fmt.Sprintf("task-%03d", i)
		s.records["task"] = append(s.records["task"], rec("task", id, map[string]any{
			"title": fmt.Sprintf("Task %03d", i), "status": "in_progress", "priority": "p1", "level": 1, "order": (i + 1) * 10, "notes": "n",
		}))
	}
	for r := range 60 {
		rid := fmt.Sprintf("lane-root-%03d", r)
		tid := fmt.Sprintf("task-%03d", r*3%numTasks)
		s.records["lane"] = append(s.records["lane"], rec("lane", rid, map[string]any{"title": rid, "laneStatus": "running", "taskId": tid}))
		for sub := range 4 {
			sid := fmt.Sprintf("lane-sub-%03d-%d", r, sub)
			s.records["lane"] = append(s.records["lane"], rec("lane", sid, map[string]any{"title": sid, "laneStatus": "done", "parentId": rid, "taskId": tid}))
		}
	}
	pLive := rec("pane", "p-budget", map[string]any{"title": "Budget Agent", "alive": true, "runStatus": "running", "taskId": "task-000"})
	s.panes = []page.Pane{{Record: pLive, Task: "task-000"}}
	s.records["document"] = []domain.Record{rec("document", "d-budget", map[string]any{"title": "Doc", "taskId": "task-000"})}
	s.records["turn"] = []domain.Record{rec("turn", "tr-budget", map[string]any{"prompt": "hi", "taskId": "task-000"})}

	fullSpec, _ := Specs()
	p := fullSpec.New()
	scr := render.NewScreen(200, 56)
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 200, H: 56}, s)
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 200, H: 56}, Palette: pal, Live: true}, s)
	readsBefore := s.reads

	const frames = 60
	avg := time.Hour
	for range 3 { // the fastest round counts, so that a busy moment of the computer does not
		start := time.Now()
		for i := range frames {
			if i%2 == 0 {
				p.Do(SelectTask(1), s)
			} else {
				p.Do(SelectTask(0), s)
			}
			p.Do(page.Settle{W: 200, H: 56}, s)
			scr.BeginFrame(pal.Bg)
			p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 200, H: 56}, Palette: pal, Live: true}, s)
		}
		avg = min(avg, time.Since(start)/frames)
	}
	if s.reads != readsBefore {
		t.Errorf("steady frames triggered %d turn re-reads, want 0 (memo hit)", s.reads-readsBefore)
	}
	budget := 25 * time.Millisecond
	if os.Getenv("MABUCHII_STRICT_PERF") == "1" {
		budget = 5 * time.Millisecond
	}
	if avg > budget {
		t.Errorf("average frame of the fastest round took %v, want <%v", avg, budget)
	}
}

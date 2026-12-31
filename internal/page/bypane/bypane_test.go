package bypane

import (
	"encoding/json"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/render"
)

var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

// data is a made-up shop: live panes, and the records that name them.
type data struct {
	page.Snapshot
	live        []domain.Record
	recs        map[string][]domain.Record
	rels        []domain.Relation
	pages       [][2]string
	arts        []domain.Record
	dots        map[string][]domain.DotSpec
	off         bool            // the settings are off
	unset       string          // one setting that is off
	offSettings map[string]bool // additional settings that are off
	epoch       int64
	reads       *int
}

func (d *data) disable(setting string) {
	if d.offSettings == nil {
		d.offSettings = map[string]bool{}
	}
	d.offSettings[setting] = true
}

func (d *data) Dots(rec domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	if len(d.dots) > 0 {
		return d.dots[rec.ID], render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
	}
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d *data) add(kind, id string, at time.Duration, props map[string]any) {
	rec := domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: noon.Add(at), UpdatedAt: noon.Add(at)}
	d.recs[kind] = append(d.recs[kind], rec)
	d.epoch++
}

func (d *data) pane(id, title, status string) {
	d.live = append(d.live, domain.Record{Kind: "pane", ID: id, UpdatedAt: noon, Props: map[string]any{"title": title, "runStatus": status, "taskId": "task-1"}})
}

func (d *data) Records(kind string) iter.Seq[domain.Record] {
	*d.reads++
	return slices.Values(d.recs[kind])
}
func (d *data) LivePanes() iter.Seq[domain.Record] { return slices.Values(d.live) }
func (d *data) Workspace(string) []page.Pane {
	var out []page.Pane
	for _, rec := range d.live {
		out = append(out, page.Pane{Record: rec, Task: rec.StringProp("taskId")})
	}
	return out
}
func (d *data) Latest(string, int) []domain.Record  { return nil }
func (d *data) Find(kind, _ string) []domain.Record { return d.recs[kind] }
func (d *data) Relations(string) []domain.Relation  { return d.rels }
func (d *data) Flag(name string, fallback bool) bool {
	return fallback && !d.off && name != d.unset && !d.offSettings[name]
}
func (d *data) Pages() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, kv := range d.pages {
			if !yield(kv[0], kv[1]) {
				return
			}
		}
	}
}
func (d *data) Artifacts(string, string) []domain.Record { return d.arts }
func (d *data) Style(kind string) (string, string) {
	switch kind {
	case "document":
		return "▤", "cyan"
	case "pr":
		return "⎇", "violet"
	case "service":
		return "●", "emerald"
	case "question", "decision":
		return "?", "orange"
	default:
		return "·", "cyan"
	}
}

// about links a turn to a topic, for the parts of its prompt with these words or for all of it.
func (d *data) about(turn, topic string, words ...string) {
	rec, _ := d.Record(domain.Ref{Kind: "turn", ID: turn})
	link := domain.TopicLink{By: domain.TopicByModel}
	for _, w := range words {
		in := "prompt"
		if !strings.Contains(rec.StringProp(in), w) {
			in = "response"
		}
		at := strings.Index(rec.StringProp(in), w)
		link.Parts = append(link.Parts, domain.NewTopicPart(in, rec.StringProp(in), at, at+len(w)))
	}
	d.rels = append(d.rels, domain.Relation{From: rec.Ref(), Edge: domain.TopicEdge, To: domain.Ref{Kind: "topic", ID: topic}, Meta: link.Meta()})
	d.epoch++
}
func (d *data) Record(ref domain.Ref) (domain.Record, bool) {
	i := slices.IndexFunc(d.recs[ref.Kind], func(r domain.Record) bool { return r.ID == ref.ID })
	if i < 0 {
		return domain.Record{}, false
	}
	return d.recs[ref.Kind][i], true
}
func (d *data) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: "Shop", Assigned: true}
}
func (d *data) RecentLines(string, int) []string { return []string{"Running the tests"} }
func (d *data) TaskTitle(id string) string {
	return map[string]string{"task-1": "Checkout in one step"}[id]
}
func (d *data) PaneTitle(id string) string              { return map[string]string{"pane-boss": "orchestrator"}[id] }
func (d *data) Now() time.Time                          { return noon.Add(time.Hour) }
func (d *data) Epoch() int64                            { return d.epoch }
func (d *data) Version() int64                          { return 0 }
func (d *data) Search() string                          { return "" }
func (d *data) FilterMode(string) domain.FilterModeSpec { return domain.DefaultFilterModes()[0] }

// shop has a pane with a question, a working one, an idle one, and a closed one.
func shop() *data {
	d := &data{recs: map[string][]domain.Record{}, reads: new(int)}
	d.pane("pane-idle", "scratch shell", "idle")
	d.pane("pane-work", "slides", "running")
	d.pane("pane-ask", "checkout builder", "idle")
	d.add("pane", "pane-old", 0, map[string]any{"title": "old importer", "runStatus": "exited"})
	d.add("turn", "turn-old", 0, map[string]any{"paneId": "pane-old", "prompt": "Import the orders.", "response": "Imported."})
	d.add("turn", "turn-1", time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "Make the checkout one step.", "response": "# Plan\n\nOne form.\n" + strings.Repeat("\n- another point", 60)})
	d.add("turn", "turn-2", 2*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "[From pane-boss, lead] Rebase onto main.", "response": "Rebased."})
	d.add("turn", "turn-3", 3*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "May guests pay?", "response": "Yes, guests can pay now."})
	d.add("question", "ques-1", 4*time.Minute, map[string]any{"paneId": "pane-ask", "status": "open", "direction": "from_agent", "title": "Delete the old steps now?"})
	d.add("lane", "lane-1", 0, map[string]any{"title": "One-step form", "paneId": "pane-ask", "laneStatus": "running", "branch": "feat/checkout"})
	for i := range 3 {
		d.add("document", fmt.Sprint("doc-", i), 0, map[string]any{"paneId": "pane-ask", "title": fmt.Sprint("Notes ", i)})
	}
	return d
}

func open(d *data, w, h int) *Page {
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: w, H: h}, d)
	return p
}

func frame(p *Page, d *data, w, h int) []string {
	p.Do(page.Settle{W: w, H: h}, d)
	screen := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, d)
	lines := make([]string, h)
	for y := range lines {
		var b strings.Builder
		for x := range w {
			if c := screen.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

func press(p *Page, d *data, names ...string) []page.Effect {
	var out []page.Effect
	for _, name := range names {
		in := page.Intent(page.Command{Name: name})
		switch name {
		case "j", "k":
			in = page.Command{Name: "move", N: map[string]int{"j": 1, "k": -1}[name]}
		case "h", "l":
			in = page.Column{Step: map[string]int{"h": -1, "l": 1}[name]}
		}
		out = p.Do(in, d)
		p.Do(page.Settle{W: p.lastW, H: p.lastH}, d)
	}
	return out
}

// The panes that need the owner come first, then the working ones, then a stable PANES list
// of every open pane, then the closed ones, and the ages stand in one column at every width.
func TestPanesAreSortedByWhoNeedsTheOwner(t *testing.T) {
	d := shop()
	d.disable(domain.NestedPaneNavSetting)
	for _, w := range []int{180, 132, 80} {
		lines := frame(open(d, w, 30), d, w, 30)
		text := strings.Join(lines, "\n")
		at := -1
		ages := map[int]bool{}
		for _, want := range []string{"NEEDS YOU", "checkout builder", "WORKING", "slides", "PANES", "checkout builder", "scratch shell", "slides", "CLOSED", "old importer"} {
			rel := slices.IndexFunc(lines[at+1:], func(l string) bool { return strings.Contains(string([]rune(l)[:min(len([]rune(l)), 26)]), want) })
			if rel < 0 {
				t.Fatalf("width %d: %q is not below line %d:\n%s", w, want, at, text)
			}
			at += 1 + rel
		}
		lay := open(d, w, 30).layout()
		for _, line := range lines[lay.listTop : lay.listTop+lay.listRows] {
			if cells := []rune(line); len(cells) > 3 && cells[3] == '▎' {
				left := strings.TrimRight(string(cells[:min(len(cells), lay.listX+lay.listW)]), " ")
				ages[len([]rune(left))] = true
			}
		}
		if len(ages) != 1 {
			t.Errorf("width %d: the ages end in columns %v:\n%s", w, ages, text)
		}
		if !strings.Contains(text, "3 open") {
			t.Errorf("width %d: openCount should count unique open panes (3 open):\n%s", w, text)
		}
		if !strings.Contains(text, "1 decision") || !strings.Contains(text, "3 documents") {
			t.Errorf("width %d: the badges of the first pane are missing:\n%s", w, text)
		}
	}
}

func TestStablePanesSectionCopiesCursorAndOptOut(t *testing.T) {
	d := &data{recs: map[string][]domain.Record{}, reads: new(int)}
	d.disable(domain.NestedPaneNavSetting)
	addPane := func(id, title, status string, created, updated time.Duration) {
		d.live = append(d.live, domain.Record{
			Kind: "pane", ID: id, CreatedAt: noon.Add(created), UpdatedAt: noon.Add(updated),
			Props: map[string]any{"title": title, "runStatus": status, "taskId": "task-1"},
		})
		d.epoch++
	}
	addPane("pane-1", "First", "running", 1*time.Minute, 2*time.Minute)
	addPane("pane-2", "Second", "idle", 2*time.Minute, 3*time.Minute)
	addPane("pane-3", "Third", "running", 3*time.Minute, 5*time.Minute)

	p := open(d, 132, 36)
	keys := func() []string {
		var out []string
		for _, row := range p.data.panes() {
			out = append(out, rowKey(row))
		}
		return out
	}
	// WORKING sorts by recency (pane-3 before pane-1); PANES sorts stably by CreatedAt (1, 2, 3).
	wantKeys := []string{"working:pane-3", "working:pane-1", "panes:pane-1", "panes:pane-2", "panes:pane-3"}
	if got := keys(); !slices.Equal(got, wantKeys) {
		t.Fatalf("initial keys = %v, want %v", got, wantKeys)
	}

	// Select pane-1 inside PANES: keeps true working status, live Now line, and only one focus bar.
	p.Do(page.Select{Index: 2}, d)
	if p.rowKey != "panes:pane-1" || p.paneID != "pane-1" {
		t.Fatalf("select PANES copy: rowKey=%q paneID=%q", p.rowKey, p.paneID)
	}
	if p.det.now != "Running the tests" {
		t.Fatalf("working pane in PANES should keep live Now line, got %q", p.det.now)
	}
	lines := frame(p, d, 132, 36)
	screen := strings.Join(lines, "\n")
	if !strings.Contains(screen, "3 open") || !strings.Contains(screen, "working") {
		t.Fatalf("expected 3 open and working header:\n%s", screen)
	}
	if bars := strings.Count(screen, "▌"); bars != 1 {
		t.Fatalf("expected exactly 1 focus bar for PANES copy, got %d:\n%s", bars, screen)
	}

	// A newer prompt turn flips WORKING order, while PANES order stays fixed and cursor stays on panes:pane-1.
	d.add("turn", "turn-p1-new", 10*time.Minute, map[string]any{"paneId": "pane-1", "prompt": "Check the tests"})
	p.builtAt = time.Time{}
	p.Do(page.Settle{W: 132, H: 36}, d)
	wantAfterTick := []string{"working:pane-1", "working:pane-3", "panes:pane-1", "panes:pane-2", "panes:pane-3"}
	if got := keys(); !slices.Equal(got, wantAfterTick) {
		t.Fatalf("after tick keys = %v, want %v", got, wantAfterTick)
	}
	if i, ok := p.host.Current(); !ok || p.rowKey != "panes:pane-1" || i != 2 {
		t.Fatalf("cursor jumped after tick: ok=%v idx=%d rowKey=%q", ok, i, p.rowKey)
	}

	// Cursor on idle pane-2 in PANES stays in PANES when pane-2 starts running.
	p.Do(page.Select{Index: 3}, d)
	if p.rowKey != "panes:pane-2" {
		t.Fatalf("expected panes:pane-2, got %q", p.rowKey)
	}
	d.live[1].Props["runStatus"] = "running"
	d.live[1].UpdatedAt = noon.Add(12 * time.Minute)
	d.epoch++
	p.builtAt = time.Time{}
	p.Do(page.Settle{W: 132, H: 36}, d)
	if i, ok := p.host.Current(); !ok || p.rowKey != "panes:pane-2" || rowKey(p.data.panes()[i]) != "panes:pane-2" {
		t.Fatalf("cursor should stay on panes:pane-2 when pane starts running: ok=%v idx=%d rowKey=%q", ok, i, p.rowKey)
	}

	// Click selects exact copy; when working:pane-2 disappears (goes idle), cursor falls back to panes:pane-2.
	p.Do(page.Click{Kind: "pane", ID: "working:pane-2"}, d)
	if p.rowKey != "working:pane-2" || p.paneID != "pane-2" {
		t.Fatalf("click working:pane-2 got rowKey=%q paneID=%q", p.rowKey, p.paneID)
	}
	d.live[1].Props["runStatus"] = "idle"
	d.epoch++
	p.builtAt = time.Time{}
	p.Do(page.Settle{W: 132, H: 36}, d)
	if i, ok := p.host.Current(); !ok || p.rowKey != "panes:pane-2" || p.paneID != "pane-2" || rowKey(p.data.panes()[i]) != "panes:pane-2" {
		t.Fatalf("cursor should fall back to panes:pane-2: ok=%v idx=%d rowKey=%q paneID=%q", ok, i, p.rowKey, p.paneID)
	}

	// Keep + Resume preserves the exact copy in PANES (does not snap to WORKING copy).
	p.Do(page.Click{Kind: "pane", ID: "panes:pane-1"}, d)
	if p.rowKey != "panes:pane-1" {
		t.Fatalf("click panes:pane-1 got %q", p.rowKey)
	}
	raw, err := json.Marshal(p.Keep(d))
	if err != nil {
		t.Fatal(err)
	}
	resumed := newPage()
	resumed.Resume(raw, d)
	frame(resumed, d, 132, 36)
	if i, ok := resumed.host.Current(); !ok || resumed.rowKey != "panes:pane-1" || rowKey(resumed.data.panes()[i]) != "panes:pane-1" {
		t.Fatalf("Resume snapped away from panes:pane-1: ok=%v idx=%d rowKey=%q", ok, i, resumed.rowKey)
	}

	// Opt-out setting restores legacy exclusive buckets with IDLE heading.
	d.unset = StablePanesSetting
	d.epoch++
	legacy := open(d, 132, 36)
	legacyText := strings.Join(frame(legacy, d, 132, 36), "\n")
	if !strings.Contains(legacyText, "IDLE") || strings.Contains(legacyText, "PANES") {
		t.Fatalf("opt-out should show IDLE instead of PANES:\n%s", legacyText)
	}
	if got := len(legacy.data.panes()); got != 3 {
		t.Fatalf("opt-out should list each open pane once, got %d rows", got)
	}
}

// Text that was only read off a terminal never counts, also when it reads like a question.
func TestOnlyRealQuestionsCount(t *testing.T) {
	d := shop()
	scraped := func(id, title string, at time.Duration) {
		d.add("question", id, at, map[string]any{"paneId": "pane-ask", "status": "open", "direction": "from_agent", "title": title})
	}
	scraped("qst-00000001", "setting for a week?**", 5*time.Minute)
	scraped("qst-00000002", "✻ Pondering… (12s · esc to interrupt)", 5*time.Minute)
	scraped("qst-00000003", "Should I keep the old steps for a week?", 5*time.Minute)
	scraped("qst-00000004", "**Should I keep the old steps for a week?**", 5*time.Minute)
	scraped("qst-00000005", "Should I have asked this before your last text?", 2*time.Minute)
	d.add("question", "ques-2", 0, map[string]any{"paneId": "pane-ask", "status": "open", "direction": "from_user", "title": "How does the cache work?"})

	var got []string
	for _, q := range load(d, shelf{}).questions["pane-ask"] {
		got = append(got, q.ID)
	}
	if want := []string{"ques-1"}; !slices.Equal(got, want) {
		t.Fatalf("counted %v, want %v", got, want)
	}
}

// One exchange is shown, the newest first. h and l step through them, a text from another pane
// is marked and f hides it, and a new exchange does not take the owner away from an older one.
func TestConversationShowsOneExchangeAtATime(t *testing.T) {
	d := shop()
	d.disable(domain.NestedPaneNavSetting)
	p := open(d, 132, 40)
	show := func() string { return strings.Join(frame(p, d, 132, 40), "\n") }
	if got := show(); !strings.Contains(got, "3 of 3") || !strings.Contains(got, "May guests pay?") || strings.Contains(got, "Rebase onto main") {
		t.Fatalf("the newest exchange alone is shown first:\n%s", got)
	}
	press(p, d, "open", "h")
	if got := show(); !strings.Contains(got, "2 of 3") || !strings.Contains(got, "Not you: orchestrator, lead") || strings.Contains(got, "[From") {
		t.Fatalf("h shows the exchange before, and says who sent it:\n%s", got)
	}
	d.add("turn", "turn-4", 9*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "And the tax?", "response": "Cached."})
	p.builtAt = time.Time{}
	if got := show(); !strings.Contains(got, "2 of 4") {
		t.Fatalf("a new exchange must not move the owner off the one being read:\n%s", got)
	}
	press(p, d, "mine")
	if got := show(); !strings.Contains(got, "3 of 3") || !strings.Contains(got, "1 not from you hidden") || !strings.Contains(got, "And the tax?") {
		t.Fatalf("f hides the text that the owner did not send:\n%s", got)
	}
}

// Down and up go to the next thing on the right side. Inside a long answer they scroll first.
func TestFocusMovesThroughTheRightSide(t *testing.T) {
	d := shop()
	d.disable(domain.NestedPaneNavSetting)
	d.disable(sections.BadgeSectionSetting)
	d.disable(sections.DocRowsSetting)
	p := open(d, 132, 30)
	stop := func() string { return p.Facts(d).Extra["side"] + " " + p.Facts(d).Extra["stop"] }
	press(p, d, "open")
	if stop() != "content talk" {
		t.Fatalf("enter goes to the conversation, got %q", stop())
	}
	press(p, d, "k", "k", "j", "j")
	if stop() != "content talk" || p.read.Scroll() != 0 {
		t.Fatalf("k k j j goes over the badges to the work and back, got %q scroll %d", stop(), p.read.Scroll())
	}
	press(p, d, "h", "h") // the long answer
	press(p, d, "j")
	if p.read.Scroll() == 0 || stop() != "content talk" {
		t.Fatalf("j scrolls a long answer, got scroll %d at %q", p.read.Scroll(), stop())
	}
	press(p, d, "k")
	if p.read.Scroll() != 0 || stop() != "content talk" {
		t.Fatalf("k scrolls back first, got scroll %d at %q", p.read.Scroll(), stop())
	}
	press(p, d, "k")
	if stop() != "content badges" {
		t.Fatalf("k at the top of the answer goes up to the badges, got %q", stop())
	}
	press(p, d, "panes")
	if stop() != "panes badges" {
		t.Fatalf("esc goes back to the panes, got %q", stop())
	}
}

// Enter on a badge opens the page for exactly what it counts, and a, t and L leave for the pane,
// its task and its lane.
func TestBadgesAndKeysOpenTheRightPlace(t *testing.T) {
	d := shop()
	d.disable(domain.NestedPaneNavSetting)
	d.disable(sections.BadgeSectionSetting)
	d.disable(sections.DocRowsSetting)
	p := open(d, 132, 30)
	press(p, d, "open", "k")
	if got := press(p, d, "open"); len(got) != 1 || got[0].(page.Open).Ref.ID != "ques-1" {
		t.Fatalf("the questions badge opens the Questions page on its question, got %#v", got)
	}
	press(p, d, "l")
	got := press(p, d, "open")
	if pick, ok := got[0].(page.Pick); !ok || len(pick.Choices) != 3 || pick.Choices[0].ID != "document:doc-0" {
		t.Fatalf("several documents open as a list of only these, got %#v", got)
	}
	if got := press(p, d, "pane"); got[0] != (page.Attach{Pane: "pane-ask", OnAgents: true}) {
		t.Errorf("a goes into the pane, got %#v", got)
	}
	if got := press(p, d, "task"); got[0].(page.Open).Ref.ID != "task-1" {
		t.Errorf("t opens the task, got %#v", got)
	}
	if got := press(p, d, "lane"); got[0].(page.Open).Ref.ID != "lane-1" {
		t.Errorf("L opens the lane, got %#v", got)
	}

	d.add("question", "ques-2", 5*time.Minute, map[string]any{"paneId": "pane-ask", "status": "open", "direction": "from_agent", "title": "Which tax rate?", "groupId": "grp-tax", "groupTitle": "Tax"})
	p = open(d, 132, 30)
	if got := strings.Join(frame(p, d, 132, 30), "\n"); !strings.Contains(got, "2 decisions in 2 groups") {
		t.Fatalf("the badge says that its questions are in two groups:\n%s", got)
	}
	press(p, d, "open", "k")
	pick, _ := press(p, d, "open")[0].(page.Pick)
	if len(pick.Choices) != 2 || pick.Arg != "question" {
		t.Fatalf("questions in two groups open as a list of the groups, got %#v", pick)
	}
	if got := p.Do(page.Command{Name: "question", Arg: "question:ques-2"}, d); got[0].(page.Open).Ref.ID != "ques-2" {
		t.Errorf("the chosen group opens on its question, got %#v", got)
	}
}

// Drawing again without a change reads no list, even with thousands of turns.
func TestRecordsAreSortedOnlyWhenTheyChange(t *testing.T) {
	d := shop()
	for i := range 5000 {
		d.add("turn", fmt.Sprint("turn-many-", i), time.Duration(i)*time.Second, map[string]any{"paneId": "pane-work", "prompt": "next", "response": "done"})
	}
	p := open(d, 132, 30)
	reads := *d.reads
	for range 20 {
		frame(p, d, 132, 30)
	}
	if *d.reads != reads {
		t.Fatalf("20 frames without a change read the lists %d times", *d.reads-reads)
	}
}

func TestComingBackToAPaneThatIsGoneChoosesItsNeighbour(t *testing.T) {
	for _, gone := range []bool{false, true} {
		d := shop()
		p := open(d, 120, 36)
		p.Do(page.Select{Index: 1}, d)
		rows := p.data.panes()
		was, want := rows[1].rec.ID, rows[1].rec.ID
		if p.paneID != was {
			t.Fatalf("chose %q, want %q", p.paneID, was)
		}
		raw, err := json.Marshal(p.Keep(d))
		if err != nil {
			t.Fatal(err)
		}
		if gone {
			want = rows[2].rec.ID
			d.live = slices.DeleteFunc(d.live, func(r domain.Record) bool { return r.ID == was })
			d.epoch++
		}
		back := newPage()
		back.Resume(raw, d)
		frame(back, d, 120, 36)
		i, _ := back.host.Current()
		if back.paneID != want || back.data.panes()[i].rec.ID != want || back.det.pane().rec.ID != want {
			t.Errorf("gone %v: chose %q on line %d with the details of %q, want %q", gone, back.paneID, i, back.det.pane().rec.ID, want)
		}
	}
}

// told also knows the version of each noun, as the app does.
type told struct{ *data }

func (d told) RecordsVersion(kind string) int64 { return int64(len(d.recs[kind])) }
func (d told) NounVersion(kinds ...string) int64 {
	var total int64
	for _, kind := range kinds {
		total += int64(len(d.recs[kind]))
	}
	return total
}
func (d told) Schemas() []domain.NounSchema {
	out := make([]domain.NounSchema, 0, len(d.recs)+2)
	seen := map[string]bool{}
	for _, kind := range []string{"pane", "setting", "task", "turn"} {
		seen[kind] = true
		out = append(out, domain.NounSchema{Kind: kind})
	}
	for kind := range d.recs {
		if !seen[kind] {
			out = append(out, domain.NounSchema{Kind: kind})
		}
	}
	return out
}

// A write about something else makes the page load again, but reads none of the long lists, and a
// new turn still shows.
func TestAnUnrelatedWriteReadsNoList(t *testing.T) {
	d := told{shop()}
	p := newPage()
	settle := func() {
		p.builtAt = time.Time{} // long enough ago
		p.Do(page.Settle{W: 132, H: 40}, d)
	}
	settle()
	load, reads := p.reloadSeq, *d.reads
	d.add("task", "task-9", 0, map[string]any{"title": "Something else"})
	settle()
	if got := *d.reads - reads; p.reloadSeq != load+1 || got != 1 { // the closed panes
		t.Fatalf("loaded %d times and read %d lists, want 1 and 1", p.reloadSeq-load, got)
	}
	d.add("turn", "turn-9", 9*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "And the tax?", "response": "Cached."})
	settle()
	if said := p.det.said(); said[len(said)-1].Turn().ID != "turn-9" {
		t.Fatalf("the new turn is missing: %v", said)
	}
}

// A frame in which nothing happened leaves the sight as it is, so nothing is worked out again.
func TestAStillPageKeepsItsPicture(t *testing.T) {
	d := talkShop()
	p := open(d, 132, 44)
	for _, topic := range []string{"", "topi-form"} {
		if topic != "" {
			p.readTopic(topic)
		}
		first := frame(p, d, 132, 44)
		was := p.seen()
		for range 5 {
			if got := frame(p, d, 132, 44); !slices.Equal(got, first) {
				t.Fatalf("topic %q: the picture changed by itself:\n%s", topic, strings.Join(got, "\n"))
			}
		}
		if p.seen() != was {
			t.Errorf("topic %q: five still frames changed the sight %d times", topic, p.seen()-was)
		}
	}
}

func TestByPaneOverviewShowsFullPaneMetadataAndOptOut(t *testing.T) {
	d := shop()
	ask := d.live[2].Props // pane-ask needs the owner, so the page opens on it
	ask["harness"], ask["model"] = "antigravity", "gemini-neon"
	ask["cwd"], ask["parentId"] = "/Users/tester/proj/mabuchii", "pane-boss"
	p := open(d, 132, 44)
	got := strings.Join(frame(p, d, 132, 44), "\n")
	for _, want := range []string{"Agent", "antigravity", "gemini-neon", "3 turns", "parent: orchestrator", "Folder", "mabuchii"} {
		if !strings.Contains(got, want) {
			t.Errorf("full pane info missing %q in:\n%s", want, got)
		}
	}
	d.disable(FullPaneInfoSetting)
	p.builtAt = time.Time{} // past the pause between two sorts
	off := strings.Join(frame(p, d, 132, 44), "\n")
	for _, gone := range []string{"gemini-neon", "parent: orchestrator", "Folder"} {
		if strings.Contains(off, gone) {
			t.Errorf("opt-out %s=false still shows %q:\n%s", FullPaneInfoSetting, gone, off)
		}
	}
}

func TestPaneRepliedAdvancesByPaneToLatestTurn(t *testing.T) {
	d := talkShop()
	p := open(d, 132, 44)
	// Step into conversation and page back to an older turn on pane-ask.
	p.Do(page.Command{Name: "inside"}, d)
	p.Do(page.Column{Step: -1}, d)
	p.Do(page.Column{Step: -1}, d)
	older := p.Facts(d).Focused.ID
	said := p.det.said()
	newestBefore := said[len(said)-1].Turn().ID
	if older == "" || older == newestBefore {
		t.Fatalf("expected bypane paged back to older turn, got %q (newest=%q)", older, newestBefore)
	}

	// Add a newly submitted turn and deliver PaneReplied for pane-ask (within sortEvery window).
	d.add("turn", "turn-latest", 20*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "Just replied", "status": "working"})
	p.Do(page.PaneReplied{PaneID: "pane-ask", TurnID: "turn-latest"}, d)
	if got := p.Facts(d).Focused.ID; got != "turn-latest" {
		t.Fatalf("expected bypane to advance immediately to turn-latest, got %q", got)
	}
}

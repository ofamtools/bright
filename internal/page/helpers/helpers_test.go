package helpers

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot
	search string
}

var testSnapVer atomic.Int64

func (data) Version() int64                    { return testSnapVer.Add(1) }
func (data) Epoch() int64                      { return 0 }
func (data) Flag(_ string, fallback bool) bool { return fallback }

func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

var now = time.Date(2026, 12, 26, 15, 0, 0, 0, time.Local)

func (d data) Now() time.Time { return now }
func (d data) Search() string { return d.search }

func frame(p *Page, d data, w, h int) string {
	p.Do(page.Settle{W: w, H: h}, d)
	screen := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, d)
	var b strings.Builder
	for y := range h {
		for x := range w {
			if c := screen.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func press(p *Page, names ...string) (out []page.Effect) {
	for _, n := range names {
		out = p.Do(page.Command{Name: n}, data{})
	}
	return out
}

func calls() domain.AIOverview {
	price := 0.012
	at := func(ago time.Duration) time.Time { return now.Add(-ago) }
	return domain.AIOverview{Running: 1, Today: 4, Tokens: 14200, TextDays: 30,
		Calls: []domain.AICall{
			{ID: 9, Kind: domain.AITurnSummary, About: "a turn in “Alpha”", Refs: []domain.Ref{{Kind: "turn", ID: "t9"}}, StartedBy: "Mabuchii", Model: "haiku", StartedAt: at(8 * time.Second), State: domain.AIRunning, Deadline: at(-time.Minute), TextState: domain.AITextKept, Question: "Sum this up"},
			{ID: 8, Kind: domain.AITopics, About: "3 turns in 2 panes", StartedBy: "Mabuchii", Model: "haiku", StartedAt: at(time.Hour), EndedAt: at(time.Hour - 5*time.Second), State: domain.AIDone, TokensIn: 3200, TokensOut: 80, Price: &price, OnPlan: true, Result: "sorted 3 turns", TextState: domain.AITextRemoved},
			{ID: 7, Kind: domain.AIMessageCheck, About: "a message from “A” to “B”", StartedBy: "Mabuchii", Model: "haiku", StartedAt: at(2 * time.Hour), State: domain.AIUnfinished, Error: "Mabuchii was closed before the answer came", TextState: domain.AITextNever},
			{ID: 6, Kind: domain.AISummary, About: "the pane “Alpha”", StartedBy: "You", Model: "sonnet", StartedAt: at(26 * time.Hour), EndedAt: at(26*time.Hour - 90*time.Second), State: domain.AIFailed, Error: "exit 1", TextState: domain.AITextKept, Question: "Q " + strings.Repeat("word ", 900)},
		},
		Kinds: []domain.AIKindState{{Kind: domain.AITurnSummary, On: true, Note: "one for each finished turn", Today: 2}, {Kind: domain.AISummary, On: true, Note: "when asked"}, {Kind: domain.AITopics, Note: "x", Settings: []string{"Sort Topics"}, Today: 1}, {Kind: domain.AIMessageCheck, On: true, Note: "reads", Today: 1}},
	}
}

func newPage(view domain.AIOverview) *Page {
	p := Spec().New().(*Page)
	p.Do(page.ShowHelpers{View: view}, data{})
	return p
}

func wants(t *testing.T, got string, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(got, w) {
			t.Errorf("%q is missing:\n%s", w, got)
		}
	}
}

func TestListOfCalls(t *testing.T) {
	for _, w := range []int{80, 132, 180} {
		p := newPage(calls())
		got := frame(p, data{}, w, 30)
		wants(t, got, "1 at work · 4 calls today · 14k tokens", "MABUCHII ITSELF", "4 today", "● Turn summaries", "8s", "is off", "EARLIER TODAY", "YESTERDAY", "✗ Summaries", "! Message check", "x stop")
		if strings.Contains(got, "$") {
			t.Errorf("a price in the list looks like a bill:\n%s", got)
		}
		if strings.Contains(got, "A pipeline") {
			t.Errorf("no pipeline has helpers:\n%s", got)
		}
	}
	p := newPage(calls())
	press(p, "show")
	if got := frame(p, data{}, 132, 30); strings.Contains(got, "EARLIER") || !strings.Contains(got, "Turn summaries") {
		t.Errorf("only what is at work:\n%s", got)
	}
	press(p, "show")
	if got := frame(p, data{}, 132, 30); strings.Contains(got, "Topics") || !strings.Contains(got, "exit 1") {
		t.Errorf("only what went wrong:\n%s", got)
	}
	press(p, "show")
	if got := frame(p, data{search: "sorted"}, 132, 30); strings.Contains(got, "exit 1") || !strings.Contains(got, "sorted 3 turns") {
		t.Errorf("only what was searched:\n%s", got)
	}
}

func TestCursorStaysOnItsCall(t *testing.T) {
	p := newPage(calls())
	frame(p, data{}, 132, 30)
	p.Do(page.Select{Index: 4}, data{})
	before, _ := p.focused()
	view := calls()
	view.Calls = append([]domain.AICall{{ID: 10, Kind: domain.AITurnSummary, StartedAt: now, State: domain.AIRunning}}, view.Calls...)
	p.Do(page.ShowHelpers{View: view}, data{})
	if after, _ := p.focused(); after.ID != before.ID {
		t.Errorf("the cursor went from %d to %d", before.ID, after.ID)
	}
	press(p, "fold")
	if got := frame(p, data{}, 132, 30); !strings.Contains(got, "hidden") {
		t.Errorf("the group is hidden:\n%s", got)
	}
	press(p, "fold")
	if got := frame(p, data{}, 132, 30); strings.Contains(got, "hidden") {
		t.Errorf("the group is back:\n%s", got)
	}
}

func TestOneCall(t *testing.T) {
	view := calls()
	open := func(i int) *Page {
		p := newPage(view)
		p.open = view.Calls[i].ID
		p.Do(page.ShowHelpers{View: view, Open: view.Calls[i]}, data{})
		return p
	}
	for i, words := range [][]string{
		{"at work, 8s", "For a turn in “Alpha”. Started by Mabuchii", "Sum this up", "Nothing yet", "x stop"},
		{"done in 5s", "Removed. Texts are kept for 30 days", "Sorted 3 turns", "3.2k read, 80 written", "would cost $0.012 at API prices · runs on your plan"},
		{"never finished", "does not keep the text of a message", "Mabuchii was closed"},
		{"failed after 1m 30s", "Started by You", "more lines: o shows all", "exit 1", "not told"},
	} {
		for _, w := range []int{80, 132, 180} {
			got := strings.Join(strings.Fields(strings.ReplaceAll(frame(open(i), data{}, w, 34), "│", " ")), " ")
			if w == 80 {
				words = words[:1]
			}
			wants(t, got, words...)
		}
	}
	p := open(3)
	frame(p, data{}, 132, 30)
	press(p, "whole")
	if f := p.Facts(data{}); f.Cursor.Size < 2 || f.Extra["nestedNav"] != "true" {
		t.Error("all of the text scrolls and esc leaves the open call")
	}
	press(p, "esc")
	if p.open == 0 {
		t.Error("esc shows less first")
	}
	if press(p, "esc"); p.open != 0 {
		t.Error("then it goes back to the list")
	}
}

func TestStopAndGo(t *testing.T) {
	p := newPage(calls())
	frame(p, data{}, 132, 30)
	bound, ok := press(p, "stop")[0].(page.Bound) // that asks first
	if !ok || bound.Action != "helper.stop" || fmt.Sprint(bound.Args["number"]) != "9" {
		t.Errorf("%+v", bound)
	}
	if to, ok := press(p, "about")[0].(page.Open); !ok || to.Ref.ID != "t9" {
		t.Errorf("%+v", to)
	}
	p.Do(page.Select{Index: 1}, data{})
	if _, ok := press(p, "stop")[0].(page.Status); !ok {
		t.Error("what does not run cannot be stopped")
	}
}

func TestHelpersOfAPipeline(t *testing.T) {
	view := calls()
	for i := range 2 {
		view.Calls = append(view.Calls, domain.AICall{ID: int64(20 + i), Kind: domain.AIHelper, Name: fmt.Sprint("reader ", i), About: "reads", State: domain.AIRunning, StartedAt: now, RunID: "r1", Run: "Look for bugs", Size: "medium", Nth: i + 1, Most: 3})
	}
	wants(t, frame(newPage(view), data{}, 132, 34), "Look for bugs", "medium  2 of 3 helpers", "● reader 0", "MABUCHII ITSELF")
}

func TestAnswerIsReadable(t *testing.T) {
	got := plainJSON("```json\n{\"title\":\"Fast: \\\"again\\\"\",\"points\":[\"one\",\"two\"],\"none\":[],\"ok\":true}\n```")
	if want := "title: Fast: \"again\"\npoints: \n- one\n- two\nnone: \nok: true"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got := plainJSON("{ not JSON"); got != "{ not JSON" {
		t.Error(got)
	}
}

func TestInspectorShowsWhatHasTheFocus(t *testing.T) {
	p := newPage(calls())
	frame(p, data{}, 132, 30)
	for i, words := range [][]string{
		0: {"Turn summaries", "at work, 8s", "a turn in “Alpha”", "Started by", "haiku", "x stop it", "enter open it", "a what it is about"},
		2: {"Topics", "off", "the setting “Sort Topics”", "1 call", "enter open the last one"},
		5: {"Message check", "never finished", "Mabuchii was closed", "Texts not kept"},
	} {
		if words == nil {
			continue
		}
		p.Do(page.Select{Index: i}, data{})
		about := p.Facts(data{}).About
		wants(t, strings.NewReplacer("[", "", "]", "").Replace(fmt.Sprint(about.Title, about.Line, about.Facts, about.Keys)), words...)
	}
	press(p, "fold")
	if about := p.Facts(data{}).About; about == nil || about.Line != "hidden" {
		t.Errorf("%+v", about)
	}
}

// n and N also stop on a kind of call that does not run now.
func TestFoundHasTheKinds(t *testing.T) {
	name := domain.AIKindName(domain.AISummary)
	p := newPage(calls())
	p.Do(page.Settle{W: 132, H: 30}, data{search: name})
	at, _ := p.Found(data{}, domain.CompileFilterMode(domain.ResolveFilterMode(nil, ""), name))
	for _, i := range at {
		if p.rows[i].kind == domain.AISummary {
			return
		}
	}
	t.Errorf("%q is not among the rows %v", name, at)
}

func TestFocusedAICallRecord(t *testing.T) {
	view := calls()
	view.Calls[0].Harness = "claude"
	view.Calls[1].Harness = "gemini"
	view.Kinds = append(view.Kinds, domain.AIKindState{Kind: domain.AIAgentTasks, On: true, Note: "none yet"})

	p := newPage(view)
	frame(p, data{}, 132, 30)

	// Row 0: running Turn summaries call (ID 9).
	f := p.Facts(data{})
	if !f.HasFocused || f.Focused.Kind != "ai_call" || f.Focused.ID != "9" {
		t.Fatalf("row 0 focused = (%v, %s), want ai_call:9", f.HasFocused, f.Focused.Ref())
	}
	if f.Focused.Title() != "Turn summaries" || f.Focused.StringProp("model") != "haiku" ||
		f.Focused.StringProp("harness") != "claude" || f.Focused.StringProp("state") != domain.AIRunning ||
		f.Focused.StringProp("duration") != "8s" || f.Focused.StringProp("startedAt") == "" {
		t.Fatalf("row 0 props = %+v", f.Focused.Props)
	}
	refs, _ := f.Focused.Props["refs"].([]string)
	if len(refs) != 1 || refs[0] != "turn:t9" {
		t.Fatalf("row 0 refs = %#v, want [turn:t9]", f.Focused.Props["refs"])
	}

	// Row 5 (Earlier today, Topics ID 8): completed call with tokens, price, onPlan, result, timestamps.
	idx8 := -1
	for i, r := range p.rows {
		if r.kind == "" && r.call.ID == 8 {
			idx8 = i
			break
		}
	}
	if idx8 < 0 {
		t.Fatalf("could not find call 8 row in %+v", p.rows)
	}
	p.Do(page.Select{Index: idx8}, data{})
	f = p.Facts(data{})
	if !f.HasFocused || f.Focused.Kind != "ai_call" || f.Focused.ID != "8" {
		t.Fatalf("call 8 focused = (%v, %s), want ai_call:8", f.HasFocused, f.Focused.Ref())
	}
	if f.Focused.IntProp("tokensIn") != 3200 || f.Focused.IntProp("tokensOut") != 80 ||
		f.Focused.StringProp("price") != "0.012" || !f.Focused.BoolProp("onPlan") ||
		f.Focused.StringProp("harness") != "gemini" || f.Focused.StringProp("result") != "sorted 3 turns" ||
		f.Focused.StringProp("endedAt") == "" || f.Focused.StringProp("duration") != "5s" {
		t.Fatalf("call 8 props = %+v", f.Focused.Props)
	}

	// Kind row with no call yet -> HasFocused is false (falls back to About).
	idxEmptyKind := -1
	for i, r := range p.rows {
		if r.kind == domain.AIAgentTasks {
			idxEmptyKind = i
			break
		}
	}
	if idxEmptyKind < 0 {
		t.Fatalf("could not find empty kind row in %+v", p.rows)
	}
	p.Do(page.Select{Index: idxEmptyKind}, data{})
	if f := p.Facts(data{}); f.HasFocused || f.About == nil {
		t.Fatalf("empty kind row = hasFocused:%v about:%+v, want false with About fallback", f.HasFocused, f.About)
	}

	// Hidden/folded group -> HasFocused is false (falls back to About).
	p.Do(page.Select{Index: 0}, data{})
	press(p, "fold")
	frame(p, data{}, 132, 30)
	if f := p.Facts(data{}); f.HasFocused || f.About == nil || f.About.Line != "hidden" {
		t.Fatalf("folded group = hasFocused:%v about:%+v, want false with hidden About", f.HasFocused, f.About)
	}

	// Open call view -> exposes the open ai_call record with full texts.
	openCall := view.Calls[0]
	openCall.Rules = "Be brief"
	openCall.Answer = "Summary ready"
	pOpen := newPage(view)
	pOpen.open = openCall.ID
	pOpen.Do(page.ShowHelpers{View: view, Open: openCall}, data{})
	if f := pOpen.Facts(data{}); !f.HasFocused || f.Focused.Kind != "ai_call" || f.Focused.ID != "9" ||
		f.Focused.StringProp("rules") != "Be brief" || f.Focused.StringProp("answer") != "Summary ready" {
		t.Fatalf("open call focused = (%v, %+v)", f.HasFocused, f.Focused)
	}
}

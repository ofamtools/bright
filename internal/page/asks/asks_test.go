package asks

import (
	"encoding/json"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot // the methods that these pages do not use
	records       []domain.Record
	search        string
	dots          []domain.DotSpec
}

var testSnapVer atomic.Int64

func (data) Version() int64                          { return testSnapVer.Add(1) }
func (data) Epoch() int64                            { return 0 }
func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (d data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return d.dots, render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1}
}
func (d data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d data) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(slices.DeleteFunc(slices.Clone(d.records), func(r domain.Record) bool { return r.Kind != kind }))
}
func (d data) Record(ref domain.Ref) (domain.Record, bool) {
	at := slices.IndexFunc(d.records, func(r domain.Record) bool { return r.Ref() == ref })
	if at < 0 {
		return domain.Record{}, false
	}
	return d.records[at], true
}
func (d data) Flag(_ string, on bool) bool { return on }
func (d data) Now() time.Time              { return noon }
func (d data) Search() string              { return d.search }
func (d data) PaneTitle(id string) string  { return "Pane " + id }
func (d data) TaskTitle(id string) string  { return "Task " + id }

var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

type props = map[string]any

func rec(kind, id string, ago time.Duration, p props) domain.Record {
	at := noon.Add(-ago)
	return domain.Record{Kind: kind, ID: id, Props: p, CreatedAt: at, UpdatedAt: at}
}

func decisions() data {
	return data{records: []domain.Record{
		rec("decision", "one", time.Hour, props{"title": "Which day?", "status": "open", "paneId": "a", "groupId": "g", "groupOrder": 1,
			"choices": []any{"Today", "Monday"}, "recommended": "Monday", "details": "The **release** is ready."}),
		rec("decision", "two", time.Hour, props{"title": "Which parts?", "status": "open", "paneId": "a", "groupId": "g", "groupOrder": 2,
			"choices": []any{"Menu", "Badge", "Page"}, "several": true}),
		rec("decision", "free", 3*time.Hour, props{"title": "What name?", "status": "open", "paneId": "b"}),
		rec("decision", "done", 9*time.Hour, props{"title": "Old one?", "status": "answered", "answer": "Yes", "choices": []any{"Yes", "No"}}),
		rec("question", "qst-0a1b2c3d", time.Hour, props{"title": "Seen in a pane?", "status": "open", "direction": "from_agent"}),
		rec("question", "mine", time.Hour, props{"title": "Why two rules?", "status": "answered", "answer": "Because.", "questionKind": "my_question"}),
	}}
}

func settled(p page.Page, s page.Snapshot, w, h int) page.Page {
	p.Do(page.Settle{W: w, H: h}, s)
	return p
}

func do(p page.Page, s page.Snapshot, name string, n int) []page.Effect {
	return p.Do(page.Command{Name: name, N: n}, s)
}

func frame(p page.Page, s page.Snapshot, w, h int) string {
	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	var out strings.Builder
	for y := range h {
		for x := range w {
			out.WriteRune(max(' ', scr.CellAt(x, y).Rune))
		}
		out.WriteString("\n")
	}
	return out.String()
}

func wantText(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(got, part) {
			t.Fatalf("%q is missing in:\n%s", part, got)
		}
	}
}

func newDecisions() page.Page { spec, _ := Specs(); return spec.New() }
func newMine() page.Page      { _, spec := Specs(); return spec.New() }

func TestDecisionsAreAnsweredTogether(t *testing.T) {
	s := decisions()
	p := settled(newDecisions(), s, 140, 40)
	got := frame(p, s, 140, 40)
	wantText(t, got, "Open (3)", "Which day?", "Pane a", "The release is ready.", "PICK ONE", "( ) 2  Monday  suggested", "a to add a note")
	if strings.Contains(got, "Seen in a pane?") || strings.Contains(got, "Why two rules?") {
		t.Fatalf("only decisions belong here:\n%s", got)
	}

	do(p, s, "text", 0)
	do(p, s, "pick", 0)
	do(p, s, "pick", 1) // one option only: it takes the place of the first
	do(p, s, "next", 1)
	if f := p.Facts(s); f.Focused.ID != "two" || f.Extra["stop"] != "option:0" {
		t.Fatalf("on %q %v", f.Focused.ID, f.Extra)
	}
	do(p, s, "pick", 2)
	do(p, s, "pick", 0)
	do(p, s, "notes", 0)
	for _, r := range "later" {
		p.Do(page.Type{Rune: r}, s)
	}
	wantText(t, frame(p, s, 140, 40), "PICK ONE OR MORE", "[x] 1  Menu", "[ ] 2  Badge", "[x] 3  Page", "later")

	out := do(p, s, "send", 0)
	run, ok := out[len(out)-1].(page.Run)
	want := []any{
		map[string]any{"id": "one", "notes": "", "picked": []string{"Monday"}},
		map[string]any{"id": "two", "notes": "later", "picked": []string{"Menu", "Page"}},
	}
	if !ok || run.Action != answerAction || !reflect.DeepEqual(run.Args["answers"], want) {
		t.Fatalf("send asked for %v", out)
	}
}

func TestFailedSendKeepsTheDraft(t *testing.T) {
	s := decisions()
	p := settled(newDecisions(), s, 140, 40)
	do(p, s, "pick", 0)
	do(p, s, "send", 0)
	p.Do(page.Finished{Action: answerAction, Err: fmt.Errorf("offline")}, s)
	if p.Facts(s).Extra["drafted"] == "" {
		t.Fatal("the draft is gone after an error")
	}
	do(p, s, "send", 0)
	p.Do(page.Finished{Action: answerAction}, s)
	if p.Facts(s).Extra["drafted"] != "" {
		t.Fatal("the draft is still there after it was sent")
	}
	if f := p.Facts(s); f.Focused.ID != "two" {
		t.Fatalf("after sending one, the rest of the group is next, not %q", f.Focused.ID)
	}
}

func TestDecisionViews(t *testing.T) {
	s := decisions()
	p := settled(newDecisions(), s, 140, 40)
	for _, want := range [][]string{{"Answered (1)", "Old one?", "(•) 1  Yes"}, {"All (4)", "Which day?", "Old one?"}, {"Read off the screen (1)", "Seen in a pane?", "read off the terminal", "Collecting is off"}, {"Open (3)"}} {
		do(p, s, "view", 0)
		wantText(t, frame(p, s, 140, 40), want...)
	}
	for id, view := range map[string]string{"done": "All", "qst-0a1b2c3d": "Read off the screen", "free": ""} {
		p := settled(newDecisions(), s, 140, 40)
		r := s.records[slices.IndexFunc(s.records, func(r domain.Record) bool { return r.ID == id })]
		p.Do(page.Reveal{Record: r}, s)
		if f := p.Facts(s); f.Focused.ID != id {
			t.Fatalf("reveal %s went to %s", id, f.Focused.ID)
		}
		wantText(t, frame(p, s, 140, 40), view)
	}
}

func TestLongTextScrollsWhileItHasTheFocus(t *testing.T) {
	var details []string
	for i := range 60 {
		details = append(details, fmt.Sprintf("- point %d", i))
	}
	s := data{records: []domain.Record{rec("decision", "long", time.Hour, props{"title": strings.Repeat("Why this long title ", 12) + "END", "status": "open", "choices": []any{"A", "B"}, "details": strings.Join(details, "\n")})}}
	p := settled(newDecisions(), s, 100, 24)
	do(p, s, "text", 0)
	wantText(t, frame(p, s, 100, 24), "END", "lines · ctrl+b ctrl+f")
	if stop := p.Facts(s).Extra["stop"]; stop != stopText {
		t.Fatalf("a text that does not fit has to be read first, the focus is on %q", stop)
	}
	do(p, s, "scroll", 1)
	if strings.Contains(frame(p, s, 100, 24), "END") {
		t.Fatal("ctrl+f did not scroll")
	}
	for range 40 {
		do(p, s, "move", 1)
	}
	wantText(t, frame(p, s, 100, 24), "[ Send ]", "( ) 2  B", "point 59")
	for range 40 {
		do(p, s, "move", -1)
	}
	wantText(t, frame(p, s, 100, 24), "END")
}

func TestMyQuestionsShowTheWholeAnswer(t *testing.T) {
	s := decisions()
	s.records = append(s.records,
		rec("question", "old", 30*time.Hour, props{"title": "How does the cache know?", "status": "answered", "answer": "It **compares** the epoch.", "direction": "from_user", "paneId": "b", "taskId": "t"}),
		rec("turn", "t1", 31*time.Hour, props{"paneId": "b", "prompt": "start?"}),
		rec("turn", "t2", 30*time.Hour, props{"paneId": "b", "prompt": "thanks"}))
	p := settled(newMine(), s, 140, 40)
	wantText(t, frame(p, s, 140, 40), "2 questions", "TODAY", "YESTERDAY", "Why two rules?", "Because.")
	p.Do(page.Select{Index: 1}, s)
	wantText(t, frame(p, s, 140, 40), "Pane: Pane b", "Task: Task t", "It compares the epoch.")
	if out := do(p, s, "place", 0); len(out) != 1 || out[0].(page.Open).Ref != (domain.Ref{Kind: "turn", ID: "t2"}) {
		t.Fatalf("enter opened %v", out)
	}
	s.records[len(s.records)-2].Props["prompt"] = "How does the cache know? Tell me"
	if out := do(p, s, "place", 0); out[0].(page.Open).Ref.ID != "t1" {
		t.Fatalf("enter must open the text that has the question, not %v", out)
	}
	do(p, s, "view", 0)
	wantText(t, frame(p, s, 140, 40), "Pane b", "no pane")
	s.search = "epoch"
	settled(p, s, 140, 40)
	if got := frame(p, s, 140, 40); strings.Contains(got, "Why two rules?") {
		t.Fatalf("the search must look in answers and leave out the rest:\n%s", got)
	}
}

func TestHeaderDotsLeaveTheViewsReadable(t *testing.T) {
	s := decisions()
	s.dots = []domain.DotSpec{{Kind: "page", Glyph: "▤"}, {Kind: "pr", Glyph: "⌥"}}
	decisionsPage, minePage := Specs()
	for _, w := range []int{70, 90, 120, 160} {
		for name, tc := range map[string]struct {
			p    page.Page
			want []string
		}{
			"decisions": {settled(decisionsPage.New(), s, w, 30), []string{"Read off the screen"}},
			"mine":      {settled(minePage.New(), s, w, 30), []string{"By day", "By pane", "1 question"}},
		} {
			head := strings.Split(frame(tc.p, s, w, 30), "\n")[1]
			for _, want := range tc.want {
				if !strings.Contains(head, want) {
					t.Errorf("%s at %d: %q is not in the header %q", name, w, want, head)
				}
			}
			if w >= 120 && !strings.Contains(head, "▤⌥") {
				t.Errorf("%s at %d: no dots in the header %q", name, w, head)
			}
		}
	}
}

// reloaded is the page after g U: kept as JSON, resumed in a new one, and settled.
func reloaded(t *testing.T, p page.Page, s page.Snapshot, w, h int) (page.Page, string) {
	t.Helper()
	raw, err := json.Marshal(p.(page.Keeper).Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	next := newDecisions()
	next.(page.Keeper).Resume(raw, s)
	return settled(next, s, w, h), string(raw)
}

func TestReloadKeepsTheStopAndTheNote(t *testing.T) {
	s := decisions()
	p := settled(newDecisions(), s, 140, 40)
	do(p, s, "text", 0)
	do(p, s, "pick", 1)
	p, _ = reloaded(t, p, s, 140, 40)
	if f := p.Facts(s); f.Focused.ID != "one" || f.Extra["stop"] != "option:1" || f.Extra["side"] != "text" {
		t.Fatalf("resumed on %q %v", f.Focused.ID, f.Extra)
	}

	do(p, s, "notes", 0) // the decision has a draft already
	for _, r := range "later" {
		p.Do(page.Type{Rune: r}, s)
	}
	p, raw := reloaded(t, p, s, 140, 40)
	if n := strings.Count(raw, `"one":`); n != 1 {
		t.Fatalf("the draft is kept %d times in %s", n, raw)
	}
	if f := p.Facts(s); !f.Editing || f.EditText != "later" || f.Caret != 5 || f.Extra["stop"] != stopNotes {
		t.Fatalf("resumed the note as %+v", f)
	}
	wantText(t, frame(p, s, 140, 40), "(•) 2  Monday", "later")
}

func TestReloadStartsAtTheTopWhenTheDecisionIsGone(t *testing.T) {
	s := decisions()
	p := settled(newDecisions(), s, 140, 40)
	do(p, s, "text", 0)
	do(p, s, "pick", 1)
	raw, err := json.Marshal(p.(page.Keeper).Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	s.records = s.records[1:]
	next := newDecisions()
	next.(page.Keeper).Resume(raw, s)
	settled(next, s, 140, 40)
	if f := next.Facts(s); f.Focused.ID != "two" || f.Extra["stop"] != "option:0" {
		t.Fatalf("resumed on %q %v", f.Focused.ID, f.Extra)
	}
}

func TestStayingOnADecisionKeepsItsStopAndScroll(t *testing.T) {
	s := decisions()
	s.records = s.records[:1]
	s.records[0].Props["details"] = strings.Repeat("- point\n", 60)
	p := settled(newDecisions(), s, 100, 24)
	do(p, s, "text", 0)
	do(p, s, "pick", 1)
	want := frame(p, s, 100, 24)
	for name, in := range map[string]page.Intent{
		"click": page.Click{Kind: "row", Double: true}, "wheel": page.Wheel{Kind: "row", Delta: -1},
		"select": page.Select{}, "tab": page.Command{Name: "next", N: 1},
	} {
		p.Do(in, s)
		if stop := p.Facts(s).Extra["stop"]; stop != "option:1" {
			t.Errorf("%s moved the stop to %q", name, stop)
		}
		if got := frame(p, s, 100, 24); got != want {
			t.Errorf("%s changed the picture to:\n%s", name, got)
		}
	}
}

func TestAsksExposeGuardsAndHandleEsc(t *testing.T) {
	decSpec, mineSpec := Specs()
	if decSpec.KeysFirst || mineSpec.KeysFirst {
		t.Fatalf("Specs KeysFirst = (%v, %v), want (false, false)", decSpec.KeysFirst, mineSpec.KeysFirst)
	}
	s := decisions()
	p := settled(newDecisions(), s, 100, 24)
	if f := p.Facts(s); f.Guards["side"] != "list" || f.Extra["nestedNav"] != "" {
		t.Fatalf("decisions list facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	do(p, s, "text", 0)
	do(p, s, "pick", 0)
	if f := p.Facts(s); f.Guards["side"] != "text" || f.Guards["drafted"] != "true" || f.Extra["nestedNav"] != "true" {
		t.Fatalf("decisions text facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	do(p, s, "esc", 0)
	if f := p.Facts(s); f.Guards["side"] != "list" || f.Extra["nestedNav"] != "" {
		t.Fatalf("decisions after esc = guards:%v extra:%v", f.Guards, f.Extra)
	}

	m := settled(newMine(), s, 100, 24)
	do(m, s, "text", 0)
	if f := m.Facts(s); f.Guards["side"] != "text" || f.Extra["nestedNav"] != "true" {
		t.Fatalf("mine text facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	do(m, s, "esc", 0)
	if f := m.Facts(s); f.Guards["side"] != "list" || f.Extra["nestedNav"] != "" {
		t.Fatalf("mine after esc = guards:%v extra:%v", f.Guards, f.Extra)
	}
	if got := settled(newDecisions(), s, 100, 24).Facts(s).NewKind; got != domain.AskDecision {
		t.Fatalf("decisions NewKind = %q, want %q", got, domain.AskDecision)
	}
	if got := m.Facts(s).NewKind; got != domain.AskQuestion {
		t.Fatalf("mine NewKind = %q, want %q", got, domain.AskQuestion)
	}
}

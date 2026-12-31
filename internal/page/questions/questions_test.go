package questions

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot // the methods that this page does not use
	questions     []domain.Record
	search        string
	flags         map[string]bool
}

func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (d data) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(slices.DeleteFunc(slices.Clone(d.questions), func(q domain.Record) bool { return q.Kind != kind }))
}
func (d data) Style(string) (string, string)  { return "?", "amber" }
func (d data) Starred(rec domain.Record) bool { return rec.BoolProp("starred") }
func (d data) Now() time.Time                 { return time.Time{} }
func (d data) TaskTitle(id string) string     { return id }
func (d data) PaneTitle(id string) string     { return id }
func (d data) Search() string                 { return d.search }
func (d data) Flag(name string, fallback bool) bool {
	if d.flags != nil {
		if v, ok := d.flags[name]; ok {
			return v
		}
	}
	return fallback
}

// twoGroups has group A with a choice question and a free one, and group B with one.
func twoGroups() data {
	q := func(id, group string, order int, choices ...any) domain.Record {
		props := map[string]any{"title": "Question " + id, "status": "open", "groupId": group, "groupTitle": "Group " + group, "groupOrder": order}
		if len(choices) > 0 {
			props["choices"] = choices
		}
		return domain.Record{Kind: "decision", ID: id, Props: props}
	}
	return data{questions: []domain.Record{q("a1", "A", 1, "Red", "Blue"), q("a2", "A", 2), q("b1", "B", 1)}}
}

func command(p page.Page, s page.Snapshot, name string, n int) []page.Effect {
	return p.Do(page.Command{Name: name, N: n}, s)
}

// answers returns the id=answer pairs that the effects ask to submit.
func answers(effects []page.Effect) []string {
	var out []string
	for _, e := range effects {
		if run, ok := e.(page.Run); ok {
			for _, a := range run.Args["answers"].([]any) {
				m := a.(map[string]any)
				out = append(out, m["id"].(string)+"="+m["answer"].(string))
			}
		}
	}
	return out
}

func TestSubmitKeepsDraftsUntilItSucceeds(t *testing.T) {
	s := twoGroups()
	p := Spec().New()
	command(p, s, "choose", 2)
	command(p, s, "next", 0)
	command(p, s, "edit", 0)
	for _, r := range "hi" {
		p.Do(page.Type{Rune: r}, s)
	}
	want := []string{"a1=Blue", "a2=hi"}
	if got := answers(command(p, s, "submit", 0)); !slices.Equal(got, want) {
		t.Fatalf("submit asked for %v, want %v", got, want)
	}
	if p.Facts(s).Editing {
		t.Fatal("submit must end editing")
	}

	p.Do(page.Finished{Action: answerAction, Err: errors.New("disk full")}, s)
	if got := answers(command(p, s, "submit", 0)); !slices.Equal(got, want) {
		t.Fatalf("after a failed submit a retry asked for %v, want %v", got, want)
	}

	p.Do(page.Show{Record: s.questions[2]}, s)
	command(p, s, "edit", 0)
	p.Do(page.Type{Rune: 'x'}, s)
	command(p, s, "leave", 0)
	p.Do(page.Finished{Action: answerAction}, s)
	if got := answers(command(p, s, "submit", 0)); !slices.Equal(got, []string{"b1=x"}) {
		t.Fatalf("group B's draft was not part of the submit and must stay, got %v", got)
	}
	p.Do(page.Show{Record: s.questions[0]}, s)
	if got := answers(command(p, s, "submit", 0)); got != nil {
		t.Fatalf("submitted drafts must be gone, got %v", got)
	}
}

func TestChangingGroupGoesToItsFirstQuestion(t *testing.T) {
	s := twoGroups()
	p := Spec().New()
	p.Do(page.Select{Index: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "a2" {
		t.Fatalf("focused %q, want a2", got)
	}
	p.Do(page.Window{Step: -1}, s)
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Select{Index: 0}, s)
	if got := p.Facts(s).Focused.ID; got != "a1" {
		t.Fatalf("focused %q after changing group, want a1", got)
	}
}

func TestShowRevealsAnsweredQuestion(t *testing.T) {
	s := twoGroups()
	s.questions[2].Props["status"] = "answered"
	p := Spec().New()
	p.Do(page.Show{Record: s.questions[2]}, s)
	if got := p.Facts(s).Focused.ID; got != "b1" {
		t.Fatalf("focused %q, want b1 although the filter was open", got)
	}
}

func TestFactsGuardTheKeys(t *testing.T) {
	s := twoGroups()
	p := Spec().New()
	f := p.Facts(s)
	if f.Extra["focus"] != "question" || f.Extra["choice2"] == "" || f.Extra["choice3"] != "" || f.Extra["drafted"] != "" {
		t.Fatalf("on a question with two choices: %v", f.Extra)
	}
	p.Do(page.Select{Index: 2}, s)
	if f = p.Facts(s); f.Extra["focus"] != "submit" || f.Focused.ID != "a2" {
		t.Fatalf("on the submit row: %v focused %q", f.Extra, f.Focused.ID)
	}
	s.search = "matches nothing"
	if f = p.Facts(s); f.HasFocused || f.Cursor.Size != 0 || f.Extra["focus"] != "" {
		t.Fatalf("with no questions: %+v", f)
	}
}

// draw is the text of one frame, and the screen it is on.
func draw(p page.Page, s page.Snapshot, w, h int) (string, *render.Screen) {
	screen := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	var b strings.Builder
	for y := range h {
		for x := range w {
			b.WriteRune(max(' ', screen.CellAt(x, y).Rune))
		}
	}
	return b.String(), screen
}

// holds evaluates a key's guard as the shell does.
func holds(when string, extra map[string]string) bool {
	for clause := range strings.SplitSeq(when, "&&") {
		clause = strings.TrimSpace(clause)
		name, want, equals := strings.Cut(clause, "==")
		switch {
		case equals && extra[name] != want,
			!equals && strings.HasPrefix(clause, "!") && extra[clause[1:]] != "",
			!equals && !strings.HasPrefix(clause, "!") && clause != "" && extra[clause] == "":
			return false
		}
	}
	return true
}

// tallSheet is group A with 40 lines of details on its first question, and what the shell
// does for one key: the page's own key wins over the row motion.
func tallSheet() (p page.Page, s data, press func(key string) string) {
	s = twoGroups()
	var details []string
	for i := range 40 {
		details = append(details, fmt.Sprintf("detail-%02d", i))
	}
	s.questions[0].Props["details"] = strings.Join(details, "\n")
	spec := Spec()
	p = spec.New()
	settled := func() string {
		p.Do(page.Settle{W: 100, H: 24}, s)
		text, _ := draw(p, s, 100, 24)
		return text
	}
	settled()
	return p, s, func(key string) string {
		f := p.Facts(s)
		switch {
		case key == "j" && f.Guards["cardDown"] == "true":
			p.Do(page.Command{Name: "scroll_down"}, s)
			return settled()
		case key == "k" && f.Guards["cardUp"] == "true":
			p.Do(page.Command{Name: "scroll_up"}, s)
			return settled()
		case key == "i" && f.Guards["focus"] == "question":
			p.Do(page.Command{Name: "edit"}, s)
			return settled()
		}
		for _, k := range spec.Keys {
			if k.Name == key && k.Mode == "normal" && holds(k.When, f.Extra) {
				p.Do(k.Intent, s)
				return settled()
			}
		}
		step, ok := map[string]int{"j": 1, "k": -1}[key]
		if !ok {
			return settled()
		}
		p.Do(page.Select{Index: max(0, min(f.Cursor.At+step, f.Cursor.Size-1))}, s)
		return settled()
	}
}

func TestRowKeysScrollThroughATallCard(t *testing.T) {
	p, s, press := tallSheet()
	seen, last := press(""), ""
	if !strings.Contains(seen, "more lines") || strings.Contains(seen, "detail-39") {
		t.Fatal("a card that is cut must say how many lines are hidden")
	}
	for range 40 {
		text := press("j")
		if p.Facts(s).Focused.ID != "a1" {
			break
		}
		seen, last = seen+text, text
	}
	for i := range 40 {
		if want := fmt.Sprintf("detail-%02d", i); !strings.Contains(seen, want) {
			t.Fatalf("j never showed %s", want)
		}
	}
	for _, want := range []string{"1. Red", "2. Blue", "to pick choice", "↑"} {
		if !strings.Contains(last, want) {
			t.Fatalf("the end of the card must show %q", want)
		}
	}
	if got := p.Facts(s).Focused.ID; got != "a2" {
		t.Fatalf("j past the end is on %q, want a2", got)
	}
	if text := press("k"); p.Facts(s).Focused.ID != "a1" || !strings.Contains(text, "2. Blue") {
		t.Fatal("k into a tall card must show its end")
	}
	if text := press("k"); !strings.Contains(text, "↓ 3 more lines") {
		t.Fatal("k must scroll back inside the card")
	}
	p.Do(page.Select{Index: 0}, s)
	if text := press(""); !strings.Contains(text, "detail-00") {
		t.Fatal("a jump to the card must show its start")
	}
}

func TestAnsweringATallCardShowsWhatChanges(t *testing.T) {
	p, s, press := tallSheet()
	if text := press("2"); !strings.Contains(text, "1. Red") || !strings.Contains(text, "● 2. Blue") {
		t.Fatal("picking a choice must show the choices")
	}
	p.Do(page.Select{Index: 0}, s)
	press("i")
	for _, r := range "typed" {
		p.Do(page.Type{Rune: r}, s)
	}
	text := press("")
	_, screen := draw(p, s, 100, 24)
	x, y, on := screen.Cursor()
	if !strings.Contains(text, "Bluetyped") || !on || screen.CellAt(x-1, y).Rune != 'd' {
		t.Fatalf("the answer box and its cursor must show while editing, cursor %d,%d %v", x, y, on)
	}
}

func TestDrawChangesNothing(t *testing.T) {
	s := twoGroups()
	s.questions[1].Props["details"] = strings.Repeat("Long context that wraps. ", 60)
	p := Spec().New()
	p.Do(page.Select{Index: 2}, s)
	frame := func(w, h int) string {
		text, _ := draw(p, s, w, h)
		return text
	}
	p.Do(page.Settle{W: 100, H: 24}, s)
	want := frame(100, 24)
	if !strings.Contains(want, "Submit") && !strings.Contains(want, "No drafted answers") {
		t.Fatal("Settle must scroll to the submit row")
	}
	frame(60, 12) // an area it was not settled for
	if frame(100, 24) != want {
		t.Fatal("drawing changed the page")
	}
}

func TestClassifyQuestionKinds(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"explicit for_me", map[string]any{"questionKind": "for_me", "status": "open"}, KindForMe},
		{"explicit my_question", map[string]any{"questionKind": "my_question", "status": "answered"}, KindMyQuestion},
		{"legacy qa", map[string]any{"questionKind": "qa", "status": "answered"}, KindMyQuestion},
		{"questionKind overrides default from_agent direction", map[string]any{"questionKind": "my_question", "direction": "from_agent", "status": "answered"}, KindMyQuestion},
		{"direction from_user beats a filled-in for_me", map[string]any{"questionKind": "for_me", "direction": "from_user", "status": "open"}, KindMyQuestion},
		{"direction from_user", map[string]any{"direction": "from_user", "status": "answered"}, KindMyQuestion},
		{"direction from_agent stays for_me when answered", map[string]any{"direction": "from_agent", "status": "answered", "answer": "yes"}, KindForMe},
		{"tag my_question", map[string]any{"tags": []string{"question", "my_question"}, "status": "open"}, KindMyQuestion},
		{"tag qa", map[string]any{"tags": []string{"qa"}, "status": "open"}, KindMyQuestion},
		{"answered-only Q&A without choices or direction", map[string]any{"status": "answered", "answer": "29.6us per frame"}, KindMyQuestion},
		{"answered choice question without direction stays for_me", map[string]any{"status": "answered", "answer": "A", "choices": []any{"A", "B"}}, KindForMe},
		{"empty defaults to for_me", map[string]any{"status": "open"}, KindForMe},
		{"nil props defaults to for_me", nil, KindForMe},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := domain.Record{Kind: "question", ID: "q-1", Props: tc.props}
			if got := Classify(rec); got != tc.want {
				t.Fatalf("Classify(%v) = %q, want %q", tc.props, got, tc.want)
			}
		})
	}
}

func TestMyQuestionsNeverCountAsUnreadDecisions(t *testing.T) {
	s := data{
		questions: []domain.Record{
			{Kind: "question", ID: "agent-open-1", Props: map[string]any{"title": "Ship now?", "questionKind": "for_me", "status": "open"}},
			{Kind: "question", ID: "agent-open-legacy", Props: map[string]any{"title": "Legacy open?", "direction": "from_agent", "status": "open"}},
			{Kind: "question", ID: "agent-answered", Props: map[string]any{"title": "Already answered", "questionKind": "for_me", "status": "answered", "answer": "yes"}},
			{Kind: "question", ID: "mine-answered", Props: map[string]any{"title": "How does X work?", "questionKind": "my_question", "status": "answered", "answer": "Like this"}},
			{Kind: "question", ID: "mine-open", Props: map[string]any{"title": "Open owner note?", "questionKind": "my_question", "status": "open"}},
			{Kind: "question", ID: "qa-open", Props: map[string]any{"title": "Legacy QA open?", "questionKind": "qa", "status": "open"}},
			{Kind: "question", ID: "from-user-open", Props: map[string]any{"title": "From user open?", "direction": "from_user", "status": "open"}},
		},
	}
	if got := UnreadDecisionCount(s); got != 2 {
		t.Fatalf("UnreadDecisionCount = %d, want 2 (only open for_me questions)", got)
	}
	for _, q := range s.questions {
		want := q.ID == "agent-open-1" || q.ID == "agent-open-legacy"
		if got := domain.NeedsAnswer(q); got != want {
			t.Errorf("NeedsAnswer(%s) = %v, want %v", q.ID, got, want)
		}
	}
}

func TestSplitSectionsSeparatesAgentAndOwnerQuestions(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	s := data{
		questions: []domain.Record{
			{
				Kind: "question", ID: "q-qa-1", CreatedAt: now, UpdatedAt: now,
				Props: map[string]any{
					"title":        "How fast is the renderer?",
					"questionKind": "my_question",
					"direction":    "from_user",
					"status":       "answered",
					"answer":       "29.6 microseconds per frame.",
					"taskId":       "task-01",
					"groupTitle":   "Renderer Performance Q&A",
				},
			},
			{
				Kind: "question", ID: "q-qa-dismissed", CreatedAt: now, UpdatedAt: now,
				Props: map[string]any{
					"title":        "Dismissed Q&A",
					"questionKind": "qa",
					"status":       "dismissed",
					"answer":       "Old note",
					"groupTitle":   "Dismissed Log",
				},
			},
			{
				Kind: "question", ID: "q-agent-1", CreatedAt: now, UpdatedAt: now,
				Props: map[string]any{
					"title":        "Deploy to canary first?",
					"questionKind": "for_me",
					"direction":    "from_agent",
					"status":       "open",
					"taskId":       "task-01",
					"groupTitle":   "Deploy Decisions",
					"starred":      true,
				},
			},
		},
	}

	// Same taskId must still split into distinct groups ordered Questions for Me -> My Questions.
	groups := groupQuestions("open", s)
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups in split mode on open filter (dismissed hidden), got %d: %+v", len(groups), groups)
	}
	if groups[0].kind != KindForMe || groups[0].questions[0].ID != "q-agent-1" {
		t.Fatalf("first group must be Questions for Me, got %+v", groups[0])
	}
	if groups[1].kind != KindMyQuestion || groups[1].questions[0].ID != "q-qa-1" {
		t.Fatalf("second group must be My Questions, got %+v", groups[1])
	}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)
	frame, _ := draw(p, s, 120, 30)
	for _, want := range []string{
		"QUESTIONS FOR ME",
		"MY QUESTIONS",
		"Deploy Decisions",
		"Renderer Performance Q&A",
		"FOR ME",
		"MY Q&A",
		"★",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("split-sections frame missing %q:\n%s", want, frame)
		}
	}
	if strings.Index(frame, "QUESTIONS FOR ME") >= strings.Index(frame, "MY QUESTIONS") {
		t.Fatalf("QUESTIONS FOR ME must render above MY QUESTIONS:\n%s", frame)
	}
	if strings.Contains(frame, "Dismissed Log") {
		t.Fatalf("dismissed Q&A must stay hidden on open filter:\n%s", frame)
	}

	// Selecting second group focuses the My Questions sheet with logged answer label.
	p.Do(page.Window{Step: -1}, s)
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Settle{W: 120, H: 30}, s)
	frame2, _ := draw(p, s, 120, 30)
	for _, want := range []string{"Renderer Performance Q&A", "owner question log", "Logged answer", "29.6 microseconds"} {
		if !strings.Contains(frame2, want) {
			t.Errorf("My Questions sheet missing %q:\n%s", want, frame2)
		}
	}
}

func TestSplitSectionsOptOutFlag(t *testing.T) {
	s := data{
		flags: map[string]bool{"ui.questions_split_sections": false},
		questions: []domain.Record{
			{
				Kind: "question", ID: "q-agent-1",
				Props: map[string]any{"title": "Agent Q", "questionKind": "for_me", "status": "open", "groupId": "shared", "groupTitle": "Shared Group"},
			},
			{
				Kind: "question", ID: "q-qa-open",
				Props: map[string]any{"title": "Owner Open Q", "questionKind": "my_question", "status": "open", "groupId": "shared", "groupTitle": "Shared Group"},
			},
			{
				Kind: "question", ID: "q-qa-ans",
				Props: map[string]any{"title": "Owner Answered Q", "questionKind": "qa", "status": "answered", "answer": "Done", "groupId": "qa-only", "groupTitle": "Answered QA"},
			},
		},
	}

	// With split_sections=false, filter="open" strictly filters to open items and shares groupId.
	groups := groupQuestions("open", s)
	if len(groups) != 1 || len(groups[0].questions) != 2 {
		t.Fatalf("opt-out open groups = %+v, want 1 combined group with 2 open questions", groups)
	}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 28}, s)
	frame, _ := draw(p, s, 120, 28)
	if strings.Contains(frame, "QUESTIONS FOR ME") || strings.Contains(frame, "MY QUESTIONS") {
		t.Fatalf("opt-out mode must not draw section headings:\n%s", frame)
	}
	if strings.Contains(frame, "Answered QA") {
		t.Fatalf("opt-out open filter must hide answered Q&A:\n%s", frame)
	}
}

func TestShowMyQuestionKeepsOpenFilterInSplitMode(t *testing.T) {
	s := data{
		questions: []domain.Record{
			{Kind: "question", ID: "q-agent-1", Props: map[string]any{"title": "Agent Q", "questionKind": "for_me", "status": "open", "groupId": "g1", "groupTitle": "Agent Batch"}},
			{Kind: "question", ID: "q-qa-1", Props: map[string]any{"title": "Owner Q", "questionKind": "my_question", "status": "answered", "answer": "Yes", "groupId": "g2", "groupTitle": "Owner Log"}},
		},
	}
	p := Spec().New()
	p.Do(page.Show{Record: s.questions[1]}, s)
	if got := p.Facts(s).Focused.ID; got != "q-qa-1" {
		t.Fatalf("focused %q, want q-qa-1", got)
	}
	if p.(*Page).filter != "open" {
		t.Fatalf("filter changed to %q, want open preserved when my_question is already visible", p.(*Page).filter)
	}
}

func TestSplitSectionsScrollingWithManyGroups(t *testing.T) {
	var qs []domain.Record
	for i := range 6 {
		qs = append(qs, domain.Record{
			Kind: "question", ID: fmt.Sprintf("agent-%02d", i),
			Props: map[string]any{"title": fmt.Sprintf("Agent Q %d", i), "questionKind": "for_me", "status": "open", "groupId": fmt.Sprintf("ag-%02d", i), "groupTitle": fmt.Sprintf("Agent Group %02d", i)},
		})
	}
	for i := range 6 {
		qs = append(qs, domain.Record{
			Kind: "question", ID: fmt.Sprintf("mine-%02d", i),
			Props: map[string]any{"title": fmt.Sprintf("Owner Q %d", i), "questionKind": "my_question", "status": "answered", "answer": "Ans", "groupId": fmt.Sprintf("my-%02d", i), "groupTitle": fmt.Sprintf("Owner Group %02d", i)},
		})
	}
	s := data{questions: qs}
	p := Spec().New()
	p.Do(page.Window{Step: -1}, s)
	// Select the last My Questions group and settle in a compact viewport.
	p.Do(page.Select{Index: 11}, s)
	p.Do(page.Settle{W: 100, H: 18}, s)
	frame, _ := draw(p, s, 100, 18)
	if !strings.Contains(frame, "MY QUESTIONS") || !strings.Contains(frame, "Owner Group 05") {
		t.Fatalf("scrolling to last My Questions group must render section heading and selected group:\n%s", frame)
	}
}

func TestQuestionsVisualLineReadlineOperations(t *testing.T) {
	// W=60 -> side=24, sheet=36, pw=32, iw=28, edW=26.
	line0 := strings.Repeat("q", 26)
	sample := line0 + "REST"
	s := twoGroups()
	p := Spec().New()
	command(p, s, "next", 0) // focus a2 (free-text question)
	command(p, s, "edit", 0)
	for _, r := range sample {
		p.Do(page.Type{Rune: r}, s)
	}
	draw(p, s, 60, 20)

	p.Do(page.Edit{Op: "start"}, s)
	if at := p.Facts(s).Caret; at != 26 {
		t.Fatalf("ctrl+a caret = %d, want 26", at)
	}
	p.Do(page.Edit{Op: "end"}, s)
	if at := p.Facts(s).Caret; at != len(sample) {
		t.Fatalf("ctrl+e caret = %d, want %d", at, len(sample))
	}
	p.Do(page.Edit{Op: "kill-start"}, s)
	if got := p.(*Page).editor.String(); got != line0 {
		t.Fatalf("ctrl+u text = %q, want %q", got, line0)
	}

	// ctrl+k on visual line 0 kills only to end of line 0.
	p2 := Spec().New()
	command(p2, s, "next", 0)
	command(p2, s, "edit", 0)
	for _, r := range sample {
		p2.Do(page.Type{Rune: r}, s)
	}
	draw(p2, s, 60, 20)
	p2.Do(page.Edit{Op: "start"}, s) // 26
	p2.Do(page.Edit{Op: "left"}, s)  // 25 (line 0)
	p2.Do(page.Edit{Op: "start"}, s) // 0
	p2.Do(page.Edit{Op: "right"}, s) // 1
	p2.Do(page.Edit{Op: "kill-end"}, s)
	if got := p2.(*Page).editor.String(); got != "qREST" {
		t.Fatalf("ctrl+k text = %q, want %q", got, "qREST")
	}

	// Opt-out ui.readline_visual_lines=false falls back to logical lines.
	noVis := twoGroups()
	noVis.flags = map[string]bool{"ui.readline_visual_lines": false}
	p3 := Spec().New()
	command(p3, noVis, "next", 0)
	command(p3, noVis, "edit", 0)
	for _, r := range sample {
		p3.Do(page.Type{Rune: r}, noVis)
	}
	draw(p3, noVis, 60, 20)
	p3.Do(page.Edit{Op: "start"}, noVis)
	if at := p3.Facts(noVis).Caret; at != 0 {
		t.Fatalf("ctrl+a with ui.readline_visual_lines=false = %d, want 0", at)
	}
}

// Texts read off a terminal are in no view but their own, and a link to one still opens it.
func TestOffScreenTextsHaveTheirOwnView(t *testing.T) {
	s := data{questions: []domain.Record{
		{Kind: "question", ID: "ques-1", Props: map[string]any{"title": "Ship it?", "direction": "from_agent", "status": "open"}},
		{Kind: "question", ID: "qst-0a1b2c3d", Props: map[string]any{"title": "Seen in a pane?", "direction": "from_agent", "status": "open"}},
	}}
	p := Spec().New()
	for range 4 {
		frame, _ := draw(p, s, 120, 30)
		off := p.(*Page).filter == filterOffScreen
		if got := strings.Contains(frame, "Seen in a pane?"); got != off {
			t.Errorf("filter %s shows the text: %v", p.(*Page).filter, got)
		}
		p.Do(page.Command{Name: "filter"}, s)
	}
	p.Do(page.Show{Record: s.questions[1]}, s)
	if got := p.Facts(s).Focused.ID; got != "qst-0a1b2c3d" {
		t.Errorf("a link to the text focused %q", got)
	}
}

func TestSubmitKeepsPositionWhenAnsweredQuestionLeavesSheet(t *testing.T) {
	s := data{}
	for i := range 30 {
		s.questions = append(s.questions, domain.Record{Kind: "decision", ID: fmt.Sprintf("q-%02d", i), Props: map[string]any{
			"groupId": "A", "status": "open", "title": "Choose", "choices": []any{"Red", "Blue"},
		}})
	}
	p := Spec().New()
	room := page.Settle{W: 100, H: 24}
	p.Do(room, s)
	p.Do(page.Select{Index: 15}, s)
	command(p, s, "choose", 1)
	if got := answers(command(p, s, "submit", 0)); !slices.Equal(got, []string{"q-15=Red"}) {
		t.Fatalf("submitted %v, want q-15", got)
	}
	before := p.Facts(s).Cursor
	s.questions[15] = domain.Record{Kind: "decision", ID: "q-15", Props: map[string]any{"groupId": "A", "status": "answered", "choices": []any{"Red", "Blue"}, "answer": "Red"}}
	p.Do(page.Finished{Action: answerAction}, s)
	p.Do(room, s)
	got := p.Facts(s)
	if before.ViewTop == 0 || got.Cursor.ViewTop != before.ViewTop || got.Cursor.At != 15 || got.Focused.ID != "q-16" {
		t.Fatalf("before %+v, after %+v on %s, want q-16 at 15 with same viewport", before, got.Cursor, got.Focused.ID)
	}
}

func TestQuestionsExposesGuardsAndScrollCommands(t *testing.T) {
	p, s, _ := tallSheet()
	f := p.Facts(s)
	if f.Guards["focus"] != "question" || f.Guards["choice1"] != "true" || f.Guards["cardDown"] != "true" {
		t.Fatalf("question guards = %v, want focus=question choice1=true cardDown=true", f.Guards)
	}
	p.Do(page.Command{Name: "next_choice"}, s)
	if f := p.Facts(s); f.Guards["drafted"] != "true" {
		t.Fatalf("after next_choice guards = %v, want drafted=true", f.Guards)
	}
	// Counted scroll_down moves by cards instead of scrolling inside the card.
	p.Do(page.Command{Name: "scroll_down", N: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "a2" {
		t.Fatalf("counted scroll_down landed on %q, want a2", got)
	}
}

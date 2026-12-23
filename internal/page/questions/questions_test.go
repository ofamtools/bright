package questions

import (
	"errors"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

type data struct {
	page.Snapshot // the methods that this page does not use
	questions     []domain.Record
	search        string
}

func (d data) Records(string) iter.Seq[domain.Record] { return slices.Values(d.questions) }
func (d data) Style(string) (string, string)          { return "?", "amber" }
func (d data) Starred(rec domain.Record) bool         { return rec.BoolProp("starred") }
func (d data) Now() time.Time                         { return time.Time{} }
func (d data) TaskTitle(id string) string             { return id }
func (d data) PaneTitle(id string) string             { return id }
func (d data) Search() string                         { return d.search }
func (d data) Flag(_ string, fallback bool) bool      { return fallback }

// twoGroups has group A with a choice question and a free one, and group B with one.
func twoGroups() data {
	q := func(id, group string, order int, choices ...any) domain.Record {
		props := map[string]any{"title": "Question " + id, "status": "open", "groupId": group, "groupTitle": "Group " + group, "groupOrder": order}
		if len(choices) > 0 {
			props["choices"] = choices
		}
		return domain.Record{Kind: "question", ID: id, Props: props}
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

func TestDrawChangesNothing(t *testing.T) {
	s := twoGroups()
	s.questions[1].Props["details"] = strings.Repeat("Long context that wraps. ", 60)
	p := Spec().New()
	p.Do(page.Select{Index: 2}, s)
	frame := func(w, h int) string {
		screen := render.NewScreen(w, h)
		p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
		var b strings.Builder
		for y := range h {
			for x := range w {
				b.WriteRune(max(' ', screen.CellAt(x, y).Rune))
			}
		}
		return b.String()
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

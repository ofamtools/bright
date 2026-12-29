package form

import (
	"strings"
	"testing"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func profileAsk(harness string, start int) Ask {
	return Ask{
		Record: domain.Record{Kind: "profile", ID: "p", Props: map[string]any{"harness": harness}}, StartIdx: start,
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "Mine"},
			{Name: "effort", Label: "Effort", Type: domain.PropString, Value: "high", FieldVisibility: []map[string]any{{"harness": map[string]any{"not": "shell"}}}},
			{Name: "harness", Label: "Harness", Type: domain.PropString, Value: harness},
		},
	}
}

func TestAFieldIsShownOnlyWhileItsRulesFit(t *testing.T) {
	for _, layout := range layouts {
		s := flagSnap{layout: layout}
		p, _ := openForm(profileAsk("claude", 0))
		if got, _ := screenText60(p, s, 24); !strings.Contains(got, "Effort") || strings.Contains(got, "contextual") {
			t.Errorf("%s: with a fitting value all is as ever:\n%s", layout, got)
		}
		p.Do(SetField(2, "shell"), s)
		got, _ := screenText60(p, s, 24)
		if strings.Contains(got, "Effort") || !strings.Contains(got, "1 contextual hidden · alt+a all") {
			t.Errorf("%s: effort does not fit a shell:\n%s", layout, got)
		}
		p.Do(page.Command{Name: "next"}, s)
		if f := p.Facts(s); p.FieldIndex() != 2 || f.Cursor.At != 1 || f.Cursor.Size != 2 {
			t.Errorf("%s: tab went to field %d, cursor %+v", layout, p.FieldIndex(), f.Cursor)
		}
		p.Do(page.Click{Kind: "all_fields"}, s)
		if got, _ := screenTextAt(p, s, 80, 24); !strings.Contains(got, "Effort (contextual)") {
			t.Errorf("%s: all fields are not back:\n%s", layout, got)
		}
		got, _ = screenText60(p, s, 24)
		if at := columnOf(got, "high"); !strings.Contains(got, "Effort (context") || at < 0 || at != columnOf(got, "Mine") {
			t.Errorf("%s: the mark moves the value in a narrow form:\n%s", layout, got)
		}
	}
}

// columnOf is the cell where a text begins in its row, or -1.
func columnOf(screen, text string) int {
	for row := range strings.SplitSeq(screen, "\n") {
		if before, _, ok := strings.Cut(row, text); ok {
			return utf8.RuneCountInString(before)
		}
	}
	return -1
}

func TestContextualFieldsOffAndAskedFor(t *testing.T) {
	off := flagSnap{flags: map[string]bool{ContextualSetting: false}}
	p, _ := openForm(profileAsk("shell", 0))
	if got, _ := screenText60(p, off, 24); !strings.Contains(got, "Effort") || strings.Contains(got, "contextual") {
		t.Errorf("with the setting off every field is shown:\n%s", got)
	}
	p, _ = openForm(profileAsk("shell", 1))
	if got, _ := screenText60(p, flagSnap{}, 24); p.FieldIndex() != 1 || !strings.Contains(got, "Effort (contextual)") {
		t.Errorf("the field that was asked for is not in sight:\n%s", got)
	}
}

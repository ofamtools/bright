package input

import (
	"reflect"
	"strings"
	"testing"

	"bright/internal/page"
)

// open returns the dialog and a function that presses its keys. Runes without a key are typed.
func open(ask Prompt) (*Page, func(mode string, names ...string) []page.Effect) {
	spec := Spec(ask)
	p := spec.New().(*Page)
	return p, func(mode string, names ...string) (out []page.Effect) {
		for _, name := range names {
			for _, k := range spec.Keys {
				if k.Name == name && k.Mode == mode && k.When != "pasting" {
					out = append(out, p.Do(k.Intent, nil)...)
				}
			}
		}
		return out
	}
}

func TestSubmitAndCancelGiveTheText(t *testing.T) {
	p, press := open(Prompt{Title: "Ask", Text: "one"})
	p.Do(page.Edit{Op: "newline"}, nil)
	p.Do(page.Type{Rune: 'x'}, nil)
	want := []page.Effect{page.Close{}, page.Result{Value: Submitted{"one\nx"}}}
	if got := press("insert", "enter"); !reflect.DeepEqual(got, want) {
		t.Errorf("enter gave %v", got)
	}
	if got := press("insert", "esc"); got != nil || p.Facts(nil).Editing {
		t.Errorf("the first esc should only leave insert mode, got %v", got)
	}
	want[1] = page.Result{Value: Cancelled{"one\nx"}}
	if got := press("normal", "esc"); !reflect.DeepEqual(got, want) {
		t.Errorf("the second esc gave %v", got)
	}
}

func TestVimMotionsMoveTheCaret(t *testing.T) {
	p, press := open(Prompt{Text: "one two"})
	press("insert", "esc")
	p.Do(page.Caret{Key: "0", Count: 1}, nil)
	press("normal", "w", "x", "i")
	p.Do(page.Type{Rune: 'T'}, nil)
	if f := p.Facts(nil); p.text.String() != "one Two" || !f.Editing || f.Caret != 5 {
		t.Errorf("text %q, facts %+v", p.text.String(), f)
	}
}

func TestLongContextScrolls(t *testing.T) {
	p, press := open(Prompt{Title: "Ask", Body: strings.Repeat("line\n", 40)})
	press("insert", "esc")
	p.Do(page.Settle{W: 40, H: 12}, nil)
	size := p.Facts(nil).Cursor.Size
	p.Do(page.Select{Index: size - 1}, nil)
	p.Do(page.Settle{W: 40, H: 12}, nil)
	if at := p.Facts(nil).Cursor.At; at <= 0 || at >= size-1 {
		t.Errorf("the last page of %d lines starts at %d", size, at)
	}
}

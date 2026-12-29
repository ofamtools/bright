package refpill

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"

	"github.com/mattn/go-runewidth"
)

type finder map[string]Target

func (f finder) FindRef(_, id string) (Target, bool) {
	target, ok := f[id]
	return target, ok
}

var lane = domain.Ref{Kind: "lane", ID: "lane-1234abcd"}

func testSet() Set {
	return For(finder{lane.ID: {Ref: lane, Label: "◆ Fix the `login` page"}})
}

func rowText(scr *render.Screen, y, w int) string {
	var out strings.Builder
	for x := range w {
		if r := scr.CellAt(x, y).Rune; r != 0 {
			out.WriteRune(r)
		}
	}
	return strings.TrimRight(out.String(), " ")
}

func TestOnlyReferencesToARecordBecomePills(t *testing.T) {
	set := testSet()
	for _, text := range []string{"no reference", "see pane-99999999", "`lane-1234abcd`", "(/ref:lane-1234abcd)"} {
		if got := set.Show(text); got != text {
			t.Errorf("Show(%q) = %q", text, got)
		}
	}
	if got := (Set{}).Show(lane.ID); got != lane.ID {
		t.Errorf("the zero Set changed the text to %q", got)
	}
	shown := set.Show("see /ref:lane-1234abcd, ok")
	if !Has(shown) || runewidth.StringWidth(shown) != runewidth.StringWidth("see ◆ Fix the login page, ok") {
		t.Errorf("the marks take room: %q", shown)
	}
}

func TestAPillOverTwoLinesIsAPillOnBoth(t *testing.T) {
	set := testSet()
	lines, _, _ := render.WrapCells(set.Show("a lane-1234abcd b"), 0, 12)
	lines = Carry(lines)
	scr := render.NewScreen(20, len(lines))
	var got []string
	for y, line := range lines {
		set.Draw(scr, 0, y, 12, line, Look{Scope: "page"}, render.Palette{})
		got = append(got, rowText(scr, y, 20))
	}
	if text := strings.Join(strings.Fields(strings.Join(got, " ")), " "); text != "a ◆ Fix the login page b" {
		t.Fatalf("drawn %q", got)
	}
	for y := range 2 {
		hit := slices.ContainsFunc(scr.HitsAt(3, y), func(z render.HitZone) bool { return z.Kind == HitKind && z.ID == lane.String() })
		if !hit {
			t.Errorf("no pill to click on line %d of %q", y, got)
		}
	}
}

func TestALongLineIsCut(t *testing.T) {
	set, scr := testSet(), render.NewScreen(20, 1)
	set.Draw(scr, 0, 0, 10, set.Show("a lane-1234abcd b"), Look{Cut: true}, render.Palette{})
	if got := rowText(scr, 0, 20); got != "a ◆ Fix t…" {
		t.Errorf("drawn %q", got)
	}
}

package renderer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"bright/internal/tui/presenter"
	"bright/internal/tui/value"
	"bright/internal/tui/views"
)

type numbers int

func (n numbers) Len() int                               { return int(n) }
func (n numbers) Ref(i int) value.Ref                    { return value.Ref{Kind: "x", ID: fmt.Sprint(i)} }
func (n numbers) Parent(int) (int, bool)                 { return 0, false }
func (n numbers) Value(i int, _ string) value.FieldValue { return value.TextOf(fmt.Sprint("row ", i)) }
func (n numbers) Item(i int) presenter.ItemPresenter {
	return presenter.NewItem(value.Record{Ref: n.Ref(i), Fields: []value.Field{{Name: "title", Value: n.Value(i, "")}}}, value.NounDef{}, nil, nil)
}

func list(n int) presenter.CollectionPresenter {
	return presenter.NewList(value.Loaded[presenter.Dataset]{Value: numbers(n), State: value.Ready}, value.RegionState{}, presenter.Shape{})
}

var theme = value.Theme{ID: "test", Tokens: []value.Token{
	{Name: "text", Color: "#EEEEEE"}, {Name: "bg", Color: "#000000"}, {Name: "dim", Color: "#999999"}, {Name: "focus", Color: "#FF0099"}, {Name: "surface", Color: "#222222"},
}}

// draw compiles, binds and lays out the parts of a view.
func draw(t *testing.T, root string, in views.BindInput, size value.Size) LayoutTree {
	t.Helper()
	v := views.New()
	var part views.ViewPart
	if err := json.Unmarshal([]byte(root), &part); err != nil {
		t.Fatal(err)
	}
	view, wrong := v.Compile(views.ViewRecord{ID: "test", Root: part})
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	in.State.Viewport = size
	return New().Layout(v.Bind(view, in), value.Rect{W: size.W, H: size.H}, theme, "")
}

func plain(t *testing.T, tree LayoutTree) string {
	t.Helper()
	out, err := New().Export(tree, theme, Plain)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestASplitShowsBothSides(t *testing.T) {
	side := func(id string) string {
		return fmt.Sprintf(`{"use": "list", "id": %q, "args": {"of": %q}, "children": [{"use": "text", "each": %q, "args": {"prop": "title"}}]}`, id, id, id)
	}
	in := views.BindInput{
		Collections: map[string]presenter.CollectionPresenter{"left": list(3), "right": list(9)}, Heights: map[string]int{"left": 3, "right": 3},
	}
	got := plain(t, draw(t, `{"use": "split", "args": {"left": 6}, "children": [`+side("left")+`,`+side("right")+`]}`, in, value.Size{W: 13, H: 3}))
	if want := "row 0 │row 0 \nrow 1 │row 1 \nrow 2 │row 2 \n"; got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestAModalLiesOverThePageAndKeepsItsOwnLayer(t *testing.T) {
	tree := draw(t, `{"use": "box", "children": [{"use": "text", "args": {"text": "x", "repeat": true, "wrap": true}},
		{"use": "modal", "args": {"title": "Sure?", "minW": 9}, "children": [{"use": "text", "args": {"text": "yes"}}]}]}`, views.BindInput{}, value.Size{W: 13, H: 6})
	if want := "xxxxxxxxxxxxx\nxx╭───────╮xx\nxx│ Sure? │xx\nxx│ yes   │xx\nxx╰───────╯xx\nxxxxxxxxxxxxx\n"; plain(t, tree) != want || tree.Layers() != 2 {
		t.Errorf("%d layers:\n%s", tree.Layers(), plain(t, tree))
	}
}

func TestTabsAndFormsAreData(t *testing.T) {
	tabs := presenter.NewTabs(value.RegionState{Tab: "b"}, presenter.Named{Name: "a", Title: "Alpha", Of: list(1)}, presenter.Named{Name: "b", Title: "Beta", Of: list(4)})
	form := presenter.NewForm(value.Ref{ID: "1"}, []value.Property{{Name: "name", Title: "Name", Required: true}, {Name: "on"}},
		[]value.Field{{Name: "on", Value: value.BoolOf(true)}}, nil, value.RegionState{Cursor: "name"})
	in := views.BindInput{Collections: map[string]presenter.CollectionPresenter{"all": tabs}, Forms: map[string]presenter.FormPresenter{"edit": form}}
	tree := draw(t, `{"use": "tabs", "args": {"of": "all.parts"}, "children": [{"use": "form", "args": {"of": "edit.fields"}}]}`, in, value.Size{W: 40, H: 4})
	got := plain(t, tree)
	for i, want := range []string{"Alpha 1  Beta 4", "Name", "on                 true"} {
		if line := strings.Split(got, "\n")[i]; !strings.HasPrefix(line, want) {
			t.Errorf("line %d is %q, want %q", i, line, want)
		}
	}
	if !strings.Contains(got, "needs a value") {
		t.Errorf("the form does not say what is missing:\n%s", got)
	}
	if hit, ok := New().HitTest(tree, 10, 0); !ok || hit.Scope.Trait != "tab" || hit.Scope.Ref.ID != "b" {
		t.Errorf("under the second tab is %+v", hit)
	}
}

func TestTracksShareWhatIsLeftAndHideWhatHasNoRoom(t *testing.T) {
	const grid = `{"use": "grid", "args": {"gap": 1, "tracks": [2, "*", "0/3@12", "25%"]}, "children": [
		{"use": "text", "args": {"text": "ab"}}, {"use": "text", "args": {"text": "a long text"}}, {"use": "text", "args": {"text": "ccc"}}, {"use": "text", "args": {"text": "ddd"}}]}`
	for w, want := range map[int]string{8: "ab a… d…\n", 16: "ab a l… ccc ddd \n"} {
		if got := plain(t, draw(t, grid, views.BindInput{}, value.Size{W: w, H: 1})); got != want {
			t.Errorf("%d cells: %q, want %q", w, got, want)
		}
	}
}

func TestAnInputHasACursorAndHidesASecret(t *testing.T) {
	node := views.ViewNode{ID: "in", Kind: views.Input, Content: views.InputModel{Text: "abcdefgh", Cursor: 8, Secret: true}}
	r := New()
	tree := r.Layout(node, value.Rect{X: 2, W: 5, H: 1}, theme, "in")
	at, ok := r.Cursor(tree, "in")
	if got := plain(t, tree); !ok || at.X != 6 || got != "•••• \n" {
		t.Errorf("the cursor is at %d in %q", at.X, got)
	}
}

func TestWideLettersTakeTwoCells(t *testing.T) {
	r := New()
	node := views.ViewNode{Kind: views.Runs, Content: views.TextRuns{Runs: []views.TextRun{{Text: "漢字漢"}}}}
	grid := r.Paint(r.Layout(node, value.Rect{W: 4, H: 1}, theme, ""), value.Rect{W: 4, H: 1}, theme, "")
	var got []rune
	for x := range 4 {
		got = append(got, grid.At(x, 0).Rune)
	}
	if !slices.Equal(got, []rune{'漢', 0, '…', ' '}) {
		t.Errorf("got %q", got)
	}
	if size := r.Measure(node, value.Size{W: 20, H: 1}, theme); size.W != 6 {
		t.Errorf("it wants %d cells", size.W)
	}
}

func TestAMistakeInAViewIsSaidAndLeavesTheRest(t *testing.T) {
	v := views.New()
	part := views.ViewPart{Use: "stack", Children: []views.ViewPart{{Use: "nonsense"}, {Use: "text"}}}
	view, wrong := v.Compile(views.ViewRecord{ID: "test", Root: part})
	if len(wrong) != 1 || !strings.Contains(wrong[0].String(), "nonsense") {
		t.Errorf("it says %v", wrong)
	}
	if node := v.Bind(view, views.BindInput{}); len(node.Children) != 1 {
		t.Errorf("%d parts are left", len(node.Children))
	}
	for _, info := range v.Templates() {
		if _, wrong := v.Compile(views.ViewRecord{ID: info.ID, Root: views.ViewPart{Use: info.ID}}); len(wrong) > 0 {
			t.Errorf("the template %s: %v", info.ID, wrong)
		}
	}
	if n := reflect.TypeFor[Renderer]().NumMethod(); n != 7 {
		t.Errorf("Renderer has %d methods, want 7", n)
	}
}

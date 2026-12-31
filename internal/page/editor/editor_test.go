package editor

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	oeditor "ofam.dev/o-tui/editor"
)

// desk is the editor with a file, and with what the shell does for it.
type desk struct {
	t    *testing.T
	p    *Page
	last []page.Effect
	copy string
}

func open(t *testing.T, name, text string) *desk {
	t.Helper()
	d := &desk{t: t, p: Spec().New().(*Page)}
	d.do(page.FileRead{Path: "/work/" + name, Text: text, Stamp: "one"})
	d.do(page.Settle{W: 100, H: 24})
	return d
}

func (d *desk) do(in page.Intent) *desk {
	d.last = d.p.Do(in, nil)
	for _, e := range d.last {
		if c, ok := e.(page.Copy); ok {
			d.copy = c.Text
		}
	}
	return d
}

func (d *desk) cmd(name string) *desk { return d.do(page.Command{Name: name}) }

// answer types into the dialog that the last command opened.
func (d *desk) answer(text string) *desk {
	d.t.Helper()
	for _, e := range d.last {
		if q, ok := e.(page.Prompt); ok {
			return d.do(page.Command{Name: q.Arg, Arg: text})
		}
	}
	d.t.Fatalf("no question is open: %#v", d.last)
	return d
}

func (d *desk) keys(text string) *desk {
	for _, r := range text {
		d.do(page.Press{Name: string(r), Rune: r})
	}
	return d
}

func (d *desk) at(path string) *desk {
	return d.do(page.Command{Name: "go_path", Arg: path})
}

func (d *desk) want(text string) *desk {
	d.t.Helper()
	if got := d.p.core.Text(); got != text {
		d.t.Fatalf("the text is\n%s\nand not\n%s", got, text)
	}
	return d
}

func (d *desk) view(want oeditor.View) *desk {
	d.t.Helper()
	if got := d.p.core.View(); got != want {
		d.t.Fatalf("the view is %s, not %s", got, want)
	}
	return d
}

func (d *desk) dirty() bool {
	return d.p.Facts(nil).Extra["changed"] == "true"
}

func (d *desk) screen() string {
	d.do(page.Settle{W: 100, H: 24}) // as the shell does before each picture
	s := render.NewScreen(100, 24)
	d.p.Draw(page.Canvas{Screen: s, Area: render.Rect{W: 100, H: 24}, Palette: render.DefaultPalette(), Live: true}, nil)
	var out strings.Builder
	for y := range 24 {
		for x := range 100 {
			c := s.CellAt(x, y)
			if c.Rune == 0 {
				c = vt.Cell{Rune: ' '}
			}
			out.WriteRune(c.Rune)
		}
		out.WriteByte('\n')
	}
	return out.String()
}

func (d *desk) shows(texts ...string) *desk {
	d.t.Helper()
	got := d.screen()
	for _, text := range texts {
		if !strings.Contains(got, text) {
			d.t.Fatalf("%q is not on the screen:\n%s", text, got)
		}
	}
	return d
}

const orders = `{
  "shop": "north",
  "orders": [
    {"id": 7, "state": "open"},
    {"id": 8, "state": "done"}
  ]
}
`

func TestTreeChangesValuesAndKeepsTheRest(t *testing.T) {
	d := open(t, "orders.json", orders).view(oeditor.ViewTree).shows("shop", "north", "orders", "$ · object")
	d.at("orders[1].state").cmd("edit").answer("open").want(strings.Replace(orders, "done", "open", 1))
	d.cmd("undo").want(orders)
	d.at("shop").cmd("rename").answer("store").want(strings.Replace(orders, "shop", "store", 1)).cmd("undo")
	d.at("orders[0]").cmd("remove").want("{\n  \"shop\": \"north\",\n  \"orders\": [\n    {\"id\": 8, \"state\": \"done\"}\n  ]\n}\n")
	d.at("orders[0]").cmd("put")
	if !d.dirty() {
		t.Fatal("a changed file has to say so")
	}
	d.at("orders[1].id").cmd("copy_path")
	if d.copy != "orders[1].id" {
		t.Fatalf("copied the path %q", d.copy)
	}
	d.cmd("copy")
	if d.copy != "7" {
		t.Fatalf("copied the value %q", d.copy)
	}
}

func TestTreeAddsAKeyAndAValue(t *testing.T) {
	d := open(t, "a.json", `{"a": 1}`)
	d.at("a").cmd("add").answer("b").answer("[1, 2]").want(`{"a": 1, "b": [1, 2]}`)
	d.at("b").cmd("add_inside").answer("three").want(`{"a": 1, "b": [1, 2, "three"]}`)
	d.at("a").cmd("add").answer("b")
	if len(d.last) != 1 || !d.last[0].(page.Status).IsErr {
		t.Fatalf("a key that is there already has to be refused: %#v", d.last)
	}
	d.at("a").cmd("edit").answer(`"no`)
	if !strings.HasPrefix(d.p.core.Text(), `{"a": "\"no"`) {
		t.Fatalf("a text that is no JSON is a string: %s", d.p.core.Text())
	}
}

func TestTreeFoldsAndSearches(t *testing.T) {
	d := open(t, "orders.json", orders).at("orders").cmd("fold")
	if n := d.p.Facts(nil).Cursor.Size; n != 3 {
		t.Fatalf("%d rows with the orders closed, want 3", n)
	}
	d.do(page.Search{Paste: "done"})
	if s := d.screen(); !strings.Contains(s, "done") || strings.Contains(s, "north") {
		t.Fatalf("the search shows what matches, also in what is closed:\n%s", s)
	}
}

type filterModeSnap struct {
	page.Snapshot
	mode   domain.FilterModeSpec
	stored map[domain.Ref]domain.Record
}

func (f filterModeSnap) Flag(_ string, fallback bool) bool       { return fallback }
func (f filterModeSnap) FilterMode(string) domain.FilterModeSpec { return f.mode }
func (f filterModeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	if f.stored == nil {
		return domain.Record{}, false
	}
	rec, ok := f.stored[ref]
	return rec, ok
}

// alt+/ changes between hiding rows and only marking them, with the same text typed.
func TestTheRowsFollowTheSearchStyle(t *testing.T) {
	mode := domain.ResolveFilterMode(nil, "substring")
	filterSnap, searchSnap := filterModeSnap{mode: mode}, filterModeSnap{mode: mode.KeepingRows()}

	treeDesk := open(t, "orders.json", orders)
	allTree := treeDesk.p.Facts(nil).Cursor.Size
	treeDesk.p.Do(page.Search{Paste: "done"}, filterSnap)

	tableDesk := open(t, "orders.json", orders).at("orders[1].state").cmd("next_view").view(oeditor.ViewTable)
	tableDesk.p.Do(page.Search{Paste: "done"}, filterSnap)

	for _, step := range []struct {
		snap       filterModeSnap
		tree, rows int
	}{{filterSnap, 4, 1}, {searchSnap, allTree, 2}, {filterSnap, 4, 1}} {
		treeDesk.p.Do(page.Search{Op: searchbox.OpModeChanged}, step.snap)
		tableDesk.p.Do(page.Search{Op: searchbox.OpModeChanged}, step.snap)
		gotTree := treeDesk.p.Facts(step.snap).Cursor.Size
		gotTable := tableDesk.p.Facts(step.snap).Cursor.Size
		if gotTree != step.tree || gotTable != step.rows {
			t.Fatalf("%s: %d rows in the tree and %d in the table, want %d and %d",
				step.snap.mode.ID, gotTree, gotTable, step.tree, step.rows)
		}
	}
}

func TestTheSameJSONIsATableAndText(t *testing.T) {
	d := open(t, "orders.json", orders).at("orders[1].state")
	d.cmd("next_view").view(oeditor.ViewTable).shows("id", "state", "done", "row 2 of 2")
	d.cmd("edit").answer("sent").want(strings.Replace(orders, "done", "sent", 1)).cmd("undo")
	d.cmd("next_view").view(oeditor.ViewText)
	if at := d.p.core.CursorPos(); at.Line != 4 {
		t.Fatalf("the text is at line %d and not at the cell", at.Line+1)
	}
	d.cmd("next_view").view(oeditor.ViewTree).shows("orders[1]")
}

const people = "name,city\nAda,\"London, UK\"\nBob,Oslo\n"

func TestTableEditsCSV(t *testing.T) {
	d := open(t, "people.csv", people).view(oeditor.ViewTable).shows("name", "city", "London, UK", "Oslo")
	d.do(page.Column{Step: 1})
	if at := d.p.Facts(nil).Extra["across"]; at != "1" {
		t.Fatalf("the shell must see the step to column 1, got across=%q", at)
	}
	d.do(page.Column{Step: -1})
	d.do(page.Column{Step: 1}).cmd("edit").answer(`a "b"`).want("name,city\nAda,\"a \"\"b\"\"\"\nBob,Oslo\n").cmd("undo")
	d.cmd("add").want("name,city\nAda,\"London, UK\"\n,\nBob,Oslo\n").cmd("undo")
	d.do(page.Select{}).cmd("down").want("name,city\nBob,Oslo\nAda,\"London, UK\"\n").cmd("undo")
	d.cmd("add_column").answer("age").want("name,city,age\nAda,\"London, UK\",\nBob,Oslo,\n").cmd("undo")
	d.cmd("left").want("city,name\n\"London, UK\",Ada\nOslo,Bob\n").cmd("undo")
	d.do(page.Select{}).cmd("scope").cmd("remove").want("name,city\nBob,Oslo\n").cmd("put").want("name,city\nBob,Oslo\nAda,\"London, UK\"\n")
}

func TestTheOutlineMovesSections(t *testing.T) {
	d := open(t, "notes.md", "# A\n\none\n\n# B\n\ntwo\n").view(oeditor.ViewText)
	d.cmd("next_view").view(oeditor.ViewOutline).cmd("down").want("# B\n\ntwo\n\n# A\n\none\n").cmd("undo")
	d.cmd("deeper").want("## A\n\none\n\n# B\n\ntwo\n").cmd("undo")
	d.do(page.Select{Index: 1}).cmd("open").view(oeditor.ViewText)
	if at := d.p.core.CursorPos(); at.Line != 4 {
		t.Fatalf("enter goes to line %d", at.Line+1)
	}
	d.cmd("prev_view").view(oeditor.ViewPreview).shows("two")
}

func TestTextHasVimKeysAndGivesTheOthersBack(t *testing.T) {
	d := open(t, "a.txt", "one two\n").view(oeditor.ViewText)
	d.keys("dw").want("two\n").keys("ihello ")
	if !d.p.Facts(nil).Editing {
		t.Fatal("i starts to type")
	}
	d.do(page.Type{Rune: '!'}).cmd("normal").want("hello !two\n")
	d.keys(";")
	if len(d.last) == 0 || d.last[len(d.last)-1].(page.Pass).Keys[0].Name != ";" {
		t.Fatalf("; belongs to Mabuchii: %#v", d.last)
	}
}

func TestBrokenJSONOpensWhereItIsWrong(t *testing.T) {
	d := open(t, "a.json", "{\n  \"a\": 1,\n  oops\n}\n").view(oeditor.ViewText).shows("line 3", "oops")
	d.keys("kA").do(page.Edit{Op: "backspace"}).cmd("normal").keys("jdd").cmd("next_view").view(oeditor.ViewTree)
}

func TestSavingAsksWhenTheFileHasChanged(t *testing.T) {
	d := open(t, "a.txt", "one\n").keys("x").cmd("save")
	w, ok := d.last[0].(page.WriteFile)
	if !ok || w.Of != "one" || w.Text != "ne\n" || w.Force {
		t.Fatalf("saving asked for %#v", d.last)
	}
	d.do(page.FileWritten{Path: "/work/a.txt", Changed: true})
	pick, ok := d.last[0].(page.Pick)
	if !ok || !d.dirty() {
		t.Fatalf("a changed file has to ask: %#v", d.last)
	}
	d.do(page.Command{Name: pick.Arg, Arg: "mine"})
	if w := d.last[0].(page.WriteFile); !w.Force {
		t.Fatal("the answer saves over it")
	}
	d.do(page.FileWritten{Path: "/work/a.txt", Stamp: "two"})
	if d.dirty() || len(d.p.Dirty()) != 0 {
		t.Fatal("a saved file has no changes")
	}
	if k, ok := d.last[len(d.last)-1].(page.KeepDraft); !ok || !k.Forget {
		t.Fatalf("the draft goes once it is saved: %#v", d.last)
	}
}

func TestADraftComesBackAndUndoTakesItAway(t *testing.T) {
	d := open(t, "a.txt", "one\n").keys("x")
	draft, ok := d.last[len(d.last)-1].(page.KeepDraft)
	if !ok || draft.Text != "ne\n" || draft.Of != "one" {
		t.Fatalf("no draft was kept: %#v", d.last)
	}
	d.keys("iab").do(page.Leave{})
	if last, ok := d.last[len(d.last)-1].(page.KeepDraft); !ok || last.Text != "abne\n" {
		t.Fatalf("closing the window keeps what is being typed: %#v", d.last)
	}
	again := &desk{t: t, p: Spec().New().(*Page)}
	again.do(page.FileRead{Path: draft.Path, Text: "one\n", Stamp: "one", HasDraft: true, Draft: draft.Text, DraftOf: draft.Of}).want("ne\n")
	again.keys("u").want("one\n")
}

func TestLeavingAFileKeepsItsChanges(t *testing.T) {
	d := open(t, "a.txt", "one\n").keys("x")
	d.do(page.FileRead{Path: "/work/b.txt", Text: "two\n", Stamp: "b"}).want("two\n").shows("1 other file not saved")
	d.do(page.FileRead{Path: "/work/a.txt", Text: "one\n", Stamp: "one"}).want("ne\n")
}

func TestSavingBrokenJSONStillAsksAboutTheDisk(t *testing.T) {
	d := open(t, "a.json", "{}\n").keys("x").cmd("save")
	pick, ok := d.last[0].(page.Pick)
	if !ok {
		t.Fatalf("a text that is not right has to ask: %#v", d.last)
	}
	d.do(page.Command{Name: pick.Arg, Arg: pick.Choices[1].ID})
	if w, ok := d.last[0].(page.WriteFile); !ok || w.Force || w.Of != "one" {
		t.Fatalf("only the syntax was agreed to: %#v", d.last)
	}
}

func TestSaveAndQuitLeavesOnlyOnceSaved(t *testing.T) {
	left := func(d *desk) bool {
		return slices.ContainsFunc(d.last, func(e page.Effect) bool { _, back := e.(page.Back); return back })
	}
	run := func(d *desk, line string) *desk { return d.do(page.Command{Name: "command_line", Arg: line}) }
	saved, failed := page.FileWritten{Path: "/work/a.json", Stamp: "two"}, page.FileWritten{Path: "/work/a.json", Err: errors.New("disk full")}
	for _, line := range []string{"wq", "x"} {
		if !left(run(open(t, "a.json", "{}\n"), line)) {
			t.Fatalf("%s without changes leaves", line)
		}
		d := open(t, "a.json", "{}\n").keys("x")
		if run(d, line); left(d) {
			t.Fatalf("%s left with a question open", line)
		}
		if d.do(page.Command{Name: "which_one", Arg: "broken"}); left(d) {
			t.Fatalf("%s left before the file was saved", line)
		}
		if d.do(failed); left(d) || !d.dirty() {
			t.Fatalf("%s left although saving failed", line)
		}
		if d.do(saved); left(d) {
			t.Fatal("a later save does not leave")
		}
		d.keys("x")
		run(d, line+"!")
		if d.do(saved); !left(d) {
			t.Fatalf("%s leaves once it is saved: %#v", line, d.last)
		}
	}
}

func TestFactsExposeFocusedFileAcrossLenses(t *testing.T) {
	// Closed editor has no focused file.
	empty := Spec().New().(*Page)
	if f := empty.Facts(nil); f.HasFocused || f.Extra["open"] != "false" {
		t.Fatalf("empty editor facts = hasFocused:%v extra:%+v", f.HasFocused, f.Extra)
	}

	assertFile := func(t *testing.T, f page.Facts, wantPath, wantDir, wantTitle, wantView, wantLang string, wantChanged bool) {
		t.Helper()
		if !f.HasFocused || f.Focused.Kind != "file" || f.Focused.ID != domain.FileRecordID(wantPath) {
			t.Fatalf("focused = (%v, %s), want file:%s", f.HasFocused, f.Focused.Ref(), domain.FileRecordID(wantPath))
		}
		if f.Focused.StringProp("path") != wantPath || f.Focused.StringProp("dirname") != wantDir ||
			f.Focused.Title() != wantTitle || f.Focused.StringProp("view") != wantView ||
			f.Focused.StringProp("language") != wantLang || f.Focused.BoolProp("changed") != wantChanged {
			t.Fatalf("file props = %+v (want path=%q dir=%q title=%q view=%q lang=%q changed=%v)",
				f.Focused.Props, wantPath, wantDir, wantTitle, wantView, wantLang, wantChanged)
		}
	}

	// JSON lenses: tree -> table -> text, including dirty state after edit.
	j := open(t, "orders.json", orders).at("orders[1].state")
	assertFile(t, j.p.Facts(nil), "/work/orders.json", "/work", "orders.json", string(oeditor.ViewTree), "json", false)
	j.cmd("next_view").view(oeditor.ViewTable)
	assertFile(t, j.p.Facts(nil), "/work/orders.json", "/work", "orders.json", string(oeditor.ViewTable), "json", false)
	j.cmd("edit").answer("sent")
	assertFile(t, j.p.Facts(nil), "/work/orders.json", "/work", "orders.json", string(oeditor.ViewTable), "json", true)
	j.cmd("next_view").view(oeditor.ViewText)
	assertFile(t, j.p.Facts(nil), "/work/orders.json", "/work", "orders.json", string(oeditor.ViewText), "json", true)

	// Markdown lenses: text -> outline -> preview.
	m := open(t, "notes.md", "# A\n\none\n\n# B\n\ntwo\n").view(oeditor.ViewText)
	assertFile(t, m.p.Facts(nil), "/work/notes.md", "/work", "notes.md", string(oeditor.ViewText), "markdown", false)
	m.cmd("next_view").view(oeditor.ViewOutline)
	assertFile(t, m.p.Facts(nil), "/work/notes.md", "/work", "notes.md", string(oeditor.ViewOutline), "markdown", false)
	m.cmd("next_view").view(oeditor.ViewPreview)
	assertFile(t, m.p.Facts(nil), "/work/notes.md", "/work", "notes.md", string(oeditor.ViewPreview), "markdown", false)

	// CSV lenses: table -> text.
	c := open(t, "people.csv", people).view(oeditor.ViewTable)
	assertFile(t, c.p.Facts(nil), "/work/people.csv", "/work", "people.csv", string(oeditor.ViewTable), "table", false)
	c.cmd("next_view").view(oeditor.ViewText)
	assertFile(t, c.p.Facts(nil), "/work/people.csv", "/work", "people.csv", string(oeditor.ViewText), "table", false)

	// Source code file infers language from extension.
	g := open(t, "main.go", "package main\n").view(oeditor.ViewText)
	assertFile(t, g.p.Facts(nil), "/work/main.go", "/work", "main.go", string(oeditor.ViewText), "go", false)

	// Stored file record from Snapshot merges user props (projectId, tracked, custom title) with live metadata.
	ref := domain.Ref{Kind: "file", ID: domain.FileRecordID("/work/orders.json")}
	snap := filterModeSnap{
		stored: map[domain.Ref]domain.Record{
			ref: {
				Kind:  "file",
				ID:    ref.ID,
				Props: map[string]any{"title": "Shop Orders", "projectId": "proj-1", "tracked": true},
			},
		},
	}
	f := j.p.Facts(snap)
	if !f.HasFocused || f.Focused.Title() != "Shop Orders" || f.Focused.StringProp("projectId") != "proj-1" || !f.Focused.BoolProp("tracked") {
		t.Fatalf("stored merge props = %+v", f.Focused.Props)
	}
}

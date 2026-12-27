package modal

import (
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// press types keys: names in <>, and all else a character each.
func press(e *Editor, keys string) Outcome {
	var all Outcome
	for keys != "" {
		k := Key{}
		if end := strings.IndexByte(keys, '>'); keys[0] == '<' && end > 1 {
			k.Name, keys = keys[1:end], keys[end+1:]
		} else {
			r := []rune(keys)[0]
			k = Key{Name: string(r), Rune: r}
			if r == ' ' {
				k.Name = "space"
			}
			keys = keys[len(string(r)):]
		}
		out := e.Press(k)
		all.Events = append(all.Events, out.Events...)
		all.Unused = append(all.Unused, out.Unused...)
	}
	return all
}

func TestKeys(t *testing.T) {
	for _, c := range []struct{ name, text, keys, want string }{
		{"delete word", "one two three\n", "dw", "two three\n"},
		{"delete counted words", "one two three four\n", "2dw", "three four\n"},
		{"dw stays in its line", "one\ntwo\n", "dw", "\ntwo\n"},
		{"change word keeps the space", "one two\n", "cwx<esc>", "x two\n"},
		{"change inside quotes", `{"a": "old"}`, `f:ci"new<esc>`, `{"a": "new"}`},
		{"delete around brackets", "f(a, (b))x", "f(da(", "fx"},
		{"inner brackets over lines", "{\n  a\n}\n", "jdi{", "{}\n"},
		{"delete lines", "a\nb\nc\n", "jdd", "a\nc\n"},
		{"delete the last line", "a\nb\n", "jdd", "a\n"},
		{"delete all lines", "a\nb\n", "dG", ""},
		{"dj over the end does nothing", "a\n", "dj", "a\n"},
		{"put lines", "a\nb\n", "yyjp", "a\nb\na\n"},
		{"put lines above", "a\nb\n", "jyyggP", "b\na\nb\n"},
		{"put characters", "ab\n", "xp", "ba\n"},
		{"named register", "a\nb\n", `"xyyjdd"xp`, "a\na\n"},
		{"register adds", "a\nb\n", `"xyyj"Xyy"xp`, "a\nb\na\nb\n"},
		{"dot repeats a change", "a b c\n", "cwx<esc>w.w.", "x x x\n"},
		{"dot after undo repeats the change", "abc\n", "xu.", "bc\n"},
		{"undo and redo", "abc\n", "xxu<ctrl+r>u", "bc\n"},
		{"one undo for an insert", "a\n", "ihello<esc>u", "a\n"},
		{"open line", "a\nb\n", "ox<esc>", "a\nx\nb\n"},
		{"join", "a\n  b\n", "J", "a b\n"},
		{"till again moves on", "a,b,c\n", "t,;D", "a,\n"},
		{"visual delete", "abcdef\n", "lvld", "adef\n"},
		{"visual lines", "a\nb\nc\n", "Vjd", "c\n"},
		{"indent and back", "a\nb\n", ">j<<", "a\n\tb\n"},
		{"upper", "abc d\n", "gUiw", "ABC d\n"},
		{"replace", "abc\n", "2rx", "xxc\n"},
		{"partner", "(a)b\n", "d%", "b\n"},
		{"search", "a b a\n", "*x", "a b \n"},
		{"wide characters", "日本語\n", "lx", "日語\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := New(c.text, Options{})
			press(e, c.keys)
			if e.Text() != c.want {
				t.Fatalf("%q on %q gave %q, want %q", c.keys, c.text, e.Text(), c.want)
			}
			if e.Mode() != Normal {
				t.Fatalf("ended in %s", e.Mode())
			}
		})
	}
}

func TestKeysWithoutMeaningGoBack(t *testing.T) {
	e := New("a\n", Options{})
	out := press(e, "gt?")
	if len(out.Unused) != 3 || out.Unused[1].Name != "t" {
		t.Fatalf("unused: %+v", out.Unused)
	}
	if out := press(e, "2d<esc>x"); len(out.Unused) != 0 || e.Text() != "\n" && e.Text() != "" {
		t.Fatalf("esc did not drop the command: %+v %q", out, e.Text())
	}
}

func TestBindingsAreData(t *testing.T) {
	for _, b := range DefaultBindings() {
		if _, ok := commands[b.Command]; !ok {
			t.Errorf("%s %s names no command: %q", b.Mode, b.Keys, b.Command)
		}
	}
	e := New("abc\n", Options{Bindings: []Binding{
		{Mode: "normal", Keys: "x", Command: "edit.swap_case_char"}, {Mode: "motion", Keys: ";", Command: ""},
	}})
	if out := press(e, "x;"); e.Text() != "Abc\n" || len(out.Unused) != 1 {
		t.Fatalf("%q %+v", e.Text(), out)
	}
}

func TestEditIsOneUndoAndKeepsTheRest(t *testing.T) {
	const text = "\ufeffa,b\r\nc,d\r\n"
	e := New(text, Options{})
	if e.Text() != text {
		t.Fatalf("the text changed by opening it: %q", e.Text())
	}
	saved := e.Revision()
	b, d := strings.Index(text, "b"), strings.Index(text, "d")
	e.Edit(Edit{b, b + 1, "BB"}, Edit{d, d + 1, ""})
	if want := "\ufeffa,BB\r\nc,\r\n"; e.Text() != want {
		t.Fatalf("got %q, want %q", e.Text(), want)
	}
	if e.Undo(); e.Text() != text || e.Revision() != saved {
		t.Fatalf("undo gave %q, revision %d", e.Text(), e.Revision())
	}
}

func TestEditsAtTheEnd(t *testing.T) {
	for _, c := range []struct {
		text string
		edit Edit
		want string
	}{
		{"a\nb\n", Edit{4, 4, "c\n"}, "a\nb\nc\n"},
		{"a\nb\n", Edit{2, 4, ""}, "a\n"},
		{"a\nb\n", Edit{2, 4, "x\n"}, "a\nx\n"},
		{"a\nb\n", Edit{0, 4, "x\n"}, "x\n"},
		{"a\nb\n", Edit{0, 4, ""}, ""},
		{"a", Edit{1, 1, "b"}, "ab"},
	} {
		e := New(c.text, Options{})
		if e.Edit(c.edit); e.Text() != c.want {
			t.Errorf("%+v on %q gave %q, want %q", c.edit, c.text, e.Text(), c.want)
		}
	}
}

func TestCommandLine(t *testing.T) {
	e := New("a1\na2\nb3\n", Options{})
	e.Execute(`%s/a(\d)/\1-/`)
	if e.Text() != "1-\n2-\nb3\n" {
		t.Fatalf("substitute gave %q", e.Text())
	}
	if e.Undo(); e.Text() != "a1\na2\nb3\n" {
		t.Fatalf("undo gave %q", e.Text())
	}
	if e.Execute("2,3d"); e.Text() != "a1\n" {
		t.Fatalf("range delete gave %q", e.Text())
	}
	out := e.Execute("wq")
	if len(out.Events) != 2 || out.Events[0].Kind != Write || out.Events[1].Kind != Quit {
		t.Fatalf("wq: %+v", out.Events)
	}
}

func TestListsGoOn(t *testing.T) {
	e := New("1. one\n", Options{KeepLists: true, KeepIndent: true})
	if press(e, "Atwo<enter>x<enter><enter>y<esc>"); e.Text() != "1. onetwo\n2. x\n\ny\n" && e.Text() != "1. onetwo\n2. x\ny\n" {
		t.Fatalf("%q", e.Text())
	}
}

func TestTheCursorStaysInView(t *testing.T) {
	e := New(strings.Repeat("x\n", 100), Options{})
	press(e, "50G")
	if top := e.Settle(10, 2, nil); e.Cursor().Line < top || e.Cursor().Line >= top+10 {
		t.Fatalf("line %d, view from %d", e.Cursor().Line, top)
	}
	if top := e.Settle(10, 2, func(int) int { return 4 }); e.Cursor().Line < top || e.Cursor().Line-top > 1 {
		t.Fatalf("wrapped: line %d, view from %d", e.Cursor().Line, top)
	}
}

// The package can go to a module of its own only as long as it needs nothing but Go itself.
func TestImportsOnlyTheStandardLibrary(t *testing.T) {
	files, _ := os.ReadDir(".")
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if first, _, _ := strings.Cut(path, "/"); first == "bright" || strings.Contains(first, ".") {
				t.Errorf("%s imports %s", f.Name(), path)
			}
		}
	}
}

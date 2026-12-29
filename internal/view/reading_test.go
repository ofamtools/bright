package view

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
)

func readText(r Reading) string {
	var out []string
	for i := range r.Len() {
		out = append(out, strings.TrimRight(r.Text(i), " "))
	}
	return strings.Join(out, "\n")
}

func TestFilesAreLaidOutByTheirFormat(t *testing.T) {
	for _, c := range []struct{ name, file, text, want string }{
		{"JSON is an outline in the order of the file", "a.json",
			`{"version":"1.2","name":"bright","tags":["a","b"],"none":null,"empty":{},"number":"12","scripts":{"build":"go build","on":true},"rows":[{"id":1,"who":"ann"},{"id":2,"who":"bo"}],"mixed":[{"a":{"b":1}},"x"]}`,
			`version  "1.2"
name     bright
tags     a · b
none     null
empty    empty object
number   "12"
scripts
  build  go build
  on     true
rows  2
     id  who
  1   1  ann
  2   2  bo
mixed  2
  1  a
       b  1
  · x`},
		{"JSON lines with the same fields are a table", "a.jsonl", "{\"a\":1,\"b\":\"x\"}\n{\"a\":20}\n", "    a  b\n1   1  x\n2  20"},
		{"broken JSON is text with numbers", "a.json", "{\"a\": \n", "  1  {\"a\":"},
		{"CSV is a table", "a.csv", "name,qty\n\"Tea, green\",3\nMilk,12\n", "   name        qty\n1  Tea, green    3\n2  Milk         12"},
		{"code has line numbers", "a.go", "package a\n\n\tx := 1\n", "  1  package a\n  2\n  3      x := 1"},
		{"an empty file says so", "a.txt", "\n", "The file is empty"},
		{"nothing reaches the terminal as a command", "a.txt", "a\x1b[31mb", "  1  a[31mb"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := readText(Read(c.file, c.text, 60, WithComponents)); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
	if got := readText(Read("a.json", `{"a":1}`, 60, AsWritten)); got != `  1  {"a":1}` {
		t.Errorf("plain: %q", got)
	}
}

func TestReadingFitsTheWidthAndLosesNothingOfJSON(t *testing.T) {
	long := strings.Repeat("word ", 40) + strings.Repeat("x", 90)
	json := `{"` + strings.Repeat("key", 12) + `":"` + long + `","list":[{"deep":{"deeper":["` + long + `"]}}]}`
	csv := "a,b,c,d,e,f,g\n" + strings.TrimSuffix(strings.Repeat("a long value,", 7), ",") + "\n"
	for name, text := range map[string]string{"a.json": json, "a.csv": csv, "a.go": "// " + long, "a.md": "# " + long} {
		for _, w := range []int{8, 24, 41, 100} {
			r := Read(name, text, w, WithComponents)
			for i := range r.Len() {
				if got := render.StringWidth(r.Text(i)); got > max(w, 24) {
					t.Fatalf("%s in %d columns: line %d takes %d: %q", name, w, i, got, r.Text(i))
				}
			}
			if name == "a.json" && w > 24 {
				letters := func(s string) string { return strings.Join(strings.Fields(s), "") }
				if n := strings.Count(letters(readText(r)), "word"); n < 60 {
					t.Errorf("%d columns lose text: %d of 80 words\n%s", w, n, readText(r))
				}
			}
		}
	}
}

func TestCodeHasColoursAcrossLines(t *testing.T) {
	look := func(r Reading, line int, part string) string {
		for _, sp := range r.lines[line].spans {
			if strings.Contains(sp.text, part) {
				return sp.look
			}
		}
		return "not there"
	}
	r := Read("a.go", "/* one\ntwo */ func f() { return \"a // b\" } // end\n", 80, WithComponents)
	for _, want := range []struct {
		line       int
		part, look string
	}{{0, "one", lookComment}, {1, "two", lookComment}, {1, "func", lookWord}, {1, "a // b", lookText}, {1, "// end", lookComment}} {
		if got := look(r, want.line, want.part); got != want.look {
			t.Errorf("%q looks %q, want %q", want.part, got, want.look)
		}
	}
	if y := Read("a.yml", "- name: it's # why\n", 80, WithComponents); look(y, 0, "name") != lookKey || look(y, 0, "why") != lookComment {
		t.Errorf("yaml %+v", y.lines[0].spans)
	}
}

func TestFileBlockInAView(t *testing.T) {
	block := FileBlock("a.md", "```json read=3\n{}\n```\nafter", 0, false)
	if got := markdown(block+"\n\n_more_", 40, WithComponents); len(got) < 2 || got[len(got)-1].text != "more" && !strings.Contains(got[len(got)-1].text, "more") {
		t.Errorf("block %+v", got)
	}
	cut := markdown(FileBlock("a.txt", "1\n2\n3\n4", 2, false), 40, WithComponents)
	if len(cut) != 3 || cut[2].text != "… 2 more lines" {
		t.Errorf("cut %+v", cut)
	}
}

func TestMarkdownComponentsCanBeSwitchedOffEverywhere(t *testing.T) {
	const table = "| A | B |\n|---|---|\n| 1 | 2 |"
	pal := render.DefaultPalette()
	file := FileBlock("a.md", table, 0, false)
	for _, on := range []bool{true, false} {
		s := flagSource{flags: map[string]bool{MarkdownComponentsSetting: on}}
		texts := func(lines []MarkdownLine) (all string) {
			for _, l := range lines {
				all += l.Text + "\n"
			}
			return all
		}
		for name, got := range map[string]string{
			"Written":    texts(Written(StyleOf(s), refpill.Set{}, table, 40, pal, pal.Text)),
			"Markdown":   texts(Markdown(table, 40, pal, pal.Text, StyleOf(s))),
			"Read":       readText(Read("a.md", table, 40, ReadingStyle(s, false))),
			"file block": texts(Written(StyleOf(s), refpill.Set{}, file, 40, pal, pal.Text)),
		} {
			if raw := strings.Contains(got, "|---|"); raw == on {
				t.Errorf("components %v: %s drew %q", on, name, got)
			}
		}
	}
}

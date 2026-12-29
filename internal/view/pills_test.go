package view

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type pillFinder struct{}

func (pillFinder) FindRef(_, id string) (refpill.Target, bool) {
	return refpill.Target{Ref: domain.Ref{Kind: "lane", ID: id}, Label: "Fix the whole login page"}, id == "lane-1234abcd"
}

// drawnPills draws a Markdown text and gives back the letters that look like a pill, per line.
func drawnPills(text string, w int) []string {
	pal := render.DefaultPalette()
	var out []string
	lines := Markdown(refpill.For(pillFinder{}).Show(text), w, pal, pal.Text, WithComponents)
	scr := render.NewScreen(w, len(lines))
	for y, l := range lines {
		l.Draw(scr, 0, y, w, pal.Bg, pal)
		pill := ""
		for x := range w {
			if c := scr.CellAt(x, y); c.Attrs&vt.AttrUnderline != 0 {
				pill += string(c.Rune)
			}
		}
		if pill != "" {
			out = append(out, pill)
		}
	}
	return out
}

func TestAWrappedPillLooksLikeOneOnEveryLine(t *testing.T) {
	for name, text := range map[string]string{
		"plain":     "see lane-1234abcd ok",
		"formatted": "a **bold** lane-1234abcd and `code`",
		"in bold":   "**see lane-1234abcd ok**",
		"quote":     "> a **bold** lane-1234abcd ok",
		"table":     "| a | b |\n|---|---|\n| x | lane-1234abcd |",
	} {
		got := drawnPills(text, 16)
		letters := ""
		for _, pill := range got {
			for _, r := range pill {
				if r != ' ' {
					letters += string(r)
				}
			}
		}
		if len(got) < 2 || letters != "Fixthewholeloginpage" {
			t.Errorf("%s: pills %q", name, got)
		}
	}
}

func TestCodeAndFilesHaveNoPills(t *testing.T) {
	for _, text := range []string{
		"```\nshow lane-1234abcd\n```",
		"run `show lane-1234abcd now`",
		FileBlock("a.md", "```\nx\n```\nlane-1234abcd here", 0, false),
	} {
		if got := refpill.For(pillFinder{}).Show(text); got != text {
			t.Errorf("Show(%q) = %q", text, got)
		}
	}
}

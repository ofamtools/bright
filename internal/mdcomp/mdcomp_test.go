package mdcomp

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/mdcomp/parse"
	"ofam.dev/mabuchii/internal/render"
)

func TestParseTypedBlockComponents(t *testing.T) {
	doc := strings.Join([]string{
		"# Top Heading",
		"## Sub Heading",
		"",
		"| Name | Count | Align |",
		"|:---|---:|:---:|",
		"| Tea | 3 | ok |",
		"",
		"```go",
		"func main() {}",
		"```",
		"",
		"> [!WARNING] Watch out",
		"> Check the config",
		"",
		"> Plain quote",
		"",
		"- [ ] First task",
		"- [x] Done task",
		"",
		"- Bullet A",
		"  - Nested B",
		"",
		"1. Step one",
		"2. Step two",
		"",
		"---",
		"",
		"Plain paragraph line",
	}, "\n")

	blocks := Parse(doc)
	var kinds []BlockKind
	for _, b := range blocks {
		if b.Kind() != parse.KindBlank {
			kinds = append(kinds, b.Kind())
		}
	}
	want := []BlockKind{
		parse.KindHeading,
		parse.KindHeading,
		parse.KindTable,
		parse.KindCodeBlock,
		parse.KindCallout,
		parse.KindBlockquote,
		parse.KindChecklist,
		parse.KindList,
		parse.KindList,
		parse.KindDivider,
		parse.KindParagraph,
	}
	if len(kinds) != len(want) {
		t.Fatalf("got %d non-blank blocks (%v), want %d (%v)", len(kinds), kinds, len(want), want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("block %d: got kind %v, want %v", i, kinds[i], want[i])
		}
	}

	// Verify table alignments and checklist 0-based line indices.
	for _, b := range blocks {
		switch x := b.(type) {
		case Table:
			if !x.HasHeader || len(x.Aligns) != 3 || x.Aligns[0] != parse.AlignLeft || x.Aligns[1] != parse.AlignRight || x.Aligns[2] != parse.AlignCenter {
				t.Errorf("unexpected table parse: %+v", x)
			}
		case Checklist:
			if len(x.Items) != 2 || x.Items[0].LineIdx != 16 || x.Items[0].Checked || x.Items[1].LineIdx != 17 || !x.Items[1].Checked {
				t.Errorf("unexpected checklist items: %+v", x.Items)
			}
		case Callout:
			if x.CalloutKind != "WARNING" || x.Title != "Watch out" || len(x.Lines) != 1 || x.Lines[0] != "Check the config" {
				t.Errorf("unexpected callout: %+v", x)
			}
		}
	}
}

func TestRenderTableUsesGridFitAlignmentAndNarrowFallback(t *testing.T) {
	md := "| Name | Qty | Note |\n|:---|---:|:---:|\n| Tea | 3 | green |\n| Milk | 120 | oat |"
	lines := Render(md, Options{Width: 40})
	if len(lines) != 4 {
		t.Fatalf("expected 4 lines (header, rule, 2 rows), got %d: %+v", len(lines), lines)
	}
	if !lines[0].Bold || !lines[0].Raised || lines[0].Tone != "amber" {
		t.Errorf("header line style unexpected: %+v", lines[0])
	}
	if lines[1].Tone != "border" || !strings.Contains(lines[1].Text, "─") {
		t.Errorf("rule line unexpected: %+v", lines[1])
	}
	if !lines[3].Raised || lines[2].Raised {
		t.Errorf("expected alternating row surface: row0=%v row1=%v", lines[2].Raised, lines[3].Raised)
	}
	for i, l := range lines {
		if got := render.StringWidth(l.Text); got > 40 {
			t.Errorf("line %d exceeds width 40 (%d): %q", i, got, l.Text)
		}
	}

	// Narrow width fallback stacks rows as Header: Value without overflowing.
	narrow := Render(md, Options{Width: 14})
	if len(narrow) < 6 {
		t.Fatalf("expected stacked narrow fallback lines, got %d: %+v", len(narrow), narrow)
	}
	if !strings.Contains(narrow[0].Text, "Name:") {
		t.Errorf("expected stacked key label, got %q", narrow[0].Text)
	}
}

func TestRenderHeadingLevelsCalloutsCodeHighlighterAndSimpleMode(t *testing.T) {
	md := "# H1\n## H2\n### H3\n#### H4\n\n> [!TIP]\n> Reuse grid\n\n```go\nfunc f() {}\n```"
	called := false
	lines := Render(md, Options{
		Width: 60,
		Highlight: func(lang, code string, w int) []Line {
			called = lang == "go" && strings.Contains(code, "func")
			return []Line{{Text: code, Spans: []Span{{Text: "func", Look: "violet"}, {Text: " f() {}"}}, CheckAt: -1}}
		},
	})
	if !called {
		t.Fatal("expected Highlight hook to be called for fenced go block")
	}
	var tones []string
	for _, l := range lines {
		if l.Nav != "" {
			tones = append(tones, l.Tone)
		}
	}
	if strings.Join(tones, ",") != "amber,accent,cyan," {
		t.Errorf("heading tones = %v, want amber,accent,cyan,''", tones)
	}

	// Simple opt-out mode renders without callout bars or syntax highlighter.
	called = false
	simple := Render(md, Options{
		Width:  60,
		Simple: true,
		Highlight: func(string, string, int) []Line {
			called = true
			return nil
		},
	})
	if called {
		t.Error("simple mode must not call syntax highlighter")
	}
	if len(simple) == 0 {
		t.Fatal("simple mode returned no lines")
	}
}

func TestInlineLinksAndPerLineLinkURL(t *testing.T) {
	spans := ParseInline("See [Docs](https://example.com) and [Guide](docs/guide.md) and [Top](#top)")
	var uris []string
	for _, sp := range spans {
		if sp.Look == "link" {
			uris = append(uris, sp.URI)
		}
	}
	want := []string{"https://example.com", "docs/guide.md", "#top"}
	if len(uris) != len(want) {
		t.Fatalf("got links %v, want %v", uris, want)
	}
	for i := range want {
		if uris[i] != want[i] {
			t.Errorf("link %d = %q, want %q", i, uris[i], want[i])
		}
	}
	if got := FirstURL("Open [Guide](docs/guide.md)"); got != "docs/guide.md" {
		t.Errorf("FirstURL = %q, want docs/guide.md", got)
	}
}

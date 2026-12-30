package mdcomp

import (
	"slices"
	"strings"
	"testing"
)

func TestXMLBlockWrapsWithMarkersAndPreservesInnerStyling(t *testing.T) {
	md := "<task-notification id=\"42\" status=\"ok\">\n## Build finished\n\nThe **parser** reads `a_b`.\n- unit tests\n</task-notification>"
	lines := Render(md, Options{Width: 64})
	if len(lines) < 5 {
		t.Fatalf("expected framed XML block lines, got %d: %+v", len(lines), lines)
	}
	first, last := lines[0], lines[len(lines)-1]
	if !strings.Contains(first.Text, "‹task-notification›") || !strings.Contains(first.Text, `id="42" status="ok"`) {
		t.Errorf("opening marker missing tag/props: %q", first.Text)
	}
	if !strings.Contains(last.Text, "‹/task-notification›") || !strings.Contains(last.Text, `id="42" status="ok"`) {
		t.Errorf("closing marker missing tag/props: %q", last.Text)
	}
	if !first.Raised || !last.Raised {
		t.Errorf("expected raised surface on XML markers: first=%v last=%v", first.Raised, last.Raised)
	}

	var sawHeading, sawBold, sawCode, sawList bool
	for _, l := range lines[1 : len(lines)-1] {
		if !l.Raised || !strings.HasPrefix(l.Text, "┃") {
			t.Errorf("inner line should be framed and raised: %+v", l)
		}
		if strings.Contains(l.Text, "Build finished") && l.Bold && l.Tone == "accent" {
			sawHeading = true
		}
		if slices.ContainsFunc(l.Spans, func(sp Span) bool { return sp.Text == "parser" && sp.Look == "bold" }) {
			sawBold = true
		}
		if slices.ContainsFunc(l.Spans, func(sp Span) bool { return sp.Text == "a_b" && sp.Look == "code" }) {
			sawCode = true
		}
		if strings.Contains(l.Text, "• unit tests") {
			sawList = true
		}
	}
	if !sawHeading || !sawBold || !sawCode || !sawList {
		t.Errorf("inner styling lost: heading=%v bold=%v code=%v list=%v\nlines=%+v", sawHeading, sawBold, sawCode, sawList, lines)
	}
}

func TestXMLInlineAndUnclosedAndCodeIgnored(t *testing.T) {
	inline := Render(`Check <note prio="1">**very** `+"`fast`"+`</note> now.`, Options{Width: 80})
	if len(inline) != 1 {
		t.Fatalf("expected 1 inline line, got %d", len(inline))
	}
	if !strings.Contains(inline[0].Text, `‹note prio="1"›`) || !strings.Contains(inline[0].Text, `‹/note›`) {
		t.Errorf("inline XML markers missing: %q", inline[0].Text)
	}
	if !slices.ContainsFunc(inline[0].Spans, func(sp Span) bool { return sp.Text == "very" && sp.Look == "bold" }) ||
		!slices.ContainsFunc(inline[0].Spans, func(sp Span) bool { return sp.Text == "fast" && sp.Look == "code" }) {
		t.Errorf("inline XML inner styles lost: %+v", inline[0].Spans)
	}

	unclosed := Render("Use <placeholder> here.", Options{Width: 60})
	if len(unclosed) != 1 || unclosed[0].Text != "Use <placeholder> here." {
		t.Errorf("unclosed tag should remain untouched: %+v", unclosed)
	}

	inCode := Render("`<tag>raw</tag>`", Options{Width: 60})
	if len(inCode) != 1 || !strings.Contains(inCode[0].Text, "<tag>raw</tag>") {
		t.Errorf("XML inside inline code should remain untouched: %+v", inCode)
	}
}

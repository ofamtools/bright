package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestTasksInlineEditVisualLineReadlineAndInsertStart(t *testing.T) {
	longText := "alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima mike november oscar papa quebec romeo"

	for _, surface := range []string{"split", "lanes", "modal"} {
		t.Run("surface="+surface, func(t *testing.T) {
			fullSpec, modalSpec := Specs()
			var p *Page
			s := newFakeSnap()
			s.w, s.h, s.fw = 70, 20, 70
			if surface == "modal" {
				p = modalSpec.New().(*Page)
				s.layout = "split"
			} else {
				p = fullSpec.New().(*Page)
				s.layout = surface
				if surface == "split" {
					s.flags["ui.tasks_hub_split"] = false
				}
			}
			s.records["task"] = []domain.Record{
				rec("task", "t1", map[string]any{"title": longText, "body": longText, "status": "todo", "level": 1}),
			}

			// Trigger "i" must always put caret at index 0 even on a wrapped multi-line task.
			p.Do(page.Command{Name: "edit", Arg: "i"}, s)
			renderScreen(p, s, 70, 20)
			if f := p.Facts(s); f.Caret != 0 {
				t.Fatalf("%s: trigger 'i' caret = %d, want 0", surface, f.Caret)
			}
			p.Do(page.Command{Name: "commit"}, s)

			// Trigger "A" puts caret at the end (on the last visual line); render wires SetWrapWidth.
			p.Do(page.Command{Name: "edit", Arg: "A"}, s)
			renderScreen(p, s, 70, 20)
			wrapW := p.b.editWrapWidth()
			if wrapW <= 0 {
				t.Fatalf("%s: editBuf.WrapWidth() = %d, want > 0", surface, wrapW)
			}
			lines, _, _ := render.WrapCells(longText, len([]rune(longText)), wrapW)
			if len(lines) < 2 {
				t.Fatalf("%s: expected wrapped lines >= 2 at width %d, got %d", surface, wrapW, len(lines))
			}

			// Ctrl+A ("start") moves to the start of the LAST visual line, NOT index 0.
			p.Do(page.Edit{Op: "start"}, s)
			lastLineStart := p.Facts(s).Caret
			if lastLineStart <= 0 || lastLineStart >= len([]rune(longText)) {
				t.Fatalf("%s: Ctrl+A on last visual line moved caret to %d (len=%d), want start of last visual line (>0)", surface, lastLineStart, len([]rune(longText)))
			}

			// Ctrl+E ("end") moves back to the end of the last visual line.
			p.Do(page.Edit{Op: "end"}, s)
			if got := p.Facts(s).Caret; got != len([]rune(longText)) {
				t.Fatalf("%s: Ctrl+E on last visual line caret = %d, want %d", surface, got, len([]rune(longText)))
			}

			// Ctrl+U ("kill-start") kills ONLY the current visual line, leaving earlier lines intact.
			p.Do(page.Edit{Op: "kill-start"}, s)
			afterKillStart := p.Facts(s).Extra["editText"]
			if afterKillStart == "" || len([]rune(afterKillStart)) != lastLineStart {
				t.Fatalf("%s: Ctrl+U left %q (len=%d), want prefix of len %d", surface, afterKillStart, len([]rune(afterKillStart)), lastLineStart)
			}

			// Reset to full text, move to index 0, and Ctrl+K ("kill-end") kills ONLY the first visual line.
			p.Do(page.Command{Name: "commit"}, s)
			s.records["task"][0] = rec("task", "t1", map[string]any{"title": longText, "body": longText, "status": "todo", "level": 1})
			p.Do(page.Command{Name: "edit", Arg: "i"}, s)
			renderScreen(p, s, 70, 20)
			p.Do(page.Edit{Op: "kill-end"}, s)
			afterKillEnd := p.Facts(s).Extra["editText"]
			if afterKillEnd == "" || afterKillEnd == longText {
				t.Fatalf("%s: Ctrl+K on first visual line left %q, want remaining lines intact", surface, afterKillEnd)
			}

			// Opt-out via ui.readline_visual_lines=false falls back to logical line (index 0).
			p.Do(page.Command{Name: "commit"}, s)
			s.records["task"][0] = rec("task", "t1", map[string]any{"title": longText, "body": longText, "status": "todo", "level": 1})
			s.flags["ui.readline_visual_lines"] = false
			p.Do(page.Command{Name: "edit", Arg: "A"}, s)
			renderScreen(p, s, 70, 20)
			p.Do(page.Edit{Op: "start"}, s)
			if got := p.Facts(s).Caret; got != 0 {
				t.Fatalf("%s: ui.readline_visual_lines=false Ctrl+A caret = %d, want 0", surface, got)
			}
		})
	}
}

func TestHubComposerVisualLineReadline(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	s := newFakeSnap()
	s.layout = "split"
	s.w, s.h, s.fw = 100, 30, 100
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Compose target", "status": "in_progress", "level": 1}),
	}

	// Render once to settle split hub, then open composer.
	renderScreen(p, s, 100, 30)
	p.Do(HubAction("task.hub_compose", ""), s)
	renderScreen(p, s, 100, 30)

	wrapW := p.hubBuf.WrapWidth()
	if wrapW < 4 {
		t.Fatalf("hubBuf.WrapWidth() = %d, want >= 4", wrapW)
	}

	// Type a prompt longer than 2 visual lines (WrapInput hard-wraps every wrapW runes).
	prompt := strings.Repeat("a", wrapW) + strings.Repeat("b", wrapW) + "TAIL"
	for _, r := range prompt {
		p.Do(page.Type{Rune: r}, s)
	}
	renderScreen(p, s, 100, 30)

	// Ctrl+A moves to start of the 3rd visual line (2 * wrapW), NOT 0.
	p.Do(page.Edit{Op: "start"}, s)
	if got := p.Facts(s).Caret; got != 2*wrapW {
		t.Fatalf("hub composer Ctrl+A caret = %d, want %d (2*wrapW)", got, 2*wrapW)
	}

	// Ctrl+E moves to end of the 3rd visual line.
	p.Do(page.Edit{Op: "end"}, s)
	if got := p.Facts(s).Caret; got != len([]rune(prompt)) {
		t.Fatalf("hub composer Ctrl+E caret = %d, want %d", got, len([]rune(prompt)))
	}

	// Ctrl+U kills only "TAIL" on the 3rd visual line.
	p.Do(page.Edit{Op: "kill-start"}, s)
	wantAfterU := strings.Repeat("a", wrapW) + strings.Repeat("b", wrapW)
	if got := p.Facts(s).Extra["editText"]; got != wantAfterU {
		t.Fatalf("hub composer Ctrl+U text len=%d, want len=%d", len(got), len(wantAfterU))
	}

	// Move to index 0 via logical line opt-out, then re-enable visual lines and test Ctrl+K on first visual line.
	s.flags["ui.readline_visual_lines"] = false
	p.Do(page.Edit{Op: "start"}, s)
	if got := p.Facts(s).Caret; got != 0 {
		t.Fatalf("hub composer ui.readline_visual_lines=false Ctrl+A caret = %d, want 0", got)
	}

	s.flags["ui.readline_visual_lines"] = true
	p.Do(page.Edit{Op: "kill-end"}, s)
	wantAfterK := strings.Repeat("b", wrapW)
	if got := p.Facts(s).Extra["editText"]; got != wantAfterK {
		t.Fatalf("hub composer Ctrl+K on first visual line got %q, want %q", got, wantAfterK)
	}
}

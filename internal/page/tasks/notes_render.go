package tasks

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	notesGutterGlyph        = "✎"
	defaultInlineNotesLines = 6
)

func hasTaskNotes(t domain.Record) bool {
	return strings.TrimSpace(t.StringProp("notes")) != ""
}

func tasksNotesGutterEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_notes_gutter", true)
}

func tasksInlineNotesDefault(s page.Snapshot) bool {
	if s == nil {
		return false
	}
	return s.Flag("ui.tasks_inline_notes", false)
}

func tasksHubNotesEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_hub_notes", true)
}

// ToggleNotes toggles inline notes expansion for taskID (or the focused task when empty).
func ToggleNotes(taskID string) page.Intent {
	return page.Command{Name: "toggle_notes", Arg: taskID}
}

func (p *Page) notesInlineExpanded(taskID string, s page.Snapshot) bool {
	if v, ok := p.notesExpanded[taskID]; ok {
		return v
	}
	return tasksInlineNotesDefault(s)
}

func (p *Page) toggleTaskNotes(taskID string, s page.Snapshot) []page.Effect {
	if taskID == "" {
		if tk, ok := p.hubTask(s); ok {
			taskID = tk.ID
		}
	}
	if taskID == "" {
		return nil
	}
	if p.notesExpanded == nil {
		p.notesExpanded = map[string]bool{}
	}
	next := !p.notesInlineExpanded(taskID, s)
	p.notesExpanded[taskID] = next
	if next {
		return []page.Effect{page.Status{Text: "Expanded task notes inline (z n collapse)"}}
	}
	return []page.Effect{page.Status{Text: "Collapsed inline task notes (z n expand)"}}
}

// inlineNoteLines wraps t's non-empty notes for inline display in the Tasks list.
func inlineNoteLines(t domain.Record, w, maxLines int) ([]string, bool) {
	raw := strings.TrimSpace(t.StringProp("notes"))
	if raw == "" {
		return nil, false
	}
	if maxLines <= 0 {
		maxLines = defaultInlineNotesLines
	}
	wrapped := wrapText(raw, max(8, w-4))
	if len(wrapped) <= maxLines {
		return wrapped, false
	}
	if maxLines == 1 {
		return wrapped[:1], true
	}
	shown := maxLines - 1
	hidden := len(wrapped) - shown
	out := make([]string, maxLines)
	copy(out, wrapped[:shown])
	out[shown] = fmt.Sprintf("… (+%d more note lines)", hidden)
	return out, true
}

func notesGutterStyle(expanded, selected bool, pal render.Palette) (vt.Color, string, vt.Attr) {
	if expanded || selected {
		return nonFocusGutterColor(pal.Amber, pal), "amber", vt.AttrBold
	}
	return nonFocusGutterColor(pal.TextDim, pal), "textDim", 0
}

// drawInlineNoteLine draws one wrapped inline note row beneath a task with a subtle amber rail.
func drawInlineNoteLine(scr *render.Screen, x, y, w int, line string, first, overflow bool, bg vt.Color, pal render.Palette) {
	if w <= 2 {
		return
	}
	railCol := nonFocusGutterColor(pal.Amber, pal)
	scr.DrawText(x, y, 2, "▎ ", railCol, bg, 0)
	tx := x + 2
	tw := w - 2
	if first && tw > 3 {
		scr.DrawText(tx, y, 2, notesGutterGlyph+" ", railCol, bg, vt.AttrBold)
		tx += 2
		tw -= 2
	} else if !first && tw > 3 {
		tx += 2
		tw -= 2
	}
	if overflow {
		scr.DrawTruncated(tx, y, max(0, tw), line, pal.Muted, bg, vt.AttrItalic)
		return
	}
	scr.DrawTruncated(tx, y, max(0, tw), line, pal.TextDim, bg, 0)
}

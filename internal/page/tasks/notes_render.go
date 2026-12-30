package tasks

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks/thoughts"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	notesGutterGlyph        = "✎"
	defaultInlineNotesLines = 6
)

func hasTaskNotes(t domain.Record) bool { return thoughts.HasNotes(t) }
func tasksNotesGutterEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag("ui.tasks_notes_gutter", true)
}
func tasksInlineNotesDefault(s page.Snapshot) bool {
	return s != nil && s.Flag("ui.tasks_inline_notes", false)
}
func tasksHubNotesEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag("ui.tasks_hub_notes", true)
}
func tasksMinimalAwarenessEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag("ui.tasks_minimal_awareness", true)
}

// ToggleNotes toggles inline notes/thoughts/links expansion for taskID (or the focused task).
func ToggleNotes(taskID string) page.Intent { return page.Command{Name: "toggle_notes", Arg: taskID} }

func (p *Page) notesInlineExpanded(taskID string, s page.Snapshot) bool {
	if v, ok := p.notesExpanded[taskID]; ok {
		return v
	}
	return tasksInlineNotesDefault(s)
}

func (p *Page) toggleTaskNotes(taskID string, s page.Snapshot) []page.Effect {
	var tk domain.Record
	if taskID == "" {
		if cur, ok := p.hubTask(s); ok {
			tk, taskID = cur, cur.ID
		}
	} else if rec, ok := s.Record(domain.Ref{Kind: "task", ID: taskID}); ok {
		tk = rec
	} else {
		for _, cand := range p.visible(s) {
			if cand.ID == taskID {
				tk = cand
				break
			}
		}
	}
	if taskID == "" {
		return nil
	}
	if p.notesExpanded == nil {
		p.notesExpanded = map[string]bool{}
	}
	cur := p.notesInlineExpanded(taskID, s)
	if !cur && !thoughts.HasAny(tk, p.index.of(s)[taskID]) {
		return []page.Effect{page.Status{Text: "No notes, comments, or linked items on this task"}}
	}
	next := !cur
	p.notesExpanded[taskID] = next
	p.notesRevision++
	if next {
		return []page.Effect{page.Status{Text: "Expanded task thoughts & links inline (z n collapse)"}}
	}
	return []page.Effect{page.Status{Text: "Collapsed task thoughts & links inline (z n expand)"}}
}

func notesGutterStyle(expanded, selected bool, pal render.Palette) (vt.Color, string, vt.Attr) {
	if expanded || selected {
		return nonFocusGutterColor(pal.Amber, pal), "amber", vt.AttrBold
	}
	return nonFocusGutterColor(pal.TextDim, pal), "textDim", 0
}

// drawInlineNoteLine draws one inline note, comment, thought, or association summary row beneath a task.
func drawInlineNoteLine(scr *render.Screen, x, y, w int, il thoughts.Line, bg vt.Color, pal render.Palette) {
	if w <= 2 {
		return
	}
	railCol, glyph, textCol, textAttr, glyphAttr := thoughts.LineStyle(il, pal)
	scr.DrawText(x, y, 2, "▎ ", railCol, bg, 0)
	tx, tw := x+2, w-2
	if il.First && glyph != "" && tw > 3 {
		scr.DrawText(tx, y, 2, glyph+" ", railCol, bg, glyphAttr)
	}
	if tw > 3 {
		tx += 2
		tw -= 2
	}
	scr.DrawTruncated(tx, y, max(0, tw), il.Text, textCol, bg, textAttr)
}

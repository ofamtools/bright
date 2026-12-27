// Package prompts is the Saved Prompts page: hierarchical folder drill-down
// navigation over first-class `prompt` records with inline CRUD, execution,
// search filtering, and a live preview pane.
package prompts

import (
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

// Page owns all mutable state for the Saved Prompts nested-nav page.
// Zero exported fields and zero anonymous struct embedding.
type Page struct {
	levelKinds    []navLevelKind
	levelKeys     []string
	levelLabels   []string
	levelCursors  []list.List
	cursor        list.List
	search        *searchbox.Box
	previewScroll int
	lastW, lastH  int
}

// Spec registers the Saved Prompts page with the shell.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			return &Page{search: searchbox.New()}
		},
		Keys: []page.Key{
			{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "activate"}},
			{Name: "space", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "drill"}},
			{Name: "backspace", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "back"}},
			{Name: "n", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "create"}},
			{Name: "a", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "create"}},
			{Name: "e", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit"}},
			{Name: "r", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "run"}},
			{Name: "J", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "preview_down"}},
			{Name: "K", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "preview_up"}},
		},
	}
}

func (p *Page) currentLevel() (navLevelKind, string, string) {
	n := len(p.levelKinds)
	if n == 0 {
		return levelRoot, "", ""
	}
	parent := "Prompts"
	if n >= 2 {
		parent = p.levelLabels[n-2]
	}
	return p.levelKinds[n-1], p.levelKeys[n-1], parent
}

func (p *Page) breadcrumbs() []string {
	out := make([]string, 0, len(p.levelLabels)+1)
	out = append(out, "Prompts")
	out = append(out, p.levelLabels...)
	return out
}

func (p *Page) pathID() string {
	if len(p.levelKinds) == 0 {
		return "root"
	}
	parts := make([]string, 0, len(p.levelKinds))
	for i, lk := range p.levelKinds {
		if k := p.levelKeys[i]; k != "" {
			parts = append(parts, k)
		} else {
			parts = append(parts, string(lk))
		}
	}
	return strings.Join(parts, "/")
}

func (p *Page) nestedEnabled(s page.Snapshot) bool {
	return s.Flag("ui.prompts_page", true)
}

func (p *Page) rows(s page.Snapshot) []navRow {
	return p.rowsBy(s, p.search.Matcher(s, "prompt"))
}

func (p *Page) rowsBy(s page.Snapshot, match domain.FilterMatcher) []navRow {
	lk, key, parent := p.currentLevel()
	return buildRows(s, lk, key, parent, lookup{text: p.search.Text(), match: match}, p.nestedEnabled(s))
}

// Found are the folders and prompts that the filter would leave.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	left := map[string]bool{}
	kept := p.rowsBy(s, match)
	id := rowID(kept)
	for i, r := range kept {
		left[id(i)] = r.kind != rowBack
	}
	var found []int
	rows := p.rows(s)
	id = rowID(rows)
	for i := range rows {
		if left[id(i)] {
			found = append(found, i)
		}
	}
	return found, true
}

func rowHeight(rows []navRow, row int, first bool) int {
	if row < 0 || row >= len(rows) {
		return 1
	}
	sec := rows[row].section
	if sec == "" {
		return 1
	}
	if first {
		return 2 // section title + row
	}
	if row == 0 || rows[row-1].section != sec {
		return 3 // blank spacer + section title + row
	}
	return 1
}

func (p *Page) settle(s page.Snapshot) {
	if !fits(p.lastW, p.lastH) {
		return
	}
	rows := p.rows(s)
	avail := listVisibleLines(p.lastH)
	p.cursor.SettleHeights(len(rows), avail, func(row int, first bool) int {
		return rowHeight(rows, row, first)
	})
}

func (p *Page) pushLevel(t navTarget, s page.Snapshot) {
	p.levelCursors = append(p.levelCursors, p.cursor)
	p.levelKinds = append(p.levelKinds, t.level)
	p.levelKeys = append(p.levelKeys, t.key)
	p.levelLabels = append(p.levelLabels, t.label)
	p.cursor.Reset()
	p.previewScroll = 0
	p.settle(s)
}

func (p *Page) popLevel(s page.Snapshot) bool {
	n := len(p.levelKinds)
	if n == 0 {
		return false
	}
	p.levelKinds = p.levelKinds[:n-1]
	p.levelKeys = p.levelKeys[:n-1]
	p.levelLabels = p.levelLabels[:n-1]
	if len(p.levelCursors) >= n {
		p.cursor = p.levelCursors[n-1]
		p.levelCursors = p.levelCursors[:n-1]
	} else {
		p.cursor.Reset()
	}
	p.previewScroll = 0
	p.settle(s)
	return true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rows := p.rows(s)
	at := p.cursor.At(len(rows))
	vt, vb := p.cursor.ViewRange(len(rows))
	nested := p.nestedEnabled(s)

	layout := "nested"
	if !nested {
		layout = "flat"
	}
	extra := map[string]string{
		"depth":     strconv.Itoa(len(p.levelKinds)),
		"path":      p.pathID(),
		"layout":    layout,
		"rowKind":   "empty",
		"hasPrompt": "false",
	}

	f := page.Facts{
		Badge:   page.Badge{Text: "✦ Prompts", Color: "violet"},
		Search:  p.search.Facts(),
		ModeFor: "prompt",
		NewKind: "prompt",
		Cursor: page.Cursor{
			At:          at,
			Size:        len(rows),
			Chrome:      rowsTop + 1,
			RowHeight:   1,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
			InHistory:   true,
		},
		Extra: extra,
	}
	if len(rows) > 0 {
		cur := rows[at]
		switch cur.kind {
		case rowBack:
			extra["rowKind"] = "back"
		case rowFolder:
			extra["rowKind"] = "folder"
		case rowPrompt:
			extra["rowKind"] = "prompt"
			extra["hasPrompt"] = "true"
			f.Focused, f.HasFocused = cur.rec, true
		}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.settle(s)
	case page.Select:
		rows := p.rows(s)
		prev := p.cursor.At(len(rows))
		p.cursor.Select(in.Index, len(rows))
		if p.cursor.At(len(rows)) != prev {
			p.previewScroll = 0
		}
		p.settle(s)
	case page.Click:
		switch in.Kind {
		case "row", "section":
			rows := p.rows(s)
			prev := p.cursor.At(len(rows))
			p.cursor.Select(in.Index, len(rows))
			if p.cursor.At(len(rows)) != prev {
				p.previewScroll = 0
			}
			p.settle(s)
		case "crumb":
			if p.nestedEnabled(s) && in.Index >= 0 {
				for len(p.levelKinds) > in.Index {
					p.popLevel(s)
				}
			}
		}
	case page.JumpRoot:
		rows := p.rows(s)
		cur := p.cursor.At(len(rows))
		next := list.JumpRootIndex(cur, len(rows), in.Delta, func(i int) bool {
			return i == 0 || rows[i].section != rows[i-1].section
		})
		p.cursor.Select(next, len(rows))
		p.previewScroll = 0
		p.settle(s)
	case page.Column:
		if !p.nestedEnabled(s) {
			return nil
		}
		if in.Step > 0 {
			p.drillSelected(s)
		} else if in.Step < 0 {
			p.popLevel(s)
		}
	case page.Search:
		if p.search.Do(in) || in.Op == "clear" {
			p.cursor.Reset()
			p.previewScroll = 0
			p.settle(s)
		}
	case page.Show:
		p.focusRecord(in.Record, s)
	case page.Reveal:
		p.focusRecord(in.Record, s)
		if f := p.Facts(s); f.Focused.Ref() != in.Record.Ref() && p.search.Text() != "" {
			p.search.Do(page.Search{Op: "clear"}) // the typed search hid it
			p.focusRecord(in.Record, s)
		}
	case page.Command:
		return p.command(in, s)
	}
	return nil
}

func (p *Page) focusRecord(rec domain.Record, s page.Snapshot) {
	if rec.Kind != "prompt" || rec.ID == "" {
		return
	}
	rows := p.rows(s)
	if idx := slices.IndexFunc(rows, func(r navRow) bool {
		return r.kind == rowPrompt && r.rec.Ref() == rec.Ref()
	}); idx >= 0 {
		p.cursor.Select(idx, len(rows))
		p.previewScroll = 0
		p.settle(s)
		return
	}
	if !p.nestedEnabled(s) {
		return
	}
	// Reset to root -> All Prompts so any prompt record can be selected reliably.
	p.levelKinds = nil
	p.levelKeys = nil
	p.levelLabels = nil
	p.levelCursors = nil
	p.cursor.Reset()
	p.pushLevel(navTarget{level: levelAll, key: "all", label: "All Prompts"}, s)
	rows = p.rows(s)
	if idx := slices.IndexFunc(rows, func(r navRow) bool {
		return r.kind == rowPrompt && r.rec.Ref() == rec.Ref()
	}); idx >= 0 {
		p.cursor.Select(idx, len(rows))
		p.previewScroll = 0
		p.settle(s)
	}
}

func (p *Page) drillSelected(s page.Snapshot) bool {
	rows := p.rows(s)
	if len(rows) == 0 {
		return false
	}
	cur := rows[p.cursor.At(len(rows))]
	if cur.kind == rowFolder {
		p.pushLevel(cur.target, s)
		return true
	}
	return false
}

func (p *Page) command(cmd page.Command, s page.Snapshot) []page.Effect {
	rows := p.rows(s)
	var cur *navRow
	if len(rows) > 0 {
		r := rows[p.cursor.At(len(rows))]
		cur = &r
	}
	switch cmd.Name {
	case "activate":
		if cur == nil {
			return nil
		}
		switch cur.kind {
		case rowBack:
			p.popLevel(s)
		case rowFolder:
			p.pushLevel(cur.target, s)
		case rowPrompt:
			return []page.Effect{page.Open{Ref: cur.rec.Ref()}}
		}
	case "drill":
		if cur == nil {
			return nil
		}
		switch cur.kind {
		case rowBack:
			p.popLevel(s)
		case rowFolder:
			p.pushLevel(cur.target, s)
		}
	case "back":
		if p.nestedEnabled(s) {
			p.popLevel(s)
		}
	case "create":
		lk, key, _ := p.currentLevel()
		props := prefillPropsForContext(lk, key, cur)
		return []page.Effect{page.Ask{
			Action: "record.create",
			Args: map[string]any{
				"kind":  "prompt",
				"props": props,
			},
		}}
	case "edit":
		if cur == nil || cur.kind != rowPrompt {
			return []page.Effect{page.Status{Text: "Select a prompt to edit (press l/enter to open folder)"}}
		}
		return []page.Effect{page.Form{Record: cur.rec}}
	case "run":
		if cur == nil || cur.kind != rowPrompt {
			return []page.Effect{page.Status{Text: "Select a prompt to run (press l/enter to open folder)"}}
		}
		return runPromptEffects(cur.rec)
	case "preview_down":
		step := max(1, cmd.N)
		p.previewScroll += step
	case "preview_up":
		step := max(1, cmd.N)
		p.previewScroll = max(0, p.previewScroll-step)
	}
	return nil
}

func runPromptEffects(rec domain.Record) []page.Effect {
	body := strings.TrimSpace(promptBody(rec))
	if body == "" {
		body = rec.Title()
	}
	args := map[string]any{
		"title":    rec.Title(),
		"prompt":   body,
		"promptId": rec.ID,
	}
	if pid := promptProjectID(rec); pid != "" {
		args["projectId"] = pid
	}
	if tk := promptTargetKind(rec); tk != "" {
		args["targetKind"] = tk
	}
	if model := promptModel(rec); model != "" {
		args["model"] = model
	}
	if harness := strings.TrimSpace(rec.StringProp("harness")); harness != "" {
		args["harness"] = harness
	}
	return []page.Effect{page.Ask{
		Action: "pane.spawn",
		Args:   args,
	}}
}

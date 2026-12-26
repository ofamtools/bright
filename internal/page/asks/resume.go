package asks

import (
	"encoding/json"
	"slices"

	"bright/internal/page"
	"bright/internal/page/list"
)

type keptSide struct {
	Row    list.Kept `json:"row"`
	InText bool      `json:"inText,omitempty"`
	Scroll int       `json:"scroll,omitempty"`
}

func (d *side) keep(rows []entry) keptSide {
	at := d.rows
	if len(rows) > 0 {
		at.Select(d.at(rows), len(rows))
	}
	return keptSide{Row: at.Keep(len(rows), func(i int) string { return entryID(rows[i]) }), InText: d.inText, Scroll: d.scroll}
}

// resume reports whether the entry that was read is still listed.
func (d *side) resume(k keptSide, rows []entry) bool {
	d.rows.Return(k.Row, len(rows), func(i int) string { return entryID(rows[i]) })
	d.chosen, d.inText, d.scroll = k.Row.ID, k.InText, max(0, k.Scroll)
	return slices.ContainsFunc(rows, func(e entry) bool { return entryID(e) == k.Row.ID })
}

type keptDraft struct {
	Picked []string `json:"picked,omitempty"`
	Notes  string   `json:"notes,omitempty"`
}

type keptNote struct {
	Text  string `json:"text"`
	Caret int    `json:"caret"`
}

type keptDecisions struct {
	Side   keptSide             `json:"side"`
	View   string               `json:"view"`
	Stop   string               `json:"stop,omitempty"`
	Drafts map[string]keptDraft `json:"drafts,omitempty"`
	Note   *keptNote            `json:"note,omitempty"` // being typed for the chosen decision
}

func (p *Decisions) Keep(s page.Snapshot) any {
	rows := p.load(s)
	k := keptDecisions{Side: p.side.keep(rows), View: p.view, Stop: p.stop, Drafts: map[string]keptDraft{}}
	for id, d := range p.drafts {
		k.Drafts[id] = keptDraft{Picked: d.picked, Notes: d.notes}
	}
	if p.editing {
		k.Note = &keptNote{Text: p.editor.String(), Caret: p.editor.Cursor()}
		k.Drafts[p.noted.ID] = keptDraft{Picked: p.answerOf(p.noted).picked, Notes: p.editor.String()}
	}
	return k
}

func (p *Decisions) Resume(raw json.RawMessage, s page.Snapshot) {
	var k keptDecisions
	if !page.ReadKept(raw, &k) {
		return
	}
	for id, d := range k.Drafts {
		p.store(id, draft{picked: d.Picked, notes: d.Notes})
	}
	if slices.ContainsFunc(views, func(v struct{ id, label string }) bool { return v.id == k.View }) {
		p.view = k.View
	}
	rows := p.load(s)
	if !p.side.resume(k.Side, rows) {
		return
	}
	p.stop = k.Stop
	if e, ok := p.side.current(rows); ok && k.Note != nil {
		p.edit(e.rec)
		p.editor.Set(k.Note.Text)
		p.editor.SetCursor(k.Note.Caret)
	}
}

type keptMine struct {
	Side   keptSide `json:"side"`
	ByPane bool     `json:"byPane,omitempty"`
}

func (p *Mine) Keep(s page.Snapshot) any {
	return keptMine{Side: p.side.keep(p.load(s)), ByPane: p.byPane}
}

func (p *Mine) Resume(raw json.RawMessage, s page.Snapshot) {
	var k keptMine
	if !page.ReadKept(raw, &k) {
		return
	}
	p.byPane = k.ByPane
	p.side.resume(k.Side, p.load(s))
}

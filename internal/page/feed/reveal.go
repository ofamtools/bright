package feed

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
)

// reveal puts the cursor on the card of a pane, or on one turn of it. It leaves the views
// that hide the card, and keeps it listed outside the scope until the cursor goes elsewhere.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	pid := rec.ID
	if rec.Kind == "turn" {
		pid = rec.StringProp("paneId")
	}
	p.shown = rec.Ref()
	p.focusPane(pid, s)
	if rec.Kind != "turn" {
		return
	}
	if pid != "" {
		group, _ := p.paneTurns(rec, s)
		if i := slices.IndexFunc(group, func(t domain.Record) bool { return t.ID == rec.ID }); i >= 0 {
			p.paneTurnIdx[pid] = i
		}
	}
	p.show(rec, s)
}

// isShown is true for the turn that enter went to, and for the turns of such a pane.
func (p *Page) isShown(tr domain.Record) bool {
	switch p.shown.Kind {
	case "turn":
		return tr.ID == p.shown.ID
	case "pane":
		return tr.StringProp("paneId") == p.shown.ID
	}
	return false
}

package feed

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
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

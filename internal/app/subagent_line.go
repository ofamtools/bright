package app

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/subline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

func (u *uiState) subagentSlot() string {
	if !u.dotSubagentsEnabled() || u.dotStyle() == domain.DotStyleOff || u.dotExcludedKinds()["subagent"] {
		return subline.SlotOff
	}
	return subline.Slot(u.dotSetting(subline.SlotSetting))
}

// subagentsByPane is the index of the list as it is for this frame.
func (a *App) subagentsByPane() *subline.Index {
	if now := a.frameTime(); !a.frame.active() || !a.subs.Fresh(now) {
		a.subs.Take(now, a.subagentList())
	}
	return &a.subs
}

// lineSubagents are the subagents of a pane that have a mark, most urgent first.
func (a *App) lineSubagents(paneID string) []domain.Subagent {
	all := a.subagentsByPane().Of(paneID)
	if len(all) == 0 || a.paneIsGone(paneID) {
		return nil
	}
	return subline.Listed(all, func(id string) bool {
		p, ok := a.livePane(id)
		return ok && p.Alive
	})
}

// focusDots are what , and . step through on rec: its subagents when they have a line of their
// own, and then its linked records.
func (a *App) focusDots(rec domain.Record) []domain.DotSpec {
	links := a.dotsForRecord(rec)
	if paneID := a.subagentOwnerPaneID(rec); paneID != "" && subline.Lined(a.ui.subagentSlot()) {
		return append(subline.Specs(a.lineSubagents(paneID), subline.Glyph, subline.Color), links...)
	}
	return links
}

// focusedSubagent is the mark of rec that has the focus, if one has.
func (a *App) focusedSubagent(rec domain.Ref) domain.Ref {
	if dot, ok := a.dots.Focused(); ok && a.dots.Owner() == rec && dot.Kind == "subagent" {
		return dot.Ref
	}
	return domain.Ref{}
}

// SubagentsOf gives the view of the marks the subagents of a pane.
func (d pageSnapshot) SubagentsOf(rec domain.Record) []domain.Record {
	var out []domain.Record
	if paneID := d.app.subagentOwnerPaneID(rec); paneID != "" {
		for _, s := range d.app.lineSubagents(paneID) {
			out = append(out, subline.Record(s))
		}
	}
	return out
}

func (d pageSnapshot) HasSubagentLine(rec domain.Record) bool {
	slot := d.ui.subagentSlot()
	if !subline.Lined(slot) {
		return false
	}
	paneID := d.app.subagentOwnerPaneID(rec)
	return paneID != "" && (slot == subline.SlotBelow || len(d.app.lineSubagents(paneID)) > 0)
}

// SubagentStamp is the generation of the list where it decides which rows have the line.
func (d pageSnapshot) SubagentStamp() uint64 {
	if d.ui.subagentSlot() != subline.SlotAuto {
		return 0
	}
	return d.app.subagentsByPane().Version()
}

// ActiveSubagents returns active subagents whose parent pane is not gone and child pane is alive.
func (d pageSnapshot) ActiveSubagents() []domain.Subagent {
	all := d.app.subagentsByPane().Listed()
	out := make([]domain.Subagent, 0, len(all))
	for _, s := range all {
		if (s.State != "" && !s.State.Active()) || (s.PaneID != "" && d.app.paneIsGone(s.PaneID)) {
			continue
		}
		if s.ChildPaneID != "" {
			if p, ok := d.app.livePane(s.ChildPaneID); !ok || !p.Alive {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

func (d pageSnapshot) SubagentVersion() uint64 { return d.app.subagentsByPane().Version() }

func (d pageSnapshot) SubagentLine(rec domain.Record, pal render.Palette) (page.SubagentLine, bool) {
	if !d.HasSubagentLine(rec) {
		return page.SubagentLine{}, false
	}
	paneID := d.app.subagentOwnerPaneID(rec)
	subs := d.app.lineSubagents(paneID)
	if len(subs) == 0 {
		return page.SubagentLine{}, true
	}
	views := d.ui.nounVersion("view", "noun")
	marks := d.app.subagentsByPane().Marks(paneID, views, func(cache *view.Cache) []view.Mark {
		return cache.ForWithFallback(views, d, page.PaneRef(paneID), "subagents", "", subline.View, domain.Facts{}).Marks()
	})
	quiet := time.Duration(d.ui.settingInt(subline.QuietSetting, subline.DefaultQuietMinutes)) * time.Minute
	return subline.Line(marks, subs, subline.Look{Pane: paneID, Focused: d.app.focusedSubagent(rec.Ref()), Quiet: quiet, Now: d.now, Palette: pal}), true
}

// clickSubagentZone opens the subagent of a mark, or the pane of a count.
func (a *App) clickSubagentZone(z render.HitZone) bool {
	ref, ok := subline.Target(z)
	if !ok {
		return false
	}
	a.mouse.ResetClickTracking()
	if a.ui.hasOverlay() {
		a.over.dismissOverlayOnMouse()
	}
	a.ui.exitTransientModes()
	a.resetPrefixes()
	if err := a.openDotTarget(ref); err != nil {
		a.setStatus(err.Error(), true)
	}
	return true
}

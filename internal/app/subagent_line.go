package app

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/pill"
)

// The line of subagents below the name of a pane.
const (
	subagentSlotSetting         = "ui.subagent_slot"          // below, auto or strip
	subagentQuietSetting        = "ui.subagent_quiet_minutes" // 0: never dim
	defaultSubagentQuietMinutes = 10
	subagentView                = "pane.subagents" // which mark each state has
)

const (
	subagentSlotBelow = "below" // a line for every pane
	subagentSlotAuto  = "auto"  // a line for a pane that has subagents
	subagentSlotStrip = "strip" // no line: subagents are dots of the dot strip
	subagentSlotOff   = ""      // no subagents anywhere
)

func (u *uiState) subagentSlot() string {
	if !u.dotSubagentsEnabled() || u.dotStyle() == domain.DotStyleOff || u.dotExcludedKinds()["subagent"] {
		return subagentSlotOff
	}
	switch v := strings.TrimSpace(u.dotSetting(subagentSlotSetting)); v {
	case subagentSlotAuto, subagentSlotStrip:
		return v
	}
	return subagentSlotBelow
}

func subagentLineMode(slot string) bool { return slot == subagentSlotBelow || slot == subagentSlotAuto }

// subagentIndex is the list of subagents by pane, and what was made of it, so that a row costs
// one lookup while a frame is drawn.
type subagentIndex struct {
	at         time.Time // the frame that the list was read for
	list       []domain.Subagent
	byPane     map[string][]domain.Subagent
	generation uint64 // of the list

	marks      map[string][]view.Mark // by pane, as the view lists them
	marksAt    uint64
	marksViews int64
	views      view.Cache

	turns   map[string]string // the newest turn of each pane
	turnsAt int64
}

// take keeps list as the list of the frame at, and counts a new generation when it is another.
func (x *subagentIndex) take(at time.Time, list []domain.Subagent) {
	x.at = at
	if x.byPane != nil && slices.Equal(x.list, list) {
		return
	}
	x.list, x.byPane = list, map[string][]domain.Subagent{}
	x.generation++
	for _, s := range list {
		x.byPane[s.PaneID] = append(x.byPane[s.PaneID], s)
	}
}

// fresh reports whether the list was read for the frame at.
func (x *subagentIndex) fresh(at time.Time) bool { return x.byPane != nil && x.at.Equal(at) }

func (x *subagentIndex) listed() []domain.Subagent          { return x.list }
func (x *subagentIndex) of(paneID string) []domain.Subagent { return x.byPane[paneID] }
func (x *subagentIndex) empty() bool                        { return len(x.byPane) == 0 }
func (x *subagentIndex) version() uint64                    { return x.generation }

// newestTurn is the ID of the newest turn of a pane, from turns as they are at version.
func (x *subagentIndex) newestTurn(paneID string, version int64, turns func() []domain.Record) (string, bool) {
	if x.turns == nil || x.turnsAt != version {
		x.turns, x.turnsAt = map[string]string{}, version
		newest := map[string]domain.Record{}
		for _, tr := range turns() {
			pane := tr.StringProp("paneId")
			if had, ok := newest[pane]; !ok || tr.CreatedAt.After(had.CreatedAt) || tr.CreatedAt.Equal(had.CreatedAt) && tr.ID > had.ID {
				newest[pane] = tr
			}
		}
		for pane, tr := range newest {
			x.turns[pane] = tr.ID
		}
	}
	id, ok := x.turns[paneID]
	return id, ok
}

// marksOf are the marks of a pane as made by bind, kept until the list or the views change.
func (x *subagentIndex) marksOf(paneID string, views int64, bind func(*view.Cache) []view.Mark) []view.Mark {
	if x.marks == nil || x.marksAt != x.generation || x.marksViews != views {
		x.marks, x.marksAt, x.marksViews = map[string][]view.Mark{}, x.generation, views
	}
	marks, ok := x.marks[paneID]
	if !ok {
		marks = bind(&x.views)
		x.marks[paneID] = marks
	}
	return marks
}

// subagentsByPane is the index of the list as it is for this frame.
func (a *App) subagentsByPane() *subagentIndex {
	if now := a.frameTime(); !a.frame.active() || !a.subs.fresh(now) {
		a.subs.take(now, a.subagentList())
	}
	return &a.subs
}

// lineSubagents are the subagents of a pane that have a mark, most urgent first.
func (a *App) lineSubagents(paneID string) []domain.Subagent {
	all := a.subagentsByPane().of(paneID)
	if len(all) == 0 || a.paneIsGone(paneID) {
		return nil
	}
	out := make([]domain.Subagent, 0, len(all))
	for _, s := range all {
		// A child pane that just closed can still be in the list of the daemon.
		if s.ChildPaneID != "" && !s.State.Over() {
			if p, ok := a.livePane(s.ChildPaneID); !ok || !p.Alive {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// focusDots are what , and . step through on rec: its subagents when they have a line of their
// own, and then its linked records.
func (a *App) focusDots(rec domain.Record) []domain.DotSpec {
	links := a.dotsForRecord(rec)
	if !subagentLineMode(a.ui.subagentSlot()) {
		return links
	}
	paneID := a.subagentOwnerPaneID(rec)
	if paneID == "" {
		return links
	}
	var out []domain.DotSpec
	for _, s := range a.lineSubagents(paneID) {
		out = append(out, domain.DotSpec{
			Ref:    domain.Ref{Kind: "subagent", ID: s.ID},
			Kind:   "subagent",
			Glyph:  subagentDotGlyph,
			Color:  subagentDotColor,
			Status: string(cmp.Or(s.State, domain.SubagentRunning)),
			Label:  cmp.Or(strings.TrimSpace(s.Name), s.ID),
			Edge:   "subagent",
		})
	}
	return append(out, links...)
}

// SubagentsOf gives the view of the marks the subagents of a pane.
func (d pageSnapshot) SubagentsOf(rec domain.Record) []domain.Record {
	paneID := d.app.subagentOwnerPaneID(rec)
	if paneID == "" {
		return nil
	}
	var out []domain.Record
	for _, s := range d.app.lineSubagents(paneID) {
		sub := subagentRecord(s)
		sub.Props["state"] = string(cmp.Or(s.State, domain.SubagentRunning))
		sub.Props["since"], sub.Props["below"] = s.Since, s.Below
		out = append(out, sub)
	}
	return out
}

func (d pageSnapshot) HasSubagentLine(rec domain.Record) bool {
	slot := d.ui.subagentSlot()
	if !subagentLineMode(slot) {
		return false
	}
	paneID := d.app.subagentOwnerPaneID(rec)
	return paneID != "" && (slot == subagentSlotBelow || len(d.app.lineSubagents(paneID)) > 0)
}

// SubagentStamp is the generation of the list where it decides which rows have the line.
func (d pageSnapshot) SubagentStamp() uint64 {
	if d.ui.subagentSlot() != subagentSlotAuto {
		return 0
	}
	return d.app.subagentsByPane().version()
}

func (d pageSnapshot) SubagentLine(rec domain.Record, pal render.Palette) (page.SubagentLine, bool) {
	var line page.SubagentLine
	if !d.HasSubagentLine(rec) {
		return line, false
	}
	a := d.app
	paneID := a.subagentOwnerPaneID(rec)
	subs := a.lineSubagents(paneID)
	if len(subs) == 0 {
		return line, true
	}
	marks := a.subagentsByPane().marksOf(paneID, d.ui.nounVersion("view", "noun"), func(views *view.Cache) []view.Mark {
		pane := page.PaneRef(paneID)
		return views.ForWithFallback(d.ui.nounVersion("view", "noun"), d, pane, "subagents", "", subagentView, domain.Facts{}).Marks()
	})
	var focused domain.Ref
	if dot, ok := a.dots.Focused(); ok && a.dots.Owner() == rec.Ref() && dot.Kind == "subagent" {
		focused = dot.Ref
	}
	quiet := time.Duration(d.ui.settingInt(subagentQuietSetting, defaultSubagentQuietMinutes)) * time.Minute
	line.Marks.Marks = make([]pill.Mark, 0, len(marks))
	line.Marks.MoreHit = render.HitZone{Scope: "page", Kind: page.SubagentMoreHit, ID: paneID}
	for _, m := range marks {
		i := slices.IndexFunc(subs, func(s domain.Subagent) bool { return s.ID == m.Ref.ID })
		if i < 0 {
			continue
		}
		s := subs[i]
		glyph := pill.Mark{
			Key: s.ID, Glyph: m.Glyph, Color: view.Paint(pal, m.Color),
			Hit: render.HitZone{Scope: "page", Kind: page.SubagentHit, ID: m.Ref.String(), Index: len(line.Marks.Marks)},
		}
		if m.Fill {
			glyph.Color, glyph.Fill = pal.Bg, glyph.Color
		}
		working := s.State != domain.SubagentNeedsInput && !s.State.Over()
		glyph.Dim = working && quiet > 0 && !s.LastOutput.IsZero() && d.now.Sub(s.LastOutput) > quiet
		if m.Ref == focused {
			line.Marks.Focused, line.Marks.FocusIdx = true, len(line.Marks.Marks)
			line.Readout = subagentReadout(s, d.now)
		}
		line.Marks.Marks = append(line.Marks.Marks, glyph)
		line.Below += s.Below
		line.NeedsYou = line.NeedsYou || s.BelowNeedsInput > 0
	}
	return line, true
}

// subagentReadout is the name, state and runtime of a subagent.
func subagentReadout(s domain.Subagent, now time.Time) string {
	parts := []string{cmp.Or(strings.TrimSpace(s.Name), s.ID), strings.ReplaceAll(string(cmp.Or(s.State, domain.SubagentRunning)), "_", " ")}
	if started := s.StartedAt; !started.IsZero() && now.After(started) {
		parts = append(parts, now.Sub(started).Round(time.Second).String())
	}
	return strings.Join(parts, " · ")
}

// clickSubagentZone opens the subagent of a mark, or the pane of a count.
func (a *App) clickSubagentZone(z render.HitZone) bool {
	var ref domain.Ref
	switch z.Kind {
	case page.SubagentHit:
		_, id, _ := strings.Cut(z.ID, ":")
		ref = domain.Ref{Kind: "subagent", ID: id}
	case page.SubagentMoreHit:
		ref = domain.Ref{Kind: "pane", ID: z.ID}
	default:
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

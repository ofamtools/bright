package subline

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/pill"
)

// The settings of the line, and the view that says which mark each state has.
const (
	SlotSetting         = "ui.subagent_slot"          // below, auto or strip
	QuietSetting        = "ui.subagent_quiet_minutes" // 0: never dim
	DefaultQuietMinutes = 10
	View                = "pane.subagents"
)

const (
	SlotBelow = "below" // a line for every pane
	SlotAuto  = "auto"  // a line for a pane that has subagents
	SlotStrip = "strip" // no line: subagents are dots of the dot strip
	SlotOff   = ""      // no subagents anywhere
)

// The glyph and colour of a subagent as a dot.
const (
	Glyph = "◇"
	Color = "cyan"
)

// Slot is what the value of SlotSetting asks for.
func Slot(value string) string {
	switch v := strings.TrimSpace(value); v {
	case SlotAuto, SlotStrip:
		return v
	}
	return SlotBelow
}

// Lined reports whether subagents have the line in this slot.
func Lined(slot string) bool { return slot == SlotBelow || slot == SlotAuto }

// Listed are the subagents of a pane that have a mark. A child pane that just closed can still
// be in the list of the daemon; alive says whether it is there.
func Listed(all []domain.Subagent, alive func(paneID string) bool) []domain.Subagent {
	out := make([]domain.Subagent, 0, len(all))
	for _, s := range all {
		if s.ChildPaneID == "" || s.State.Over() || alive(s.ChildPaneID) {
			out = append(out, s)
		}
	}
	return out
}

func state(s domain.Subagent) string { return string(cmp.Or(s.State, domain.SubagentRunning)) }

func name(s domain.Subagent) string { return cmp.Or(strings.TrimSpace(s.Name), s.ID) }

// Record is a subagent as a record, as the dot strip and the view of the marks read it.
func Record(s domain.Subagent) domain.Record {
	props := map[string]any{
		"title":  cmp.Or(strings.TrimSpace(s.Name), s.ID),
		"status": "running",
		"state":  state(s), "since": s.Since, "below": s.Below,
		"paneId": s.PaneID,
		"source": s.Source,
		"icon":   Glyph,
		"color":  Color,
	}
	if s.ChildPaneID != "" {
		props["childPaneId"] = s.ChildPaneID
	}
	if s.TranscriptPath != "" {
		props["transcriptPath"] = s.TranscriptPath
	}
	return domain.Record{
		Kind:      "subagent",
		ID:        s.ID,
		CreatedAt: s.StartedAt,
		UpdatedAt: s.StartedAt,
		Props:     props,
	}
}

// Specs are the subagents as , and . step through them.
func Specs(subs []domain.Subagent, glyph, color string) []domain.DotSpec {
	out := make([]domain.DotSpec, 0, len(subs))
	for _, s := range subs {
		out = append(out, domain.DotSpec{Ref: domain.Ref{Kind: "subagent", ID: s.ID}, Kind: "subagent", Glyph: glyph, Color: color, Status: state(s), Label: name(s), Edge: "subagent"})
	}
	return out
}

// Links are subagents as dots of the dot strip.
func Links(subs []domain.Subagent, glyph, color string) []view.Link {
	if len(subs) == 0 {
		return nil
	}
	out := make([]view.Link, 0, len(subs))
	for _, s := range subs {
		spec := domain.DotSpec{Ref: domain.Ref{Kind: "subagent", ID: s.ID}, Kind: "subagent", Glyph: glyph, Color: color, Status: "running", Label: name(s), Edge: "subagent"}
		out = append(out, view.Link{Spec: spec, Record: Record(s), Live: true})
	}
	return out
}

// Look is what the marks of one pane are drawn with.
type Look struct {
	Pane    string
	Focused domain.Ref // the mark that has the focus, if any
	Quiet   time.Duration
	Now     time.Time
	Palette render.Palette
}

// Line is the line of the marks of subs.
func Line(marks []view.Mark, subs []domain.Subagent, l Look) page.SubagentLine {
	var line page.SubagentLine
	line.Marks.Marks = make([]pill.Mark, 0, len(marks))
	line.Marks.MoreHit = render.HitZone{Scope: "page", Kind: page.SubagentMoreHit, ID: l.Pane}
	for _, m := range marks {
		i := slices.IndexFunc(subs, func(s domain.Subagent) bool { return s.ID == m.Ref.ID })
		if i < 0 {
			continue
		}
		s := subs[i]
		mark := pill.Mark{
			Key: s.ID, Glyph: m.Glyph, Color: paint(l.Palette, m.Color),
			Hit: render.HitZone{Scope: "page", Kind: page.SubagentHit, ID: m.Ref.String(), Index: len(line.Marks.Marks)},
		}
		if m.Fill {
			mark.Color, mark.Fill = l.Palette.Bg, mark.Color
		}
		working := s.State != domain.SubagentNeedsInput && !s.State.Over()
		mark.Dim = working && l.Quiet > 0 && !s.LastOutput.IsZero() && l.Now.Sub(s.LastOutput) > l.Quiet
		if m.Ref == l.Focused {
			line.Marks.Focused, line.Marks.FocusIdx = true, len(line.Marks.Marks)
			line.Readout = readout(s, l.Now)
		}
		line.Marks.Marks = append(line.Marks.Marks, mark)
		line.Below += s.Below
		line.NeedsYou = line.NeedsYou || s.BelowNeedsInput > 0
	}
	return line
}

func paint(pal render.Palette, color string) vt.Color { return view.Paint(pal, color) }

// readout is the name, state and runtime of a subagent.
func readout(s domain.Subagent, now time.Time) string {
	parts := []string{name(s), strings.ReplaceAll(state(s), "_", " ")}
	if started := s.StartedAt; !started.IsZero() && now.After(started) {
		parts = append(parts, now.Sub(started).Round(time.Second).String())
	}
	return strings.Join(parts, " · ")
}

// Target is what a click on a mark, or on the count behind the marks, opens.
func Target(z render.HitZone) (domain.Ref, bool) {
	switch z.Kind {
	case page.SubagentHit:
		_, id, _ := strings.Cut(z.ID, ":")
		return domain.Ref{Kind: "subagent", ID: id}, true
	case page.SubagentMoreHit:
		return domain.Ref{Kind: "pane", ID: z.ID}, true
	}
	return domain.Ref{}, false
}

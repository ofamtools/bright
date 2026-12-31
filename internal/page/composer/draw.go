package composer

import (
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	ocomposer "ofam.dev/o-tui/composer"
)

// ExpandMode controls when the composer expands beyond 1 compact line.
const (
	ExpandInsert = ocomposer.ExpandInsert // stay 1 line in normal mode; expand only while Typing (insert mode) (default)
	ExpandFocus  = ocomposer.ExpandFocus  // stay 1 line when unfocused; expand when focused (normal or insert)
	ExpandAlways = ocomposer.ExpandAlways // expand whenever content spans multiple lines (still 1 line if single-line/empty)
)

// Info supplies the display labels and mode flags for drawing the composer box.
type Info struct {
	Typing       bool
	Focused      bool          // normal-mode focus (used by ExpandFocus)
	Compact      bool          // keep to 1 line of text while a reply box is open
	ExpandMode   string        // "insert" (default), "focus", or "always"
	Snapshot     page.Snapshot // optional; reads ui.multiline_compact_fields (default true)
	TaskLabel    string
	TargetLabel  string
	ProfileLabel string
	ProjectLabel string
	CwdLabel     string
}

func flagEnabled(snap page.Snapshot, setting string) bool {
	if snap == nil {
		return true
	}
	return snap.Flag(setting, true)
}

func (b *Box) toOInfo(info Info, pal render.Palette) ocomposer.Info {
	tgt, tgtCol := "New pane", pal.Cyan
	if target := b.Target(); target != "" {
		lbl := strings.TrimSpace(info.TargetLabel)
		if lbl == "" {
			lbl = target
		}
		tgt = "↩ " + render.Truncate(lbl, 14)
		tgtCol = pal.Emerald
	}
	return ocomposer.Info{
		Typing:               info.Typing,
		Focused:              info.Focused,
		Compact:              info.Compact,
		ExpandMode:           info.ExpandMode,
		DisableCompactFields: !flagEnabled(info.Snapshot, "ui.multiline_compact_fields"),
		DisableVisualLines:   !flagEnabled(info.Snapshot, "ui.readline_visual_lines"),
		Pills:                PillsFor(info.Snapshot),
		Placeholder: "compose prompt (auto-includes task & subtasks) — " + page.JoinHints(
			page.Hint("insert", "i"),
			page.Hint("sends", "enter"),
		),
		FooterPills: []ocomposer.FooterPill{
			{Prefix: "K Task ", Value: info.TaskLabel, Fallback: "none", Limit: 16, Color: pal.Amber},
			{Prefix: "t p Target ", Value: tgt, Fallback: "New pane", Color: tgtCol},
			{Prefix: "m Profile ", Value: info.ProfileLabel, Fallback: "default", Limit: 16, Color: pal.Violet},
			{Prefix: "t @ Project ", Value: info.ProjectLabel, Fallback: "auto", Limit: 16, Color: pal.Blue},
			{Prefix: "t w Dir ", Value: info.CwdLabel, Fallback: "auto", Limit: 18, Color: pal.Teal},
		},
	}
}

// Height is the box height in terminal rows for contentW columns.
func (b *Box) Height(contentW int, compact bool) int {
	return b.core.Height(contentW, compact)
}

// HeightFor is the box height in terminal rows for contentW columns under info's expansion rules.
func (b *Box) HeightFor(contentW int, info Info) int {
	return b.core.HeightFor(contentW, b.toOInfo(info, render.Palette{}))
}

// Draw paints the composer at the top of c.Area and returns the rows it used.
func (b *Box) Draw(c page.Canvas, info Info) int {
	if c.Screen == nil {
		return 0
	}
	return b.core.Draw(c.Screen.Core(), c.Area, c.Palette, b.toOInfo(info, c.Palette))
}

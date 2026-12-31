package agents

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	settingNoiseFreeInputRows = "ui.pane_noise_free_input_rows"
	defaultNoiseFreeInputRows = 8
)

// noiseFreeParts divides a clean pane into the chat, its foot line included, and the rows below
// it that show where the owner types. Those rows are there only while the pane is attached.
func noiseFreeParts(inner render.Rect, pane page.Pane, s page.Snapshot) (chat, input render.Rect) {
	if !pane.Attached || s == nil {
		return inner, render.Rect{}
	}
	rows := defaultNoiseFreeInputRows
	if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: settingNoiseFreeInputRows}); ok {
		rows = rec.IntProp("value")
	}
	if rows = min(rows, inner.H/2); rows <= 0 {
		return inner, render.Rect{}
	}
	chat, input = inner, inner
	chat.H -= rows
	input.Y, input.H = inner.Y+chat.H, rows
	return chat, input
}

// drawNoiseFree draws a pane without its noise. Attached, it stays clean: the chat goes on, and
// below it is the part of the terminal with the input box. The terminal keeps the size of the
// whole pane, so that its program does not draw itself again for a few rows.
func (p *Page) drawNoiseFree(c page.Canvas, inner render.Rect, pane page.Pane, paneIdx int, focused bool, s page.Snapshot) {
	chat, input := noiseFreeParts(inner, pane, s)
	p.drawNoiseFreePane(c, chat, pane, paneIdx, focused, s)
	if input.H > 0 {
		c.Terminal(page.Terminal{Pane: pane.Record.ID, Area: inner, Window: input, Focused: focused})
	}
}

const (
	defaultAgentsDockScopeKey = "alt+d"
	defaultSettingsKey        = "g ,"
)

func noiseFreeShortHints(s page.Snapshot) string {
	return page.JoinHints(
		page.Hint("attach", "enter"),
		page.Hint("terminal", page.CommandKey(s, "agents", "toggle_noise_free", 0, "N")),
		page.Hint("scroll",
			page.CommandKey(s, "agents", "noise_free_scroll_down", 0, "J"),
			page.CommandKey(s, "agents", "noise_free_scroll_up", 0, "K"),
		),
		page.Hint("settings", page.ActionKey(s, "ui.contextual_settings", defaultSettingsKey)),
	)
}

// noiseFreeHint is the foot line of a clean pane.
func noiseFreeHint(pane page.Pane, focused bool, pal render.Palette, s page.Snapshot) (text string, fg vt.Color) {
	if pane.Attached {
		rec, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.MuxLeaderSetting})
		leader := cmp.Or(strings.TrimSpace(rec.StringProp("value")), domain.DefaultMuxLeader)
		return "LIVE · your keys go to the agent · wheel scrolls the chat · " + leader + " d detach", pal.Amber
	}
	fg = pal.Muted
	if focused {
		fg = pal.TextDim
	}
	return noiseFreeShortHints(s) + " (prompts/responses/artifacts/tools/thinking)", fg
}

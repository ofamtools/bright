package bypane

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/panestage"
)

// TalkZoom toggles full-height zoom for the By pane Conversation section.
func TalkZoom() page.Command { return page.Command{Name: "talk_zoom"} }

func (p *Page) hasTurns() bool {
	return p.det.known() && (len(p.shown()) > 0 || len(p.det.said()) > 0)
}

func overviewLimit(lay layout) int {
	if lay.termOpen {
		return lay.termY - 1
	}
	return lay.footY - 1
}

// talkHidden reports whether the selected pane has conversation turns that cannot show any
// body lines in the current Overview layout (for example on a short phone viewport).
func (p *Page) talkHidden(lay layout) bool {
	if !p.convoZoomAllowed || !lay.ok || !p.hasTurns() || p.talkZoom || lay.termFull || p.stacked() {
		return false
	}
	if p.nestedOn && p.activeStageTab() != tabOverview {
		return false
	}
	limit := overviewLimit(lay)
	return lay.talkRows <= 0 || lay.talkY+headingH >= limit
}

func (p *Page) toggleTalkZoom() []page.Effect {
	if !p.convoZoomAllowed {
		return []page.Effect{page.Status{Text: "Conversation zoom is disabled (setting: ui.by_pane_convo_zoom)"}}
	}
	if !p.det.known() {
		return []page.Effect{page.Status{Text: "Select a pane first", IsErr: true}}
	}
	if !p.talkZoom && !p.hasTurns() {
		return []page.Effect{page.Status{Text: "This pane has no conversation yet", IsErr: true}}
	}
	p.talkZoom = !p.talkZoom
	if !p.talkZoom {
		return []page.Effect{page.Status{Text: "Conversation restored"}}
	}
	if p.nestedOn && p.activeStageTab() != tabOverview {
		if !p.shell.SetTab(tabOverview) {
			p.talkZoom = false
			return []page.Effect{page.Status{Text: "Overview tab is unavailable for this pane", IsErr: true}}
		}
	}
	if p.drawerZoom {
		p.drawerZoom = false
	}
	if p.drawerOpen && p.lastH-4 < minDrawerRows+minContentRows {
		p.drawerOpen = false
	}
	p.side, p.stop = sideContent, stopTalk
	if p.nestedOn {
		p.shell.SetFocus(panestage.FocusStage)
	}
	return []page.Effect{page.Status{Text: "Conversation zoomed"}}
}

package dashboard

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-edit/textedit"
)

var dashboardBuiltinPages = slices.Concat(domain.MainPages(), domain.MorePages())

func (p *Page) activeEditor() *textedit.Buffer {
	if p.composerEditing {
		if p.composer == nil {
			p.composer = textedit.New("")
		}
		return p.composer
	}
	return p.edit
}

func (p *Page) enterComposer() []page.Effect {
	if !p.view.ShowComposer {
		return nil
	}
	p.closeExpandedCard()
	p.edit, p.view.DraftIn = nil, ""
	if p.composer == nil {
		p.composer = textedit.New("")
	}
	p.wheeling, p.frameCard, p.view.Inspect = false, false, 0
	p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer = false, false, false, true
	p.composerEditing = true
	return []page.Effect{page.Mode{Insert: true}}
}

func (p *Page) syncComposerRoute(s page.Snapshot) domain.OmniRoute {
	text := ""
	if p.composer != nil {
		text = p.composer.String()
	}
	if p.routeCacheValid && p.routeCacheText == text && p.routeCacheBoard == p.view.Board {
		p.view.ComposerRoute = p.routeCache.SummaryBadge
		p.view.ComposerTone = p.routeCache.SummaryTone
		return p.routeCache
	}
	var programs []domain.TagProgram
	if p.view.Board != nil {
		programs = p.view.Board.TagPrograms
	}
	var schemas []domain.NounSchema
	if s != nil && strings.Contains(strings.ToLower(text), "new") {
		schemas = s.Schemas()
	}
	route := domain.ParseOmniPrompt(text, programs, dashboardBuiltinPages, schemas)
	if route.Kind == domain.OmniRouteReply && route.TargetPane != "" && s != nil {
		if label := resolveDashboardReplyTitle(s, route.TargetPane); label != "" {
			route.SummaryBadge = "↩ Reply → " + label
			if route.ProfileTag != "" {
				route.SummaryBadge += " · #" + route.ProfileTag
			}
		}
	}
	if route.ProfileTag != "" && route.ProfileID != "" && s != nil {
		if label := resolveDashboardProfileTitle(s, route.ProfileID); label != "" {
			token := " · #" + route.ProfileTag
			route.SummaryBadge = strings.Replace(route.SummaryBadge, token, token+" ("+label+")", 1)
		}
	}
	p.routeCacheValid = true
	p.routeCacheText = text
	p.routeCacheBoard = p.view.Board
	p.routeCache = route
	p.view.ComposerRoute = route.SummaryBadge
	p.view.ComposerTone = route.SummaryTone
	return route
}

func resolveDashboardProfileTitle(s page.Snapshot, profileID string) string {
	if s == nil || profileID == "" {
		return ""
	}
	for rec := range s.Records("profile") {
		if rec.ID == profileID {
			if title := strings.TrimSpace(rec.Title()); title != "" && title != profileID {
				return title
			}
			return ""
		}
	}
	return ""
}

func resolveDashboardReplyTitle(s page.Snapshot, target string) string {
	if title := strings.TrimSpace(s.PaneTitle(target)); title != "" && title != target {
		return title
	}
	low := strings.ToLower(strings.TrimSpace(target))
	if low == "" {
		return ""
	}
	for pane := range s.LivePanes() {
		if strings.EqualFold(pane.ID, low) || strings.HasPrefix(strings.ToLower(pane.Title()), low) {
			if title := strings.TrimSpace(pane.Title()); title != "" {
				return title
			}
			return pane.ID
		}
	}
	return ""
}

func (p *Page) submitComposer(s page.Snapshot) []page.Effect {
	text := ""
	if p.composer != nil {
		text = strings.TrimSpace(p.composer.String())
	}
	p.composerEditing = false
	out := []page.Effect{page.Mode{Insert: false}}
	if text == "" {
		return out
	}
	p.composer.Set("")
	p.syncComposerRoute(s)
	return append(out, page.Run{
		Action: "ui.dashboard.omni_submit",
		Args:   map[string]any{"text": text},
	})
}

func (p *Page) composerAbout(s page.Snapshot) *page.About {
	route := p.syncComposerRoute(s)
	facts := [][2]string{
		{"Route", route.SummaryBadge},
		{"Tags", "#ask #ask:medium #agent #re:<agent> #task #queue:ready #queue:idle #handoff"},
		{"Commands", "/tasks /profiles /usage /unread /new <noun> /config /queues /panes /ci /housekeeping"},
	}
	if route.ProfileID != "" {
		facts = append(facts, [2]string{"Profile", route.ProfileID})
	}
	return &page.About{
		Title: "One-Prompt Omni-Composer",
		Line:  route.SummaryBadge,
		Color: route.SummaryTone,
		Facts: facts,
	}
}

package dashboard

import (
	"slices"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/codeform"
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

func (p *Page) codedFormActive() bool {
	return p.composerEditing && p.view.ShowComposer && p.view.CodedFormsEnabled && p.codedSession != nil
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

func (p *Page) codedMatchWeights(s page.Snapshot) codeform.MatchWeights {
	w := codeform.DefaultMatchWeights()
	if s != nil {
		w.MinMargin = number(s, domain.CodedFormsMatchMarginSetting, w.MinMargin, 1, 500)
	}
	return w
}

func (p *Page) boardCodedForms() []codeform.Spec {
	if p.view.Board == nil || !p.view.CodedFormsEnabled {
		return nil
	}
	return p.view.Board.CodedForms
}

func (p *Page) syncComposerRoute(s page.Snapshot) domain.OmniRoute {
	text := ""
	if p.composer != nil {
		text = p.composer.String()
	}
	if p.routeCacheValid && p.routeCacheText == text && p.routeCacheBoard == p.view.Board {
		p.view.ComposerRoute = p.routeCache.SummaryBadge
		p.view.ComposerTone = p.routeCache.SummaryTone
		p.view.CodedSession = p.codedSession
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
	forms := p.boardCodedForms()
	weights := p.codedMatchWeights(s)
	route := domain.ParseOmniPromptWithForms(text, programs, dashboardBuiltinPages, schemas, forms, weights)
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

	p.syncCodedSession(text, forms, weights)
	p.routeCacheValid = true
	p.routeCacheText = text
	p.routeCacheBoard = p.view.Board
	p.routeCache = route
	p.view.ComposerRoute = route.SummaryBadge
	p.view.ComposerTone = route.SummaryTone
	p.view.CodedSession = p.codedSession
	return route
}

func (p *Page) syncCodedSession(text string, forms []codeform.Spec, weights codeform.MatchWeights) {
	if !p.view.CodedFormsEnabled || len(forms) == 0 {
		p.codedSession, p.codedFormID, p.codedPrefix = nil, "", ""
		return
	}
	cmd := domain.ParseCodedFormCommand(text, forms, weights)
	if !cmd.Active {
		p.codedSession, p.codedFormID, p.codedPrefix = nil, "", ""
		return
	}
	mode := codeform.SessionUse
	if cmd.EditMode {
		mode = codeform.SessionEdit
	}
	if p.codedSession == nil || p.codedFormID != cmd.FormID {
		p.codedSession = codeform.NewSession(cmd.Form, mode)
		p.codedFormID = cmd.FormID
	} else {
		p.codedSession.SetSpec(cmd.Form)
	}
	p.codedPrefix = cmd.Prefix
	if p.codedSession.Mode() == codeform.SessionUse {
		p.codedSession.SetInput(cmd.Input)
	}
}

func (p *Page) codedFormType(r rune, s page.Snapshot) []page.Effect {
	if !p.codedFormActive() || p.codedSession.Mode() != codeform.SessionEdit {
		return nil
	}
	changed := p.codedSession.TypeRune(r)
	if !changed {
		if msg := p.codedSession.Notice(); msg != "" {
			return []page.Effect{page.Status{Text: msg, IsErr: true}}
		}
		return nil
	}
	return p.persistCodedFormSpec(s)
}

func (p *Page) codedFormEditOp(op string, s page.Snapshot) (handled bool, effects []page.Effect) {
	if !p.codedFormActive() || p.codedSession.Mode() != codeform.SessionEdit {
		return false, nil
	}
	switch op {
	case "left":
		p.codedSession.MoveFocus(-1, 0)
		return true, nil
	case "right":
		p.codedSession.MoveFocus(1, 0)
		return true, nil
	case "up", "previous":
		p.codedSession.MoveFocus(0, -1)
		return true, nil
	case "down", "next":
		p.codedSession.MoveFocus(0, 1)
		return true, nil
	case "backspace":
		p.codedSession.Backspace()
		return true, nil
	}
	return false, nil
}

func (p *Page) codedFormClick(in page.Click, s page.Snapshot) []page.Effect {
	if !p.codedFormActive() {
		return nil
	}
	switch in.Kind {
	case codeform.HitKindMode:
		p.codedSession.ToggleMode()
		return nil
	case codeform.HitKindOption:
		if p.codedSession.ClickOption(in.ID) && p.codedSession.Mode() == codeform.SessionUse {
			p.syncComposerTextFromCodedSession(s)
		}
		return nil
	case codeform.HitKindPrefix:
		runes := []rune(in.ID)
		if len(runes) == 0 {
			return nil
		}
		if p.codedSession.Mode() == codeform.SessionEdit {
			if p.codedSession.TogglePrefixLeader(runes[0]) {
				return p.persistCodedFormSpec(s)
			}
			return nil
		}
		p.codedSession.TypeRune(runes[0])
		p.syncComposerTextFromCodedSession(s)
		return nil
	}
	return nil
}

func (p *Page) syncComposerTextFromCodedSession(s page.Snapshot) {
	if p.composer == nil || p.codedSession == nil {
		return
	}
	prefix := strings.TrimSpace(p.codedPrefix)
	if prefix == "" {
		prefix = "#config"
	}
	codeStr := p.codedSession.Input()
	if codeStr != "" {
		p.composer.Set(prefix + " " + codeStr)
	} else {
		p.composer.Set(prefix + " ")
	}
	p.routeCacheValid = false
	p.syncComposerRoute(s)
}

func (p *Page) persistCodedFormSpec(s page.Snapshot) []page.Effect {
	if p.codedSession == nil || p.codedFormID == "" {
		return nil
	}
	p.routeCacheValid = false
	spec := p.codedSession.Spec()
	props := domain.CodedFormRecordProps(spec)
	out := []page.Effect{
		page.Patch{
			Ref:    domain.Ref{Kind: domain.CodedFormKind, ID: p.codedFormID},
			Props:  props,
			Status: true,
		},
	}
	if msg := p.codedSession.Notice(); msg != "" {
		out = append(out, page.Status{Text: msg})
	}
	p.syncComposerRoute(s)
	return out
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
		title := strings.TrimSpace(pane.Title())
		if strings.EqualFold(pane.ID, low) ||
			strings.EqualFold(dashboardPaneSlug(title), low) ||
			strings.HasPrefix(strings.ToLower(title), low) {
			if title != "" {
				return title
			}
			return pane.ID
		}
	}
	return ""
}

func dashboardPaneSlug(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func (p *Page) submitComposer(s page.Snapshot) []page.Effect {
	if p.codedFormActive() && p.codedSession.Mode() == codeform.SessionEdit {
		p.codedSession.SetMode(codeform.SessionUse)
		return []page.Effect{page.Status{Text: "Code bindings active — type codes or press Enter to apply"}}
	}
	text := ""
	if p.composer != nil {
		text = strings.TrimSpace(p.composer.String())
	}
	p.composerEditing = false
	p.codedSession, p.codedFormID, p.codedPrefix = nil, "", ""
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
		{"Tags", "#config #edit #ask #ask:medium #agent #re:<name> #task #queue:ready #handoff"},
		{"Commands", "/tasks /profiles /usage /unread /new <noun> /config /queues /panes /ci /housekeeping"},
	}
	if route.ProfileID != "" {
		facts = append(facts, [2]string{"Profile", route.ProfileID})
	}
	if route.CodedFormID != "" {
		facts = append(facts, [2]string{"Coded Form", route.CodedFormTitle})
	}
	return &page.About{
		Title: "One-Prompt Omni-Composer",
		Line:  route.SummaryBadge,
		Color: route.SummaryTone,
		Facts: facts,
	}
}

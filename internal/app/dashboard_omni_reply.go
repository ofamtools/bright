package app

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

type omniReplyPane struct {
	id      string
	title   string
	slug    string
	harness string
	model   string
	alive   bool
	replyAt time.Time
}

func omniPaneSlug(s string) string {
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

// rankedReplyPanes collects live and recent non-archived panes ordered strictly from
// most recently replied to oldest (newest turn UpdatedAt/CreatedAt first, falling back
// to pane LastOutput/UpdatedAt/CreatedAt when no turn exists).
func (a *App) rankedReplyPanes() []omniReplyPane {
	latestTurn := make(map[string]time.Time)
	noteTurn := func(tr domain.Record) {
		if tr.BoolProp("archived") {
			return
		}
		pid := strings.TrimSpace(tr.StringProp("paneId"))
		if pid == "" {
			return
		}
		ts := tr.UpdatedAt
		if tr.CreatedAt.After(ts) {
			ts = tr.CreatedAt
		}
		for _, prop := range []string{"respondedAt", "finishedAt"} {
			if raw := strings.TrimSpace(tr.StringProp(prop)); raw != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil && parsed.After(ts) {
					ts = parsed
				}
			}
		}
		if ts.After(latestTurn[pid]) {
			latestTurn[pid] = ts
		}
	}
	for _, tr := range a.lib.latestRecords("turn", 500) {
		noteTurn(tr)
	}
	for _, tr := range a.ui.listOf("turn") {
		noteTurn(tr)
	}

	byID := make(map[string]*omniReplyPane)
	upsert := func(id, title, harness, model string, alive bool, fallbackAt time.Time) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		cur, ok := byID[id]
		if !ok {
			cur = &omniReplyPane{id: id}
			byID[id] = cur
		}
		if title != "" && (cur.title == "" || cur.title == id) {
			cur.title = title
		}
		if harness != "" && cur.harness == "" {
			cur.harness = harness
		}
		if model != "" && cur.model == "" {
			cur.model = model
		}
		if alive {
			cur.alive = true
		}
		if fallbackAt.After(cur.replyAt) {
			cur.replyAt = fallbackAt
		}
	}

	if a.mux != nil {
		for _, lp := range a.mux.List() {
			ts := lp.LastOutput
			if lp.StartedAt.After(ts) {
				ts = lp.StartedAt
			}
			upsert(lp.ID, lp.Title, lp.Harness, lp.Model, lp.Alive, ts)
		}
	}
	notePane := func(rec domain.Record) {
		if rec.BoolProp("archived") {
			return
		}
		ts := rec.UpdatedAt
		if rec.CreatedAt.After(ts) {
			ts = rec.CreatedAt
		}
		upsert(rec.ID, rec.Title(), rec.StringProp("harness"), rec.StringProp("model"), false, ts)
	}
	for _, rec := range a.lib.latestRecords("pane", 200) {
		notePane(rec)
	}
	for _, rec := range a.ui.listOf("pane") {
		notePane(rec)
	}

	out := make([]omniReplyPane, 0, len(byID))
	for id, p := range byID {
		if turnTS := latestTurn[id]; !turnTS.IsZero() {
			p.replyAt = turnTS
		}
		if p.title == "" {
			p.title = p.id
		}
		p.slug = omniPaneSlug(p.title)
		out = append(out, *p)
	}

	slices.SortStableFunc(out, func(x, y omniReplyPane) int {
		if !x.replyAt.Equal(y.replyAt) {
			if x.replyAt.After(y.replyAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(x.id, y.id)
	})
	return out
}

// omniReplyPaneCandidates builds #re:<agent> autocomplete completions preserving strict
// most-recently-replied-to-oldest order, displaying human-readable pane titles (never raw
// pane IDs as the primary label) and filtering on pane title/name, slug, harness, and model.
func (a *App) omniReplyPaneCandidates(query string) []prefixItem {
	panes := a.rankedReplyPanes()
	if len(panes) == 0 {
		return nil
	}
	q := strings.TrimSpace(query)
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), q)
	qLow := strings.ToLower(q)
	now := a.frameTime()
	if now.IsZero() {
		now = time.Now()
	}

	// Detect duplicate slugs so unique titles insert clean `#re:<slug>` tokens while colliding
	// titles disambiguate cleanly without forcing raw IDs onto unique panes.
	slugCounts := make(map[string]int, len(panes))
	for _, p := range panes {
		if p.slug != "" {
			slugCounts[p.slug]++
		}
	}

	items := make([]prefixItem, 0, min(len(panes), 30))
	for _, p := range panes {
		if !matcher.IsEmpty() {
			hay := p.title + " " + p.slug + " " + p.harness + " " + p.model + " " + p.id
			_, ok := matcher.MatchFields(p.title, p.slug, hay)
			if !ok && len([]rune(qLow)) >= 2 {
				ok = replyHasAllLetters(qLow, strings.ToLower(p.title+" "+p.slug))
			}
			if !ok {
				continue
			}
		}
		insertTarget := p.slug
		if insertTarget == "" || slugCounts[insertTarget] > 1 {
			insertTarget = p.id
		}
		displayTitle := cmp.Or(strings.TrimSpace(p.title), p.id)
		var detailParts []string
		if p.model != "" {
			detailParts = append(detailParts, p.model)
		}
		if !p.replyAt.IsZero() {
			if age := domain.Since(p.replyAt, now); age != "" {
				detailParts = append(detailParts, age)
			}
		}
		if slugCounts[p.slug] > 1 || displayTitle == p.id {
			detailParts = append(detailParts, p.id)
		}
		color := "cyan"
		if p.alive {
			color = "emerald"
		}
		items = append(items, prefixItem{
			label:  displayTitle,
			insert: domain.ReplyTagPrefix + insertTarget,
			badge:  cmp.Or(p.harness, "agent"),
			detail: truncateTitle(strings.Join(detailParts, " · "), 58),
			color:  color,
		})
		if len(items) >= 30 {
			break
		}
	}
	return items
}

func replyHasAllLetters(needle, hay string) bool {
	counts := make(map[rune]int, len(hay))
	for _, r := range hay {
		counts[r]++
	}
	for _, r := range needle {
		if unicode.IsSpace(r) {
			continue
		}
		if counts[r] <= 0 {
			return false
		}
		counts[r]--
	}
	return true
}

func (a *App) resolveOmniReplyPane(target string) (omniReplyPane, bool) {
	q := strings.TrimSpace(target)
	if q == "" {
		return omniReplyPane{}, false
	}
	low := strings.ToLower(q)
	panes := a.rankedReplyPanes()
	for _, p := range panes {
		if strings.EqualFold(p.id, low) {
			return p, true
		}
	}
	for _, p := range panes {
		if p.slug != "" && strings.EqualFold(p.slug, low) {
			return p, true
		}
	}
	for _, p := range panes {
		if strings.HasPrefix(strings.ToLower(p.title), low) || strings.HasPrefix(strings.ToLower(p.id), low) {
			return p, true
		}
	}
	for _, p := range panes {
		if strings.Contains(strings.ToLower(p.title), low) {
			return p, true
		}
	}
	return omniReplyPane{}, false
}

func (a *App) executeOmniReply(route domain.OmniRoute) dispatch.Result {
	body := strings.TrimSpace(route.CleanText)
	pane, found := a.resolveOmniReplyPane(route.TargetPane)
	paneID := route.TargetPane
	paneLabel := route.TargetPane
	if found {
		paneID = pane.id
		paneLabel = cmp.Or(pane.title, pane.id)
	}
	if body == "" {
		msg := "Type a reply message after #re:" + paneID
		a.ui.setStatus(msg, true)
		return dispatch.Result{Message: msg}
	}
	ctx := a.omniUserCtx()
	act, args := a.replyAction(domain.Ref{Kind: "pane", ID: paneID}, body)
	if act == "pane.spawn" && route.ProfileID != "" {
		args["profileId"] = route.ProfileID
	}
	res, err := a.execute(ctx, act, args)
	out := a.finishOmniWrite(res, err, "Replied to "+paneLabel)
	if err == nil {
		pid, turnID := replyResultPaneAndTurn(act, args, res)
		a.advancePaneCardsToLatestTurn(cmp.Or(pid, paneID), turnID)
	}
	return out
}

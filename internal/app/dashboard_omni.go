package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/store"
)

func (a *App) dashboardOmniPrograms() []domain.TagProgram {
	recs := a.lib.latestRecords("tag", 200)
	out := make([]domain.TagProgram, 0, len(recs))
	for _, rec := range recs {
		if rec.BoolProp("archived") {
			continue
		}
		if tp := rec.TagProgram(); tp.Name() != "" {
			out = append(out, tp)
		}
	}
	return out
}

func (a *App) dashboardOmniPages() []domain.BuiltinPage {
	base := slices.Concat(domain.MainPages(), domain.MorePages())
	for _, rec := range a.lib.customPagesList() {
		if rec.BoolProp("archived") {
			continue
		}
		base = append(base, domain.BuiltinPage{
			ID:    "page:" + rec.ID,
			Token: rec.ID,
			Title: cmp.Or(rec.Title(), rec.ID),
			Icon:  "▤",
			Color: "violet",
		})
	}
	return base
}

func (a *App) executeDashboardOmni(text string) dispatch.Result {
	programs := a.dashboardOmniPrograms()
	pages := a.dashboardOmniPages()
	nouns := a.ui.nounSchemas()
	route := domain.ParseOmniPrompt(text, programs, pages, nouns)

	switch route.Kind {
	case domain.OmniRouteEmpty:
		return dispatch.Result{}
	case domain.OmniRouteSlash:
		return a.executeOmniSlash(route)
	case domain.OmniRouteTagMake:
		return a.executeOmniTagMake(route)
	case domain.OmniRouteQueue:
		return a.executeOmniQueue(route)
	case domain.OmniRoutePrompt:
		return a.executeOmniPrompt(route)
	default:
		return dispatch.Result{}
	}
}

func (a *App) executeOmniSlash(route domain.OmniRoute) dispatch.Result {
	switch route.SlashKind {
	case domain.OmniSlashModal:
		if route.SlashCommand == "tasks" {
			a.openTasksModal()
			msg := "Opened Tasks tree modal"
			a.ui.setStatus(msg, false)
			return dispatch.Result{Message: msg}
		}
		return dispatch.Result{}

	case domain.OmniSlashNew:
		if route.TargetKind == "" {
			a.openOmniNewNounPicker()
			return dispatch.Result{Message: "Choose a noun to create"}
		}
		a.createFormWith(route.TargetKind, "", nil, nil)
		msg := "New " + route.TargetKind
		a.ui.setStatus(msg, false)
		return dispatch.Result{Message: msg}

	case domain.OmniSlashPage:
		if route.TargetPage == "unread" {
			a.switchPage(pageFeed)
			if a.feedFacts().Extra["unread"] != "true" {
				a.tell(pageFeed, feed.Filter("unread"))
			}
			msg := "Page -> Unread Feed"
			a.ui.setStatus(msg, false)
			return dispatch.Result{Message: msg}
		}
		if err := a.runAction("ui.page.goto", map[string]any{"page": route.TargetPage}); err != nil {
			// Fall back to executing a live catalog action matching the slash command.
			if a.catalog != nil {
				if _, ok := a.catalog.Get(route.SlashCommand); ok {
					a.executeBoundAction(route.SlashCommand, nil)
					return dispatch.Result{Message: "Ran /" + route.SlashCommand}
				}
			}
			a.ui.setStatus(err.Error(), true)
			return dispatch.Result{Message: err.Error()}
		}
		return dispatch.Result{Message: "Page -> " + route.TargetPage}

	case domain.OmniSlashAction:
		if route.TargetAction == "" {
			return dispatch.Result{}
		}
		a.executeBoundAction(route.TargetAction, nil)
		return dispatch.Result{Message: "Ran " + route.TargetAction}

	default:
		a.ui.setStatus("Type a command: /tasks, /usage, /unread, or /new <noun>", false)
		return dispatch.Result{}
	}
}

func (a *App) openOmniNewNounPicker() {
	items := a.referenceItems("noun", true)
	if len(items) == 0 {
		a.ui.setStatus("No nouns registered", true)
		return
	}
	a.openPickerWith(picker.Ask{
		Title:  "New Record (/new <noun>)",
		Hint:   "Choose any noun to open its creation form",
		Items:  items,
		Insert: true,
	}, false, false, func(chosen picker.Item) {
		a.createFormWith(chosen.ID, "", nil, nil)
	})
}

func (a *App) omniUserCtx() context.Context {
	return store.ByUser(a.writeOriginCtx())
}

func (a *App) executeOmniTagMake(route domain.OmniRoute) dispatch.Result {
	ctx := a.omniUserCtx()
	body := cmp.Or(route.CleanText, route.RawText)
	if body == "" {
		return dispatch.Result{}
	}
	projID := a.ui.activeProjectID()

	switch route.TargetKind {
	case "question":
		args := map[string]any{
			"title":        domain.CompactTaskTitle(body),
			"questionKind": cmp.Or(domain.FormatValue(route.MakesWith["questionKind"]), "my_question"),
			"direction":    cmp.Or(domain.FormatValue(route.MakesWith["direction"]), "from_user"),
		}
		if domain.IsLongTaskTitle(body) {
			args["details"] = body
		}
		if sz := strings.TrimSpace(domain.FormatValue(route.MakesWith["size"])); sz != "" {
			args["size"] = sz
		}
		if len(route.Tags) > 0 {
			args["tags"] = route.Tags
		}
		if projID != "" {
			args["projectId"] = projID
		}
		res, err := a.execute(ctx, "question.ask", args)
		return a.finishOmniWrite(res, err, "Saved My Question: "+domain.CompactTaskTitle(body))

	case "agent_task":
		args := map[string]any{
			"title":   domain.CompactTaskTitle(body),
			"request": body,
		}
		if projID != "" {
			args["projectId"] = projID
		}
		res, err := a.execute(ctx, "agent_task.create", args)
		if err == nil {
			a.patchOmniExtra(ctx, res.Data, route, nil)
		}
		label := "Created agent task: " + domain.CompactTaskTitle(body)
		if route.ProfileID != "" {
			label += " · " + route.ProfileID
		}
		return a.finishOmniWrite(res, err, label)

	case "task":
		args := map[string]any{"title": body}
		if projID != "" {
			args["projectId"] = projID
		}
		if len(route.Tags) > 0 {
			args["tags"] = route.Tags
		}
		res, err := a.execute(ctx, "task.create", args)
		if err == nil {
			a.patchOmniExtra(ctx, res.Data, route, nil)
		}
		return a.finishOmniWrite(res, err, "Created task: "+domain.CompactTaskTitle(body))

	case "handoff":
		args := map[string]any{
			"title":     domain.CompactTaskTitle(body),
			"body":      body,
			"usageMode": cmp.Or(domain.FormatValue(route.MakesWith["usageMode"]), domain.HandoffUsageSingleUse),
		}
		if projID != "" {
			args["projectId"] = projID
		}
		if len(route.Tags) > 0 {
			args["tags"] = route.Tags
		}
		res, err := a.execute(ctx, "handoff.create", args)
		return a.finishOmniWrite(res, err, "Created handoff: "+domain.CompactTaskTitle(body))

	default:
		schema := a.ui.schemaFor(route.TargetKind)
		props := map[string]any{
			schema.EffectiveLabelProp(): domain.CompactTaskTitle(body),
		}
		if domain.IsLongTaskTitle(body) {
			for _, longProp := range []string{"body", "details", "description"} {
				if _, has := schema.PropertySpec(longProp); has {
					props[longProp] = body
					break
				}
			}
		}
		if len(route.MakesWith) > 0 {
			maps.Copy(props, route.MakesWith)
		}
		if len(route.Tags) > 0 {
			props["tags"] = route.Tags
		}
		if projID != "" {
			if _, has := schema.PropertySpec("projectId"); has {
				props["projectId"] = projID
			}
		}
		if route.ProfileID != "" {
			if _, has := schema.PropertySpec("profileId"); has {
				props["profileId"] = route.ProfileID
			}
		}
		book := domain.NewTagBook(a.lib.latestRecords("tag", 200))
		book.Fill(schema, route.Tags, props, props)
		res, err := a.execute(ctx, "record.create", map[string]any{
			"kind":  route.TargetKind,
			"props": props,
		})
		return a.finishOmniWrite(res, err, fmt.Sprintf("Created %s: %s", route.TargetKind, domain.CompactTaskTitle(body)))
	}
}

func (a *App) executeOmniQueue(route domain.OmniRoute) dispatch.Result {
	ctx := a.omniUserCtx()
	body := cmp.Or(route.CleanText, route.RawText)
	if body == "" {
		return dispatch.Result{}
	}
	tags := slices.Clone(route.Tags)
	if route.QueueTag != "" && !domain.HasTagName(tags, route.QueueTag) {
		tags = append(tags, route.QueueTag)
	}
	args := map[string]any{
		"title": body,
		"tags":  tags,
	}
	if projID := a.ui.activeProjectID(); projID != "" {
		args["projectId"] = projID
	}
	res, err := a.execute(ctx, "task.create", args)
	if err == nil {
		a.patchOmniExtra(ctx, res.Data, route, tags)
	}
	return a.finishOmniWrite(res, err, fmt.Sprintf("Queued #%s: %s", route.QueueTag, domain.CompactTaskTitle(body)))
}

func (a *App) executeOmniPrompt(route domain.OmniRoute) dispatch.Result {
	ctx := a.omniUserCtx()
	body := cmp.Or(route.CleanText, route.RawText)
	if body == "" {
		return dispatch.Result{}
	}
	if route.TargetPane != "" && a.paneAlive(route.TargetPane) {
		res, err := a.execute(ctx, "pane.send", map[string]any{
			"id":   route.TargetPane,
			"text": body,
		})
		return a.finishOmniWrite(res, err, "Sent to "+route.TargetPane)
	}
	if a.mux != nil {
		args := map[string]any{"prompt": body}
		if route.ProfileID != "" {
			args["profileId"] = route.ProfileID
		}
		if projID := a.ui.activeProjectID(); projID != "" {
			args["projectId"] = projID
		}
		res, err := a.execute(ctx, "pane.spawn", args)
		return a.finishOmniWrite(res, err, "Dispatched prompt: "+domain.CompactTaskTitle(body))
	}
	args := map[string]any{
		"title":   domain.CompactTaskTitle(body),
		"request": body,
	}
	if projID := a.ui.activeProjectID(); projID != "" {
		args["projectId"] = projID
	}
	res, err := a.execute(ctx, "agent_task.create", args)
	if err == nil {
		a.patchOmniExtra(ctx, res.Data, route, nil)
	}
	return a.finishOmniWrite(res, err, "Created agent task: "+domain.CompactTaskTitle(body))
}

func (a *App) patchOmniExtra(ctx context.Context, data any, route domain.OmniRoute, forceTags []string) {
	rec, ok := data.(domain.Record)
	if !ok || rec.ID == "" || a.store == nil {
		return
	}
	patch := map[string]any{}
	for k, v := range route.MakesWith {
		if _, has := rec.Props[k]; !has {
			patch[k] = v
		}
	}
	if route.ProfileID != "" {
		patch["profileId"] = route.ProfileID
	}
	tags := forceTags
	if len(tags) == 0 {
		tags = route.Tags
	}
	if len(tags) > 0 {
		merged := slices.Clone(rec.Tags())
		for _, tg := range tags {
			if !domain.HasTagName(merged, tg) {
				merged = append(merged, tg)
			}
		}
		if len(merged) != len(rec.Tags()) {
			patch["tags"] = merged
		}
	}
	if len(patch) > 0 {
		_, _ = a.store.Patch(ctx, rec.Ref(), patch)
	}
}

func (a *App) finishOmniWrite(res dispatch.Result, err error, fallbackMsg string) dispatch.Result {
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		return dispatch.Result{Message: err.Error()}
	}
	a.reloadCache()
	msg := cmp.Or(fallbackMsg, res.Message)
	a.ui.setStatus(msg, false)
	res.Message = msg
	return res
}

func cutNewPrefixQuery(query string) (string, bool) {
	low := strings.ToLower(query)
	if !strings.HasPrefix(low, "new ") {
		return "", false
	}
	return query[len("new "):], true
}

// omniNewNounCandidates returns completion candidates for `/new <noun>` and `#new <noun>`
// covering EVERY noun in the live registry with zero artificial exclusions.
func (a *App) omniNewNounCandidates(sigil, query string) []prefixItem {
	q := strings.TrimSpace(query)
	if q != "" {
		// When the typed noun already matches a registered noun or known alias verbatim,
		// close the popup so Enter immediately opens its creation form (mirroring refPrefixCandidates).
		if strings.EqualFold(q, "agent_profile") {
			return nil
		}
		for _, sc := range a.ui.nounSchemas() {
			if strings.EqualFold(sc.Kind, q) {
				return nil
			}
		}
	}
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), q)
	var hits []scoredPrefix
	seen := map[string]bool{}
	hasProfile := false
	hasAgentProfile := false

	for _, sc := range a.ui.nounSchemas() {
		if sc.Kind == "" || seen[sc.Kind] {
			continue
		}
		if sc.Kind == "profile" {
			hasProfile = true
		}
		if sc.Kind == "agent_profile" {
			hasAgentProfile = true
		}
		seen[sc.Kind] = true
		label := sigil + "new " + sc.Kind
		detail := cmp.Or(sc.Description, sc.Plural, sc.Kind)
		extra := sc.Kind + " " + sc.Plural + " " + strings.Join(sc.Also, " ") + " " + detail
		if sc.Kind == "profile" {
			extra += " agent_profile"
		}
		scScore := 250
		if !matcher.IsEmpty() {
			ms, ok := matcher.MatchFields(sc.Kind, label, extra)
			if !ok {
				continue
			}
			scScore += ms
		}
		hits = append(hits, scoredPrefix{
			item: prefixItem{
				label:  label,
				insert: label,
				badge:  "noun",
				detail: truncateTitle(detail, 56),
				color:  cmp.Or(sc.Color, a.ui.nounColorName(sc.Kind), "cyan"),
			},
			score: scScore,
		})
	}

	if hasProfile && !hasAgentProfile {
		label := sigil + "new agent_profile"
		detail := "Alias for profile · Model & Agent Profiles"
		scScore := 240
		ok := true
		if !matcher.IsEmpty() {
			var ms int
			ms, ok = matcher.MatchFields("agent_profile", label, detail)
			scScore += ms
		}
		if ok {
			hits = append(hits, scoredPrefix{
				item: prefixItem{
					label:  label,
					insert: label,
					badge:  "noun",
					detail: detail,
					color:  "cyan",
				},
				score: scScore,
			})
		}
	}

	return topPrefixItems(hits, len(hits))
}

// omniSlashCandidates builds Dashboard Omni-Composer slash command completions from
// built-in modals, `/new <noun>`, live built-in/custom pages, and catalog actions.
func (a *App) omniSlashCandidates(query string) []prefixItem {
	q := strings.TrimSpace(query)
	if q != "" {
		low := strings.ToLower(q)
		// When the typed command already matches a complete slash command verbatim (except /new
		// which drills into `/new <noun>`), close the popup so Enter immediately executes it.
		if low != "new" {
			switch low {
			case "tasks", "usage", "unread", "queues", "panes", "config", "ci", "housekeeping", "undo", "update", "upgrade":
				return nil
			}
			for _, p := range a.dashboardOmniPages() {
				if strings.EqualFold(p.ID, low) || strings.EqualFold(p.Token, low) {
					return nil
				}
			}
			if a.catalog != nil {
				if _, ok := a.catalog.Get(low); ok {
					return nil
				}
			}
		}
	}
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), q)
	var hits []scoredPrefix
	seen := map[string]bool{}

	add := func(it prefixItem, boost int) {
		key := strings.ToLower(it.label)
		if seen[key] {
			return
		}
		sc := boost
		if !matcher.IsEmpty() {
			ms, ok := matcher.MatchFields(it.label, strings.TrimPrefix(it.label, "/"), it.label+" "+it.detail)
			if !ok {
				return
			}
			sc += ms
		}
		seen[key] = true
		hits = append(hits, scoredPrefix{item: it, score: sc})
	}

	// Primary Omni-Composer slash routes.
	add(prefixItem{label: "/tasks", insert: "/tasks", badge: "modal", detail: "Open Tasks tree modal", color: "emerald"}, 500)
	add(prefixItem{label: "/new", next: "/new ", badge: "create", detail: "Create any noun record (/new <noun>)", color: "cyan"}, 490)
	add(prefixItem{label: "/usage", insert: "/usage", badge: "page", detail: "Open Usage & quota dashboard", color: "cyan"}, 480)
	add(prefixItem{label: "/unread", insert: "/unread", badge: "feed", detail: "Open unread Feed items", color: "amber"}, 475)
	add(prefixItem{label: "/queues", insert: "/queues", badge: "page", detail: "Open Queues tab", color: "violet"}, 460)
	add(prefixItem{label: "/panes", insert: "/panes", badge: "page", detail: "Open Panes workspace", color: "cyan"}, 455)
	add(prefixItem{label: "/config", insert: "/config", badge: "page", detail: "Open Config & Settings", color: "sky"}, 450)
	add(prefixItem{label: "/ci", insert: "/ci", badge: "action", detail: "Run CI check (ci.check)", color: "amber"}, 445)
	add(prefixItem{label: "/housekeeping", insert: "/housekeeping", badge: "action", detail: "Run housekeeping scan", color: "amber"}, 440)
	add(prefixItem{label: "/undo", insert: "/undo", badge: "action", detail: "Undo last change (record.undo)", color: "violet"}, 435)
	add(prefixItem{label: "/update", insert: "/update", badge: "action", detail: "Upgrade Mabuchii (app.upgrade)", color: "emerald"}, 430)

	// Every live built-in & custom page.
	for _, p := range a.dashboardOmniPages() {
		tok := cmp.Or(p.Token, p.ID)
		if tok == "" {
			continue
		}
		add(prefixItem{
			label:  "/" + tok,
			insert: "/" + tok,
			badge:  "page",
			detail: cmp.Or(p.Hint, p.Title),
			color:  cmp.Or(p.Color, "teal"),
		}, 320)
	}

	// Live catalog actions (when user types a query or dot-prefixed action).
	if a.catalog != nil && q != "" {
		for _, sp := range a.catalog.All() {
			add(prefixItem{
				label:  "/" + sp.ID,
				insert: "/" + sp.ID,
				badge:  "action",
				detail: truncateTitle(cmp.Or(sp.Title, sp.Description), 56),
				color:  "amber",
			}, 180)
		}
	}

	return topPrefixItems(hits, 30)
}

func (a *App) dashboardComposerTarget(inInsert bool) textTarget {
	return textTarget{
		name:       "dashboard",
		allowSlash: true,
		inInsert:   inInsert,
		around: func() (string, string) {
			f, ok := a.factsOf(pageDashboard)
			if !ok {
				return "", ""
			}
			return textAroundCaret(f.EditText, f.Caret)
		},
		replace: func(back int, text string) {
			if !a.pageEditing() {
				a.tell(pageDashboard, dashboard.Act("compose", ""))
			}
			a.tell(pageDashboard, page.ReplaceText{Back: back, Text: text})
		},
	}
}

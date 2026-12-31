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
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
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

func (a *App) focusDashboardOmniComposer() dispatch.Result {
	if !a.ui.dashboardInNavigation() {
		msg := "The Dashboard is off (" + domain.DashboardPageSetting + ")"
		a.ui.setStatus(msg, true)
		return dispatch.Result{Message: msg}
	}
	if !a.ui.settingBool(domain.DashboardOmniComposerSetting, true) {
		msg := "Dashboard Omni-Composer is off (" + domain.DashboardOmniComposerSetting + ")"
		a.ui.setStatus(msg, true)
		return dispatch.Result{Message: msg}
	}
	if a.ui.hasOverlay() {
		ov := a.ui.currentOverlay()
		if ov == overlayConfirm || (ov == overlayForm && a.ui.isOverlayInsert()) {
			return dispatch.Result{}
		}
		a.ui.setOmniReturn(false)
		a.over.dismissOverlayOnMouse()
	}
	a.ui.setOmniReturn(false)
	a.sideTabs.Leave()
	a.dots.ClearFocus()
	a.ui.exitTransientModes()
	a.resetPrefixes()
	if !a.ui.onPage(pageDashboard) {
		a.switchPage(pageDashboard)
	}
	a.tell(pageDashboard, dashboard.Act("compose", ""))
	a.closeInputPrefixPopup()
	msg := "Dashboard Omni-Composer"
	a.ui.setStatus(msg, false)
	return dispatch.Result{Message: msg}
}

func (a *App) dashboardComposerEditing() bool {
	if !a.ui.onPage(pageDashboard) || a.ui.hasOverlay() {
		return false
	}
	f, ok := a.factsOf(pageDashboard)
	return ok && f.Extra["composerEditing"] == "true"
}

func (a *App) dashboardComposerScreenRect() render.Rect {
	if !a.ui.onPage(pageDashboard) || a.ui.hasOverlay() {
		return render.Rect{}
	}
	p, ok := a.hosted.page(pageDashboard)
	if !ok {
		return render.Rect{}
	}
	dp, ok := p.(*dashboard.Page)
	if !ok {
		return render.Rect{}
	}
	return dp.ComposerRect()
}

// inputPrefixPopupRect positions the sigil autocomplete popup. When editing the Dashboard
// Omni-Composer, it anchors directly underneath the Composer's bottom border (matching its
// width and flipping above only when too few rows remain below). All other textboxes retain
// their existing placement.
func (a *App) inputPrefixPopupRect(sw, sh, itemCount int) render.Rect {
	maxVisible := min(8, max(1, itemCount))
	boxH := maxVisible + 4

	if tgt, ok := a.activeTextTarget(false); ok && tgt.label() == "dashboard" && a.dashboardComposerEditing() {
		if cr := a.dashboardComposerScreenRect(); cr.W > 0 && cr.H > 0 {
			boxW := max(24, min(sw-2, cr.W))
			x := max(1, min(sw-boxW-1, cr.X))
			belowY := cr.Y + cr.H
			availBelow := (sh - 1) - belowY
			availAbove := cr.Y - 1
			if availBelow >= boxH {
				return render.Rect{X: x, Y: belowY, W: boxW, H: boxH}
			}
			if availBelow >= 5 || availBelow >= availAbove {
				clampedH := max(4, min(boxH, availBelow))
				return render.Rect{X: x, Y: belowY, W: boxW, H: clampedH}
			}
			clampedH := max(4, min(boxH, availAbove))
			return render.Rect{X: x, Y: max(1, cr.Y-clampedH), W: boxW, H: clampedH}
		}
	}

	boxW := min(sw-4, max(48, sw*55/100))
	x := max(2, (sw-boxW)/2)
	y := max(2, sh-boxH-2)
	if or := a.ui.currentOverlayRect(); a.ui.hasOverlay() && or.W > 0 {
		x = max(2, min(sw-boxW-2, or.X+2))
		if or.Y+or.H+boxH <= sh-1 {
			y = or.Y + or.H
		} else if or.Y-boxH >= 1 {
			y = or.Y - boxH
		} else {
			y = max(2, or.Y+or.H-boxH-1)
		}
	}
	return render.Rect{X: x, Y: y, W: boxW, H: boxH}
}

func (a *App) executeDashboardOmni(text string) dispatch.Result {
	programs := a.dashboardOmniPrograms()
	pages := a.dashboardOmniPages()
	nouns := a.ui.nounSchemas()
	forms := a.dashboardCodedForms()
	weights := a.codedFormMatchWeights()
	route := domain.ParseOmniPromptWithForms(text, programs, pages, nouns, forms, weights)

	if len(route.CodedAmbiguous) > 0 {
		msg := fmt.Sprintf("Ambiguous coded form %s matches: %s — add more letters before ':'", route.CodedTagRaw, strings.Join(route.CodedAmbiguous, ", "))
		a.ui.setStatus(msg, true)
		return dispatch.Result{Message: msg}
	}

	switch route.Kind {
	case domain.OmniRouteEmpty:
		return dispatch.Result{}
	case domain.OmniRouteSlash:
		return a.executeOmniSlash(route)
	case domain.OmniRouteReply:
		return a.executeOmniReply(route)
	case domain.OmniRouteCodedForm:
		return a.executeOmniCodedForm(route, forms)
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
		switch route.SlashCommand {
		case "tasks":
			a.openTasksModal()
			a.ui.setOmniReturn(true)
			msg := "Opened Tasks tree modal"
			a.ui.setStatus(msg, false)
			return dispatch.Result{Message: msg}
		case "profiles":
			return a.openOmniProfilesModal()
		}
		return dispatch.Result{}

	case domain.OmniSlashNew:
		if route.TargetKind == "" {
			a.openOmniNewNounPicker()
			a.ui.setOmniReturn(true)
			return dispatch.Result{Message: "Choose a noun to create"}
		}
		a.createFormWith(route.TargetKind, "", nil, nil)
		a.ui.setOmniReturn(true)
		msg := "New " + route.TargetKind
		a.ui.setStatus(msg, false)
		return dispatch.Result{Message: msg}

	case domain.OmniSlashPage:
		if id, title, ok := a.resolveOmniPageTarget(route.TargetPage); ok {
			if a.openPageModal(id, title) {
				a.ui.setOmniReturn(true)
				msg := "Opened " + title + " modal"
				a.ui.setStatus(msg, false)
				return dispatch.Result{Message: msg}
			}
		}
		if a.catalog != nil {
			if _, ok := a.catalog.Get(route.SlashCommand); ok {
				a.executeBoundAction(route.SlashCommand, nil)
				if a.ui.onPage(pageDashboard) && a.ui.hasOverlay() {
					a.ui.setOmniReturn(true)
				}
				return dispatch.Result{Message: "Ran /" + route.SlashCommand}
			}
		}
		errMsg := fmt.Sprintf("Unknown command or page /%s", cmp.Or(route.SlashCommand, route.TargetPage))
		a.ui.setStatus(errMsg, true)
		return dispatch.Result{Message: errMsg}

	case domain.OmniSlashAction:
		if route.TargetAction == "" {
			return dispatch.Result{}
		}
		a.executeBoundAction(route.TargetAction, nil)
		if a.ui.onPage(pageDashboard) && a.ui.hasOverlay() {
			a.ui.setOmniReturn(true)
		}
		return dispatch.Result{Message: "Ran " + route.TargetAction}

	default:
		a.ui.setStatus("Type a command: /tasks, /profiles, /usage, /unread, or /new <noun>", false)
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
		a.ui.setOmniReturn(true)
	})
}

func (a *App) openOmniProfilesModal() dispatch.Result {
	items := a.omniProfilePickerItems()
	a.openPickerWith(picker.Ask{
		Title:      "Model & Agent Profiles (/profiles)",
		Hint:       "Pick a profile to insert its #tag or inspect/edit; create or edit profiles inline",
		Items:      items,
		Insert:     true,
		TargetKind: "profile",
		Reload:     func() []picker.Item { return a.omniProfilePickerItems() },
	}, false, false, func(chosen picker.Item) {
		if tagName := a.profileTagForID(chosen.ID); tagName != "" {
			a.ui.setOmniReturn(false)
			a.tell(pageDashboard, dashboard.Act("compose", ""))
			a.tell(pageDashboard, page.ReplaceText{Back: 0, Text: "#" + tagName + " "})
			a.ui.setStatus("Selected profile #"+tagName, false)
			return
		}
		if rec, ok := a.recordFor(domain.Ref{Kind: "profile", ID: chosen.ID}); ok {
			a.openRecordForm(rec)
			a.ui.setOmniReturn(true)
		}
	})
	a.ui.setOmniReturn(true)
	msg := "Opened Profiles modal"
	a.ui.setStatus(msg, false)
	return dispatch.Result{Message: msg}
}

func (a *App) omniProfilePickerItems() []picker.Item {
	recs := a.lib.latestRecords("profile", 200)
	col := cmp.Or(a.ui.nounColorName("profile"), "violet")
	out := make([]picker.Item, 0, len(recs))
	for _, rec := range recs {
		if rec.BoolProp("archived") {
			continue
		}
		harness := strings.TrimSpace(rec.StringProp("harness"))
		model := strings.TrimSpace(rec.StringProp("model"))
		effort := strings.TrimSpace(rec.StringProp("effort"))
		var parts []string
		if harness != "" {
			parts = append(parts, harness)
		}
		if model != "" {
			parts = append(parts, model)
		}
		if effort != "" {
			parts = append(parts, effort)
		}
		if desc := strings.TrimSpace(rec.StringProp("description")); desc != "" {
			parts = append(parts, desc)
		}
		if tagName := a.profileTagForID(rec.ID); tagName != "" {
			parts = append(parts, "#"+tagName)
		}
		out = append(out, picker.Item{
			ID:     rec.ID,
			Label:  cmp.Or(rec.Title(), rec.ID),
			Badge:  cmp.Or(harness, "profile"),
			Detail: strings.Join(parts, " · "),
			Color:  col,
		})
	}
	return out
}

func (a *App) profileTagForID(profileID string) string {
	if profileID == "" {
		return ""
	}
	for _, tp := range a.dashboardOmniPrograms() {
		if tp.Profile() == profileID && tp.Name() != "" {
			return domain.NormalizeTagName(tp.Name())
		}
	}
	return ""
}

func (a *App) omniUserCtx() context.Context {
	return store.ByUser(a.writeOriginCtx())
}

func omniResultRecord(res dispatch.Result) (domain.Record, bool) {
	if rec, ok := res.Done.(domain.Record); ok && rec.ID != "" {
		return rec, true
	}
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		return rec, true
	}
	return domain.Record{}, false
}

func omniSpawnPrompt(route domain.OmniRoute, body string) string {
	if route.TargetKind != "question" {
		return body
	}
	var guidance string
	switch strings.ToLower(strings.TrimSpace(domain.FormatValue(route.MakesWith["size"]))) {
	case "small":
		guidance = "Answer concisely and directly in a few lines. Read-only question — do not modify files unless explicitly asked."
	case "medium":
		guidance = "Give a thorough, clearly structured answer. Read-only question — do not modify files unless explicitly asked."
	case "large":
		guidance = "Conduct deep research and provide a detailed, structured breakdown with concrete references. Read-only question — do not modify files unless explicitly asked."
	default:
		guidance = "Answer clearly and directly. Read-only question — do not modify files unless explicitly asked."
	}
	return guidance + "\n\nQuestion:\n" + body
}

func (a *App) resolveOmniProfileID(route domain.OmniRoute, fallbackToDefault bool) string {
	if pid := strings.TrimSpace(route.ProfileID); pid != "" {
		return pid
	}
	if pid := a.resolveCodedProfileID(route); pid != "" {
		return pid
	}
	if fallbackToDefault {
		return a.defaultLaunchProfileID("", "")
	}
	return ""
}

func (a *App) spawnOmniPaneForRecord(ctx context.Context, route domain.OmniRoute, created domain.Record, hasCreated bool, body, profileID, projID, taskID string) (domain.Record, error) {
	spawnArgs := map[string]any{
		"prompt": omniSpawnPrompt(route, body),
		"title":  truncateTitle(domain.CompactTaskTitle(body), 32),
	}
	if profileID != "" {
		spawnArgs["profileId"] = profileID
	}
	applyCodedSpawnOverrides(spawnArgs, route)
	if projID != "" {
		spawnArgs["projectId"] = projID
	}
	if hasCreated && created.Kind == "task" {
		spawnArgs["taskId"] = created.ID
	} else if taskID != "" {
		spawnArgs["taskId"] = taskID
	}
	spawnRes, err := a.execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return domain.Record{}, err
	}
	paneRec, hasPane := omniResultRecord(spawnRes)
	if hasPane && hasCreated && a.store != nil {
		linkPatch := map[string]any{"paneId": paneRec.ID}
		if created.Kind == "agent_task" {
			linkPatch["agentStatus"] = string(domain.AgentTaskWorking)
			if profileID != "" && strings.TrimSpace(created.StringProp("profileId")) == "" {
				linkPatch["profileId"] = profileID
			}
		}
		_, _ = a.store.Patch(ctx, created.Ref(), linkPatch)
		_, _ = a.store.Relate(ctx, paneRec.Ref(), "works_on", created.Ref(), nil)
	}
	return paneRec, nil
}

func (a *App) executeOmniTagMake(route domain.OmniRoute) dispatch.Result {
	ctx := a.omniUserCtx()
	body := cmp.Or(route.CleanText, route.RawText)
	if body == "" {
		return dispatch.Result{}
	}
	projID := a.ui.activeProjectID()
	taskID := ""
	if a.composer != nil {
		taskID = strings.TrimSpace(a.composer.Task())
	}
	profileID := a.resolveOmniProfileID(route, route.SpawnsPane)

	var (
		res       dispatch.Result
		err       error
		baseLabel string
	)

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
		} else if sz := strings.TrimSpace(route.CodedValues["size"].Value); sz != "" {
			args["size"] = sz
		}
		if len(route.Tags) > 0 {
			args["tags"] = route.Tags
		}
		if projID != "" {
			args["projectId"] = projID
		}
		if taskID != "" {
			args["taskId"] = taskID
		}
		res, err = a.execute(ctx, "question.ask", args)
		baseLabel = "Saved My Question: " + domain.CompactTaskTitle(body)

	case "agent_task":
		args := map[string]any{
			"title":   domain.CompactTaskTitle(body),
			"request": body,
		}
		if projID != "" {
			args["projectId"] = projID
		}
		if taskID != "" {
			args["taskId"] = taskID
		}
		res, err = a.execute(ctx, "agent_task.create", args)
		if err == nil {
			a.patchOmniExtra(ctx, res, route, profileID, nil)
		}
		baseLabel = "Created agent task: " + domain.CompactTaskTitle(body)

	case "task":
		args := map[string]any{"title": body}
		if projID != "" {
			args["projectId"] = projID
		}
		if prio := strings.TrimSpace(route.CodedValues["priority"].Value); prio != "" {
			args["priority"] = prio
		}
		tags := slices.Clone(route.Tags)
		if qTag := strings.TrimSpace(route.CodedValues["queue"].Value); qTag != "" && !domain.HasTagName(tags, qTag) {
			tags = append(tags, qTag)
		}
		if len(tags) > 0 {
			args["tags"] = tags
		}
		res, err = a.execute(ctx, "task.create", args)
		if err == nil {
			a.patchOmniExtra(ctx, res, route, profileID, nil)
		}
		baseLabel = "Created task: " + domain.CompactTaskTitle(body)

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
		res, err = a.execute(ctx, "handoff.create", args)
		baseLabel = "Created handoff: " + domain.CompactTaskTitle(body)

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
		if profileID != "" {
			if _, has := schema.PropertySpec("profileId"); has {
				props["profileId"] = profileID
			}
		}
		book := domain.NewTagBook(a.lib.latestRecords("tag", 200))
		book.Fill(schema, route.Tags, props, props)
		res, err = a.execute(ctx, "record.create", map[string]any{
			"kind":  route.TargetKind,
			"props": props,
		})
		baseLabel = fmt.Sprintf("Created %s: %s", route.TargetKind, domain.CompactTaskTitle(body))
	}

	if err != nil {
		return a.finishOmniWrite(res, err, baseLabel)
	}
	if route.SpawnsPane && a.mux != nil {
		createdRec, hasCreated := omniResultRecord(res)
		paneRec, spawnErr := a.spawnOmniPaneForRecord(ctx, route, createdRec, hasCreated, body, profileID, projID, taskID)
		if spawnErr != nil {
			a.reloadCache()
			msg := fmt.Sprintf("%s (spawn failed: %v)", baseLabel, spawnErr)
			a.ui.setStatus(msg, true)
			res.Message = msg
			return res
		}
		if paneRec.ID != "" {
			baseLabel += " · spawned " + paneRec.ID
		}
	}
	if profileID != "" && route.ProfileID != "" {
		baseLabel += " · " + profileID
	}
	return a.finishOmniWrite(res, nil, baseLabel)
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
		a.patchOmniExtra(ctx, res, route, route.ProfileID, tags)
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
		args := map[string]any{
			"id":   route.TargetPane,
			"text": body,
		}
		res, err := a.execute(ctx, "pane.send", args)
		out := a.finishOmniWrite(res, err, "Sent to "+route.TargetPane)
		if err == nil {
			pid, turnID := replyResultPaneAndTurn("pane.send", args, res)
			a.advancePaneCardsToLatestTurn(cmp.Or(pid, route.TargetPane), turnID)
		}
		return out
	}
	if a.mux != nil {
		args := map[string]any{
			"prompt": body,
			"title":  truncateTitle(domain.CompactTaskTitle(body), 32),
		}
		if profileID := a.resolveOmniProfileID(route, true); profileID != "" {
			args["profileId"] = profileID
		}
		applyCodedSpawnOverrides(args, route)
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
		a.patchOmniExtra(ctx, res, route, route.ProfileID, nil)
	}
	return a.finishOmniWrite(res, err, "Created agent task: "+domain.CompactTaskTitle(body))
}

func (a *App) patchOmniExtra(ctx context.Context, res dispatch.Result, route domain.OmniRoute, profileID string, forceTags []string) {
	rec, ok := omniResultRecord(res)
	if !ok || a.store == nil {
		return
	}
	patch := map[string]any{}
	for k, v := range route.MakesWith {
		if _, has := rec.Props[k]; !has {
			patch[k] = v
		}
	}
	if profileID != "" {
		patch["profileId"] = profileID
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
			case "tasks", "profiles", "profile", "usage", "unread", "queues", "panes", "config", "ci", "housekeeping", "undo", "update", "upgrade":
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
	add(prefixItem{label: "/profiles", insert: "/profiles", badge: "modal", detail: "Manage & pick model/agent profiles", color: "violet"}, 485)
	add(prefixItem{label: "/usage", insert: "/usage", badge: "modal", detail: "Open Usage & quota dashboard modal", color: "cyan"}, 480)
	add(prefixItem{label: "/unread", insert: "/unread", badge: "modal", detail: "Open unread Feed items modal", color: "amber"}, 475)
	add(prefixItem{label: "/queues", insert: "/queues", badge: "modal", detail: "Open Queues modal", color: "violet"}, 460)
	add(prefixItem{label: "/panes", insert: "/panes", badge: "modal", detail: "Open Panes workspace modal", color: "cyan"}, 455)
	add(prefixItem{label: "/config", insert: "/config", badge: "modal", detail: "Open Config & Settings modal", color: "sky"}, 450)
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

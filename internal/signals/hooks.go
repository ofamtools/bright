package signals

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// IngestHook persists structured agent hook data into the store with high-signal
// properties (`captureSource: "hook"`) so hook updates take precedence over raw VT
// bottom-of-terminal snapshots, while coalescing cleanly with recent pane captures.
func (e *Extractor) IngestHook(ctx context.Context, ev HookEvent) HookIngestResult {
	ctx = domain.WithBackgroundOrigin(ctx, "Signals")
	if pane := e.paneOf(ctx, ev); pane != strings.TrimSpace(ev.PaneID) {
		ev.PaneID, ev.TaskID, ev.LaneID = pane, "", ""
	}
	res := HookIngestResult{
		PaneID: ev.PaneID,
		TaskID: ev.TaskID,
		State:  ev.State,
	}
	if e.store == nil {
		return res
	}

	now := e.now()
	paneID := strings.TrimSpace(ev.PaneID)
	taskID := strings.TrimSpace(ev.TaskID)
	laneID := strings.TrimSpace(ev.LaneID)

	// Inherit taskId and laneId from the stored pane record if not provided on the hook payload.
	var existingPane domain.Record
	hasExistingPane := false
	if paneID != "" {
		if pRec, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			existingPane = pRec
			hasExistingPane = true
			if taskID == "" {
				taskID = strings.TrimSpace(pRec.StringProp("taskId"))
			}
			if laneID == "" {
				laneID = strings.TrimSpace(pRec.StringProp("laneId"))
			}
		}
		e.recordHookTime(paneID, now)
	}
	res.TaskID = taskID
	res.LaneID = laneID

	// An event in a tool's own format is about a known turn, or it is not for this pane.
	// Subagent events are never about the parent pane's main conversation and must not
	// overwrite parent pane state or attach subagent records to the parent pane.
	if ev.tool {
		if ev.subagent {
			e.trackSubagentHook(paneID, ev, now)
			res.State = ""
			return res
		}
		turnID, ours := "", hasExistingPane
		if ours {
			turnID, ours = e.recordToolTurn(ctx, existingPane, &ev)
		}
		if !ours {
			res.State = ""
			return res
		}
		res.TurnID = turnID
		res.TookPrompt = ev.step == stepPrompt
		res.EndedTurn = slices.Contains([]string{stepAnswer, stepInterrupt, stepFailure, stepEnd}, ev.step)
		res.EndedSession = ev.step == stepEnd && !ev.goesOn
		if ev.step == stepEnd {
			e.ClearSubagents(paneID)
		} else if ev.step == stepAnswer && ev.final {
			e.clearHookSubagents(paneID)
		} else if ev.step == stepPrompt || ev.step == stepInterrupt {
			e.dropSubagentAsks(paneID) // the dialog was closed in the pane
		}
	}
	// Refresh the hook timestamp when ingestion finishes (after deferred syncs) so
	// contention during store writes never expires the recent-hook grace window early.
	if paneID != "" {
		defer func() { e.recordHookTime(paneID, e.now()) }()
	}

	// 1. Update pane record with structured hook status & summary (preserving user title/taskId).
	var paneTransition *domain.PropertyTransition
	if paneID != "" {
		prevStatus := ""
		if hasExistingPane {
			prevStatus = strings.TrimSpace(existingPane.StringProp("runStatus"))
		}
		paneProps := map[string]any{
			"captureSource": "hook",
			"lastHookAt":    now.UTC().Format(time.RFC3339),
		}
		if ev.State != "" {
			paneStatus := ev.State
			if paneStatus == "done" || paneStatus == "failed" {
				paneStatus = "idle"
			}
			paneProps["runStatus"] = paneStatus
		}
		if hasExistingPane && existingPane.BoolProp("archived") {
			paneProps["runStatus"] = "archived" // closing the pane makes its agent send a last event
		}
		if ev.Harness != "" && (!hasExistingPane || strings.TrimSpace(existingPane.StringProp("harness")) == "") {
			paneProps["harness"] = ev.Harness
		}
		if sum := strings.TrimSpace(ev.Summary); sum != "" {
			paneProps["summary"] = sum
			paneProps["lastOutput"] = CleanTerminalCapture(sum, 24)
		} else if resp := strings.TrimSpace(ev.Response); resp != "" {
			paneProps["lastOutput"] = CleanTerminalCapture(resp, 24)
		}
		if len(ev.TouchedFiles) > 0 {
			paneProps["touchedFiles"] = ev.TouchedFiles
		}
		if taskID != "" && (!hasExistingPane || strings.TrimSpace(existingPane.StringProp("taskId")) == "") {
			paneProps["taskId"] = taskID
		}
		if laneID != "" && (!hasExistingPane || strings.TrimSpace(existingPane.StringProp("laneId")) == "") {
			paneProps["laneId"] = laneID
		}
		if ev.SessionID != "" {
			paneProps["sessionId"] = strings.TrimSpace(ev.SessionID)
		}
		if ev.TranscriptPath != "" {
			paneProps["transcriptPath"] = strings.TrimSpace(ev.TranscriptPath)
		}
		updatedPane, _ := e.store.Upsert(ctx, "pane", paneID, paneProps)
		nextStatus, _ := paneProps["runStatus"].(string)
		nextStatus = strings.TrimSpace(nextStatus)
		if nextStatus != "" && !strings.EqualFold(nextStatus, prevStatus) {
			paneTransition = &domain.PropertyTransition{
				Kind:      "pane",
				ID:        paneID,
				Title:     cmp.Or(updatedPane.Title(), existingPane.Title()),
				Property:  "runStatus",
				FromValue: prevStatus,
				ToValue:   nextStatus,
				PaneID:    paneID,
				TaskID:    taskID,
				LaneID:    laneID,
			}
		}
		if laneID != "" {
			laneRef := domain.Ref{Kind: "lane", ID: laneID}
			if laneRec, lerr := e.store.Get(ctx, laneRef); lerr == nil {
				_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "works_on", laneRef, nil)
				if strings.TrimSpace(laneRec.StringProp("paneId")) == "" && paneID != strings.TrimSpace(laneRec.StringProp("orchestratorPaneId")) {
					_, _ = e.store.Patch(ctx, laneRef, map[string]any{"paneId": paneID})
				}
			}
		}
	}

	// 2. Update newest turn with structured hook summary/response & props (takes precedence over raw VT).
	if paneID != "" && !ev.tool {
		newest, _ := e.store.SettleTurns(ctx, paneID)
		if tr, ok := newest[paneID]; ok {
			res.TurnID = tr.ID
			turnState := ev.State
			if turnState == "idle" {
				turnState = "done"
			}
			patch := map[string]any{
				"captureSource": "hook",
				"hookAt":        now.UTC().Format(time.RFC3339),
			}
			if turnState != "" {
				patch["status"] = domain.TurnStatus(tr.StringProp("status"), turnState, 0)
			}
			if ev.Event != "" {
				patch["hookEvent"] = ev.Event
			}
			summary := strings.TrimSpace(ev.Summary)
			response := strings.TrimSpace(ev.Response)
			if summary != "" {
				patch["summary"] = summary
			}
			bestResp := cmp.Or(response, summary)
			if bestResp != "" {
				patch["response"] = bestResp
				defer e.autoAnswerSpawnedQuestions(ctx, domain.Record{Kind: "pane", ID: paneID}, bestResp, tr.ID)
			}
			if bestResp != "" || isAgentTaskTransitionState(ev.State) {
				defer e.autoUpdateSpawnedAgentTasks(ctx, domain.Record{Kind: "pane", ID: paneID}, ev.State, bestResp, tr.ID)
			} else if ev.State == "running" && strings.TrimSpace(ev.Prompt) != "" {
				defer e.autoResumeSpawnedAgentTasks(ctx, domain.Record{Kind: "pane", ID: paneID}, tr.ID)
			}
			if len(ev.TouchedFiles) > 0 {
				patch["touchedFiles"] = ev.TouchedFiles
			}
			if len(ev.CommandResults) > 0 {
				patch["commandResults"] = ev.CommandResults
			}
			if laneID != "" && strings.TrimSpace(tr.StringProp("laneId")) == "" {
				patch["laneId"] = laneID
			}
			_, _ = e.store.Patch(ctx, tr.Ref(), patch)
		} else if isAgentTaskTransitionState(ev.State) {
			bestResp := cmp.Or(strings.TrimSpace(ev.Response), strings.TrimSpace(ev.Summary))
			defer e.autoUpdateSpawnedAgentTasks(ctx, domain.Record{Kind: "pane", ID: paneID}, ev.State, bestResp, "")
		} else if ev.State == "running" && strings.TrimSpace(ev.Prompt) != "" {
			defer e.autoResumeSpawnedAgentTasks(ctx, domain.Record{Kind: "pane", ID: paneID}, "")
		}
	}

	recordItem := func(item CapturedItem) {
		if item.Ref.IsZero() {
			return
		}
		if res.TurnID != "" && item.Ref.Kind != "turn" {
			_, _ = e.store.Relate(ctx, domain.Ref{Kind: "turn", ID: res.TurnID}, "has_artifact", item.Ref, nil)
		}
		res.Items = append(res.Items, item)
		res.CapturedRef = append(res.CapturedRef, item.Ref)
		if item.Coalesced {
			res.Updated++
		} else {
			res.Created++
		}
	}

	// 3. Structured PRs
	for _, pr := range ev.PRs {
		prURL := cleanURL(pr.URL)
		repo := strings.TrimSpace(pr.Repo)
		num := pr.Number
		if prURL != "" {
			if m := rePRURL.FindStringSubmatch(prURL); len(m) == 3 {
				if repo == "" {
					repo = m[1]
				}
				if num == 0 {
					num, _ = strconv.Atoi(m[2])
				}
				prURL = canonicalPRURL(m[1], m[2])
			}
		}
		if prURL == "" && repo != "" && num > 0 {
			prURL = canonicalPRURL(repo, strconv.Itoa(num))
		}
		if prURL == "" || num <= 0 {
			continue
		}
		title := strings.TrimSpace(pr.Title)
		if title == "" {
			title = fmt.Sprintf("PR #%d (%s)", num, repo)
		}
		props := map[string]any{
			"title":  title,
			"repo":   repo,
			"number": num,
			"status": cmp.Or(strings.TrimSpace(pr.Status), "open"),
			"checks": cmp.Or(strings.TrimSpace(pr.Checks), "pending"),
			"url":    prURL,
			"source": "hook",
			"paneId": paneID,
			"taskId": taskID,
		}
		if pr.Branch != "" {
			props["branch"] = pr.Branch
		}
		if item, ok := e.persistSignal(ctx, paneID, taskID, "pr", fmt.Sprintf("pr-%d", num), prURL, "pr:"+prURL, props, nil, false); ok {
			recordItem(item)
		}
	}

	// 4. Structured Links
	for _, lnk := range ev.Links {
		u := cleanURL(lnk.URL)
		if u == "" || rePRURL.MatchString(u) {
			continue
		}
		props := map[string]any{
			"title":  cmp.Or(strings.TrimSpace(lnk.Title), u),
			"url":    u,
			"topic":  cmp.Or(strings.TrimSpace(lnk.Topic), "captured"),
			"status": "saved",
			"source": "hook",
			"paneId": paneID,
			"taskId": taskID,
		}
		if item, ok := e.persistSignal(ctx, paneID, taskID, "link", shortID("lnk", u), u, "link:"+u, props, nil, true); ok {
			recordItem(item)
		}
	}

	// 5. Structured Touched Files -> code_file or document records. Each is a whole path and never
	// the beginning of another one.
	for _, rawPath := range ev.TouchedFiles {
		pathPart, loc := splitLineCol(strings.TrimSpace(rawPath))
		clean := normalizeFilePath(pathPart)
		if clean == "" {
			continue
		}
		format := docFormat(clean)
		kind, idPrefix := e.fileKindForPath(ctx, clean, format)
		if kind == "" {
			continue
		}
		props := map[string]any{
			"title":  filepath.Base(clean),
			"path":   clean,
			"format": format,
			"status": "captured",
			"source": "hook",
			"paneId": paneID,
			"taskId": taskID,
		}
		if kind == domain.CodeFileKind {
			if lang := domain.CodeLanguage(clean, format); lang != "" {
				props["language"] = lang
			}
		}
		if loc != "" {
			props["location"] = loc
		}
		if item, ok := e.persistSignal(ctx, paneID, taskID, kind, shortID(idPrefix, clean), clean, kind+":"+clean, props, nil, false); ok {
			recordItem(item)
		}
	}

	// 6. Structured Questions
	if len(ev.Questions) > 0 {
		groupID := ""
		groupTitle := ""
		if len(ev.Questions) > 1 {
			var titles []string
			for _, q := range ev.Questions {
				titles = append(titles, cmp.Or(strings.TrimSpace(q.Title), strings.TrimSpace(q.Question)))
			}
			groupID = shortID("grp", paneID+strings.Join(titles, "\n"))
			groupTitle = fmt.Sprintf("Agent questions (%d)", len(ev.Questions))
		}
		for idx, q := range ev.Questions {
			title := cmp.Or(strings.TrimSpace(q.Title), strings.TrimSpace(q.Question))
			if title == "" {
				continue
			}
			dir := strings.TrimSpace(q.Direction)
			if dir != "from_user" && dir != "from_agent" {
				dir = "from_agent"
			}
			status := strings.TrimSpace(q.Status)
			if status == "" {
				if strings.TrimSpace(q.Answer) != "" {
					status = "answered"
				} else {
					status = "open"
				}
			}
			props := map[string]any{
				"title":     title,
				"direction": dir,
				"status":    status,
				"source":    "hook",
				"paneId":    paneID,
				"taskId":    taskID,
			}
			if q.Details != "" {
				props["details"] = q.Details
			}
			if q.Answer != "" {
				props["answer"] = q.Answer
			}
			if len(q.Choices) > 0 {
				props["choices"] = q.Choices
			}
			if q.Recommended != "" {
				props["recommended"] = q.Recommended
			}
			if groupID != "" {
				props["groupId"] = groupID
				props["groupTitle"] = groupTitle
				props["groupOrder"] = idx + 1
			}
			seenKey := "q:" + paneID + ":" + title
			id := shortID("qst", paneID+title)
			kind := domain.FiledAs("question", id, props)
			if kind == "decision" {
				e.moveToDecision(ctx, id)
			}
			if item, ok := e.persistSignal(ctx, paneID, taskID, kind, id, title, seenKey, props, nil, true); ok {
				recordItem(item)
			}
		}
	}

	// 7. Structured Command Results -> command records + scan command outputs for links/PRs/services
	for _, cmd := range ev.CommandResults {
		cmdStr := strings.TrimSpace(cmd.Command)
		if cmdStr == "" {
			continue
		}
		title := strings.TrimSpace(cmd.Title)
		if title == "" {
			title = cmdStr
			if len(title) > 64 {
				title = title[:64] + "…"
			}
		}
		props := map[string]any{
			"title":    title,
			"command":  cmdStr,
			"exitCode": cmd.ExitCode,
			"source":   "hook",
			"paneId":   paneID,
			"taskId":   taskID,
		}
		if cmd.Cwd != "" {
			props["cwd"] = cmd.Cwd
		}
		if cmd.Output != "" {
			props["description"] = CleanTerminalCapture(cmd.Output, 16)
		}
		seenKey := "cmd:" + paneID + ":" + cmdStr
		if item, ok := e.persistSignal(ctx, paneID, taskID, "command", shortID("cmd", paneID+":"+cmdStr), cmdStr, seenKey, props, nil, true); ok {
			recordItem(item)
		}
		if cmd.Output != "" {
			sub := e.ScanDetailed(ctx, paneID, taskID, cmd.Output)
			for _, it := range sub.Items {
				recordItem(it)
			}
		}
	}

	// 8. Structured Services
	for _, svc := range ev.Services {
		u := cleanURL(svc.URL)
		port := svc.Port
		if u == "" && port > 0 {
			u = fmt.Sprintf("http://localhost:%d", port)
		}
		if u == "" {
			continue
		}
		title := cmp.Or(strings.TrimSpace(svc.Title), fmt.Sprintf("Service :%d", port))
		props := map[string]any{
			"title":  title,
			"url":    u,
			"port":   port,
			"status": cmp.Or(strings.TrimSpace(svc.Status), "running"),
			"source": "hook",
			"paneId": paneID,
			"taskId": taskID,
		}
		if svc.PID > 0 {
			props["pid"] = svc.PID
		}
		if svc.Command != "" {
			props["command"] = svc.Command
		}
		seenKey := "svc:" + paneID + ":" + u
		if item, ok := e.persistSignal(ctx, paneID, taskID, "service", shortID("svc", paneID+":"+u), u, seenKey, props, nil, true); ok {
			if paneID != "" {
				_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "runs_service", item.Ref, nil)
			}
			recordItem(item)
		}
	}

	// 9. Generic Structured Artifacts
	for _, art := range ev.Artifacts {
		kind := strings.TrimSpace(art.Kind)
		format := strings.TrimSpace(art.Format)
		if art.Path != "" {
			format = cmp.Or(format, docFormat(art.Path))
		}
		if kind == "" || kind == "document" {
			if strings.TrimSpace(art.Body) == "" && (art.Path != "" || format != "" || art.Title != "") {
				checkPath := cmp.Or(strings.TrimSpace(art.Path), strings.TrimSpace(art.Title))
				kind, _ = e.fileKindForPath(ctx, checkPath, format)
				if kind == "" {
					continue
				}
			} else {
				kind = "document"
			}
		} else if kind == domain.CodeFileKind && !e.captureCodeFilesEnabled(ctx) {
			continue
		}
		val := cmp.Or(strings.TrimSpace(art.Path), strings.TrimSpace(art.URL), strings.TrimSpace(art.Title))
		if val == "" {
			continue
		}
		props := map[string]any{
			"title":  cmp.Or(strings.TrimSpace(art.Title), filepath.Base(val)),
			"source": "hook",
			"paneId": paneID,
			"taskId": taskID,
		}
		if art.Path != "" {
			props["path"] = art.Path
			props["format"] = format
			props["status"] = "captured"
			if kind == domain.CodeFileKind {
				if lang := domain.CodeLanguage(art.Path, format); lang != "" {
					props["language"] = lang
				}
			}
		}
		if art.URL != "" {
			props["url"] = art.URL
		}
		if art.Body != "" {
			props["body"] = art.Body
		}
		seenKey := kind + ":" + val
		if item, ok := e.persistSignal(ctx, paneID, taskID, kind, shortID(kindPrefix(kind), val), val, seenKey, props, nil, true); ok {
			recordItem(item)
		}
	}

	// 10. Scan user-submitted prompt for artifacts (PRs, links, docs, snippets, services)
	//     and auto-star/pin + attach them to the active project(s) unless opted out.
	//     Gate tool hooks on stepPrompt so AfterAgent/Stop echoes of `prompt` never
	//     re-star or re-pin an artifact the user manually unstarred/unpinned mid-turn.
	if strings.TrimSpace(ev.Prompt) != "" && (!ev.tool || ev.step == stepPrompt) {
		sub := e.ScanUserPrompt(ctx, paneID, taskID, ev.Prompt)
		for _, it := range sub.Items {
			recordItem(it)
		}
	}

	// 11. Scan free-text hook Summary & Response for any additional PRs/URLs/paths/snippets/questions.
	for _, textBlock := range []string{ev.Summary, ev.Response} {
		if strings.TrimSpace(textBlock) == "" {
			continue
		}
		sub := e.scan(ctx, paneID, taskID, textBlock, scanOptions{fromHook: true})
		for _, it := range sub.Items {
			recordItem(it)
		}
	}

	// 12. Event-driven turn_end git tracking & active file clash detection.
	if paneID != "" && isTurnEndHook(ev, res) {
		e.scheduleTurnGit(ctx, paneID, res.TurnID, laneID)
	}

	if paneTransition != nil && e.store.SettingBool(ctx, "rules.trigger_on_pane_idle", true) {
		e.emitTransition(ctx, *paneTransition)
	}

	return res
}

// SetTransitionHook registers an optional callback invoked when structured hooks
// transition a pane's runStatus (for example, evaluating property-transition rules).
func (e *Extractor) SetTransitionHook(fn func(context.Context, domain.PropertyTransition)) {
	e.mu.Lock()
	e.onTransition = fn
	e.mu.Unlock()
}

func (e *Extractor) emitTransition(ctx context.Context, tr domain.PropertyTransition) {
	e.mu.Lock()
	fn := e.onTransition
	e.mu.Unlock()
	if fn != nil {
		fn(ctx, tr)
	}
}

// HasRecentHook reports whether paneID received a structured hook event within the given duration.
func (e *Extractor) HasRecentHook(paneID string, within time.Duration) bool {
	if paneID == "" || within <= 0 {
		return false
	}
	e.mu.Lock()
	ts, ok := e.lastHook[paneID]
	e.mu.Unlock()
	if !ok {
		return false
	}
	return e.now().Sub(ts) <= within
}

func (e *Extractor) recordHookTime(paneID string, ts time.Time) {
	e.mu.Lock()
	e.lastHook[paneID] = ts
	e.mu.Unlock()
}

func kindPrefix(kind string) string {
	switch kind {
	case "document":
		return "doc"
	case domain.CodeFileKind:
		return "code"
	case "link":
		return "lnk"
	case "snippet":
		return "snp"
	case "question", "decision":
		return "qst"
	case "service":
		return "svc"
	case "command":
		return "cmd"
	default:
		if len(kind) >= 3 {
			return kind[:3]
		}
		return "sig"
	}
}

// moveToDecision turns the text that was read off the screen into the decision that a
// question tool now reports, so that it is not there twice.
func (e *Extractor) moveToDecision(ctx context.Context, id string) {
	ref := domain.Ref{Kind: "question", ID: id}
	if rec, err := e.store.Get(ctx, ref); err == nil && rec.Kind == ref.Kind {
		_, _ = e.store.Patch(ctx, ref, map[string]any{"kind": "decision"})
	}
}

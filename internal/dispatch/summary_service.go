package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// IsSummaryIgnored checks whether a sourceKind or specific kind:id is marked "don't care".
func IsSummaryIgnored(ctx context.Context, st *store.Store, sourceKind, sourceID string) bool {
	if st == nil {
		return false
	}
	kind := strings.ToLower(strings.TrimSpace(sourceKind))
	if kind != "" {
		if set := settingCSVSet(ctx, st, "summary.ignored_types"); set[kind] {
			return true
		}
	}
	if kind != "" && strings.TrimSpace(sourceID) != "" {
		ref := kind + ":" + strings.TrimSpace(sourceID)
		if set := settingCSVSet(ctx, st, "summary.ignored_sources"); set[strings.ToLower(ref)] {
			return true
		}
	}
	return false
}

func settingCSVSet(ctx context.Context, st *store.Store, id string) map[string]bool {
	out := map[string]bool{}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return out
	}
	for _, part := range strings.Split(rec.StringProp("value"), ",") {
		if t := strings.ToLower(strings.TrimSpace(part)); t != "" {
			out[t] = true
		}
	}
	return out
}

func updateSettingCSV(ctx context.Context, st *store.Store, id, item string, add bool) ([]string, error) {
	item = strings.ToLower(strings.TrimSpace(item))
	set := settingCSVSet(ctx, st, id)
	if add {
		if item != "" {
			set[item] = true
		}
	} else {
		delete(set, item)
	}
	list := make([]string, 0, len(set))
	for k := range set {
		list = append(list, k)
	}
	slices.Sort(list)
	joined := strings.Join(list, ",")
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: id}, "value", joined); err != nil {
		_, err = st.Upsert(ctx, "setting", id, map[string]any{"title": id, "value": joined, "category": "summary"})
		if err != nil {
			return nil, err
		}
	}
	return list, nil
}

// projectForRefs resolves the primary project ID and title attached to any of the candidate refs.
func projectForRefs(ctx context.Context, st *store.Store, refs ...domain.Ref) (string, string) {
	for _, ref := range refs {
		if ref.IsZero() {
			continue
		}
		if rec, err := st.Get(ctx, ref); err == nil {
			if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
				if proj, perr := st.Get(ctx, domain.Ref{Kind: "project", ID: pid}); perr == nil {
					return proj.ID, proj.Title()
				}
				return pid, pid
			}
		}
		for _, edge := range []string{"in_project", "projectId"} {
			rels, err := st.Related(ctx, ref, edge)
			if err != nil {
				continue
			}
			for _, rel := range rels {
				var pid string
				if rel.To.Kind == "project" {
					pid = rel.To.ID
				} else if rel.From.Kind == "project" {
					pid = rel.From.ID
				}
				if pid != "" {
					if proj, perr := st.Get(ctx, domain.Ref{Kind: "project", ID: pid}); perr == nil {
						return proj.ID, proj.Title()
					}
					return pid, pid
				}
			}
		}
	}
	return "", ""
}

// UpsertPaneSummaryReport enforces the single-unread-report-per-pane invariant:
// - If the pane (or "pane" type) is marked don't-care, returns (zero, false, nil).
// - Collects all unread turns for paneID (plus docs, links, and ALL running services for paneID).
// - If an unread summary_report already exists for paneID, updates it IN PLACE.
// - Once a report is marked read, it stays frozen; new unread turns create a brand-new report.
func UpsertPaneSummaryReport(ctx context.Context, st *store.Store, paneID string) (domain.Record, bool, error) {
	if st == nil || strings.TrimSpace(paneID) == "" {
		return domain.Record{}, false, nil
	}
	if IsSummaryIgnored(ctx, st, "pane", paneID) {
		return domain.Record{}, false, nil
	}

	paneRec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil {
		paneRec = domain.Record{ID: paneID, Kind: "pane", Props: map[string]any{"title": paneID, "runStatus": "idle"}}
	}

	allTurns, _ := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}})
	var unreadTurns []domain.Record
	for _, t := range allTurns {
		if t.BoolProp("unread") {
			unreadTurns = append(unreadTurns, t)
		}
	}

	allDocs, _ := st.List(ctx, domain.Query{Kind: "document", Filters: map[string]string{"paneId": paneID}})
	allLinks, _ := st.List(ctx, domain.Query{Kind: "link", Filters: map[string]string{"paneId": paneID}})
	allSvcs, _ := st.List(ctx, domain.Query{Kind: "service", Filters: map[string]string{"paneId": paneID}})
	var runningSvcs []domain.Record
	for _, svc := range allSvcs {
		if strings.EqualFold(svc.StringProp("status"), "running") {
			runningSvcs = append(runningSvcs, svc)
		}
	}

	if len(unreadTurns) == 0 && len(runningSvcs) == 0 {
		return domain.Record{}, false, nil
	}

	taskID := paneRec.StringProp("taskId")
	if taskID == "" && len(unreadTurns) > 0 {
		taskID = unreadTurns[0].StringProp("taskId")
	}
	taskTitle := ""
	if taskID != "" {
		if tk, terr := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); terr == nil {
			taskTitle = tk.Title()
		}
	}
	projID, projTitle := projectForRefs(ctx, st, paneRec.Ref(), domain.Ref{Kind: "task", ID: taskID})

	out := domain.BuildPaneSummaryReport(domain.PaneSummaryInput{
		Pane:            paneRec,
		Turns:           unreadTurns,
		Documents:       allDocs,
		Links:           allLinks,
		RunningServices: runningSvcs,
		TaskTitle:       taskTitle,
		ProjectTitle:    projTitle,
	})

	// Locate existing UNREAD report for this pane (never mutate a report already marked read!)
	reports, _ := st.List(ctx, domain.Query{Kind: "summary_report"})
	var existingUnread *domain.Record
	for i := range reports {
		r := reports[i]
		if r.StringProp("sourceKind") == "pane" && r.StringProp("sourceId") == paneID && !r.BoolProp("read") {
			existingUnread = &r
			break
		}
	}

	props := map[string]any{
		"title":        out.Title,
		"sourceKind":   "pane",
		"sourceId":     paneID,
		"paneId":       paneID,
		"taskId":       taskID,
		"projectId":    projID,
		"read":         false,
		"outline":      out.Outline,
		"body":         out.Body,
		"turnIds":      out.TurnIDs,
		"turnCount":    len(out.TurnIDs),
		"docCount":     out.DocCount,
		"linkCount":    out.LinkCount,
		"serviceCount": out.ServiceCount,
		"links":        out.Links,
	}

	var saved domain.Record
	if existingUnread != nil {
		props["updatedCount"] = existingUnread.IntProp("updatedCount") + 1
		saved, err = st.Patch(ctx, existingUnread.Ref(), props)
	} else {
		props["updatedCount"] = 1
		saved, err = st.Create(ctx, "summary_report", "", props)
	}
	if err != nil {
		return domain.Record{}, false, err
	}

	// Wire graph links so Dots and Show pages stay 100% connected
	_, _ = st.Relate(ctx, saved.Ref(), "summarizes", paneRec.Ref(), nil)
	if taskID != "" {
		_, _ = st.Relate(ctx, saved.Ref(), "about", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	if projID != "" {
		_, _ = st.Relate(ctx, saved.Ref(), "in_project", domain.Ref{Kind: "project", ID: projID}, nil)
	}
	for _, tid := range out.TurnIDs {
		_, _ = st.Relate(ctx, saved.Ref(), "includes_turn", domain.Ref{Kind: "turn", ID: tid}, nil)
	}
	for _, svc := range runningSvcs {
		_, _ = st.Relate(ctx, saved.Ref(), "tracks_service", svc.Ref(), nil)
	}
	return saved, true, nil
}

// UpsertRecordSummaryReport creates or updates-in-place an unread summary_report for a PR, question, etc.
func UpsertRecordSummaryReport(ctx context.Context, st *store.Store, rec domain.Record) (domain.Record, bool, error) {
	if st == nil || rec.ID == "" || rec.Kind == "" {
		return domain.Record{}, false, nil
	}
	if IsSummaryIgnored(ctx, st, rec.Kind, rec.ID) {
		return domain.Record{}, false, nil
	}
	taskID := rec.StringProp("taskId")
	taskTitle := ""
	if taskID != "" {
		if tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			taskTitle = tk.Title()
		}
	}
	projID, projTitle := projectForRefs(ctx, st, rec.Ref(), domain.Ref{Kind: "task", ID: taskID})
	out := domain.BuildRecordSummaryReport(rec, projTitle, taskTitle)

	reports, _ := st.List(ctx, domain.Query{Kind: "summary_report"})
	var existingUnread *domain.Record
	for i := range reports {
		r := reports[i]
		if r.StringProp("sourceKind") == rec.Kind && r.StringProp("sourceId") == rec.ID && !r.BoolProp("read") {
			existingUnread = &r
			break
		}
	}
	props := map[string]any{
		"title":      out.Title,
		"sourceKind": rec.Kind,
		"sourceId":   rec.ID,
		"paneId":     rec.StringProp("paneId"),
		"taskId":     taskID,
		"projectId":  projID,
		"read":       false,
		"outline":    out.Outline,
		"body":       out.Body,
		"links":      out.Links,
	}
	var saved domain.Record
	var err error
	if existingUnread != nil {
		props["updatedCount"] = existingUnread.IntProp("updatedCount") + 1
		saved, err = st.Patch(ctx, existingUnread.Ref(), props)
	} else {
		props["updatedCount"] = 1
		saved, err = st.Create(ctx, "summary_report", "", props)
	}
	if err != nil {
		return domain.Record{}, false, err
	}
	_, _ = st.Relate(ctx, saved.Ref(), "summarizes", rec.Ref(), nil)
	if taskID != "" {
		_, _ = st.Relate(ctx, saved.Ref(), "about", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	if projID != "" {
		_, _ = st.Relate(ctx, saved.Ref(), "in_project", domain.Ref{Kind: "project", ID: projID}, nil)
	}
	return saved, true, nil
}

// MarkSummaryRead marks a summary_report read (or unread). When marked read, it freezes
// the report in place and marks all included turns as read (`unread = false`) so future
// turns generate a brand-new summary report.
func MarkSummaryRead(ctx context.Context, st *store.Store, reportID string, read bool) (domain.Record, int, error) {
	ref := domain.Ref{Kind: "summary_report", ID: reportID}
	rec, err := st.Get(ctx, ref)
	if err != nil {
		return domain.Record{}, 0, err
	}
	patch := map[string]any{"read": read}
	if read {
		patch["readAt"] = time.Now().UTC().Format(time.RFC3339)
	} else {
		patch["readAt"] = ""
	}
	updated, err := st.Patch(ctx, ref, patch)
	if err != nil {
		return domain.Record{}, 0, err
	}
	turnsMarked := 0
	if read {
		for _, tid := range extractStringSlice(rec.Props["turnIds"]) {
			if _, perr := st.SetProperty(ctx, domain.Ref{Kind: "turn", ID: tid}, "unread", false); perr == nil {
				turnsMarked++
			}
		}
		// Also mark any unread turns currently on the same pane that were created at or before updated.UpdatedAt
		if pid := rec.StringProp("paneId"); pid != "" && rec.StringProp("sourceKind") == "pane" {
			turns, _ := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": pid}})
			seen := map[string]bool{}
			for _, tid := range extractStringSlice(rec.Props["turnIds"]) {
				seen[tid] = true
			}
			for _, t := range turns {
				if !seen[t.ID] && t.BoolProp("unread") && !t.CreatedAt.After(updated.UpdatedAt.Add(time.Second)) {
					if _, perr := st.SetProperty(ctx, t.Ref(), "unread", false); perr == nil {
						turnsMarked++
					}
				}
			}
		}
	}
	return updated, turnsMarked, nil
}

// RunTodaySweep sweeps unswept turns created or updated today (each finished turn processed
// strictly once — never re-sweeping already-swept done turns and skipping sweep-originated
// records to prevent infinite loops), refreshes unread pane summaries, and generates concise
// Today progress updates + detailed step-by-step checklists for every Today task.
func RunTodaySweep(ctx context.Context, st *store.Store, now time.Time) (map[string]any, error) {
	if st == nil {
		return nil, errors.New("store is required")
	}
	today := now.Local().Format("2006-01-02")
	dayStart := time.Date(now.Local().Year(), now.Local().Month(), now.Local().Day(), 0, 0, 0, 0, now.Local().Location())

	allTurns, _ := st.List(ctx, domain.Query{Kind: "turn"})
	panesTouched := map[string]bool{}
	sweptTurns := 0
	skippedAlreadySwept := 0

	for _, tr := range allTurns {
		// Anti-infinite-loop guard: never process turns created by the sweep itself.
		if tr.StringProp("source") == "today-sweep" || tr.HasTag("today-sweep") {
			continue
		}
		// Only inspect turns created or updated today.
		if tr.CreatedAt.Before(dayStart) && tr.UpdatedAt.Before(dayStart) {
			continue
		}
		// Already processed once today -> never re-process!
		if tr.StringProp("sweptDate") == today {
			skippedAlreadySwept++
			continue
		}
		status := strings.ToLower(strings.TrimSpace(tr.StringProp("status")))
		isFinished := status == "done" || status == "answered" || status == "failed" || status == "idle"
		// Ensure turn has a concise summary if empty
		patch := map[string]any{}
		if strings.TrimSpace(tr.StringProp("summary")) == "" {
			if sum := domain.BuildTurnSummary(tr, nil); sum != "" {
				patch["summary"] = sum
			}
		}
		if isFinished {
			patch["sweptDate"] = today
		}
		if len(patch) > 0 {
			_, _ = st.Patch(ctx, tr.Ref(), patch)
		}
		if pid := tr.StringProp("paneId"); pid != "" {
			panesTouched[pid] = true
		}
		sweptTurns++
	}

	reportsUpdated := 0
	for pid := range panesTouched {
		if _, ok, _ := UpsertPaneSummaryReport(ctx, st, pid); ok {
			reportsUpdated++
		}
	}

	// Refresh concise Today progress updates + detailed checklist docs for every task on Today's list!
	allTasks, _ := st.List(ctx, domain.Query{Kind: "task"})
	allPanes, _ := st.List(ctx, domain.Query{Kind: "pane"})
	allQuestions, _ := st.List(ctx, domain.Query{Kind: "question"})
	allServices, _ := st.List(ctx, domain.Query{Kind: "service"})

	todayTasksUpdated := 0
	for _, tk := range allTasks {
		if tk.StringProp("todayDate") != today {
			continue
		}
		var tkPanes, tkTurns, tkQs, tkSvcs []domain.Record
		paneSet := map[string]bool{}
		for _, p := range allPanes {
			if p.StringProp("taskId") == tk.ID {
				tkPanes = append(tkPanes, p)
				paneSet[p.ID] = true
			}
		}
		for _, tr := range allTurns {
			if tr.StringProp("taskId") == tk.ID || paneSet[tr.StringProp("paneId")] {
				tkTurns = append(tkTurns, tr)
			}
		}
		for _, q := range allQuestions {
			if q.StringProp("taskId") == tk.ID || paneSet[q.StringProp("paneId")] {
				tkQs = append(tkQs, q)
			}
		}
		for _, svc := range allServices {
			if svc.StringProp("taskId") == tk.ID || paneSet[svc.StringProp("paneId")] {
				tkSvcs = append(tkSvcs, svc)
			}
		}

		prog := domain.BuildTodayTaskProgress(tk, tkPanes, tkTurns, tkQs, tkSvcs)
		docID := "doc-today-" + tk.ID
		docRec, derr := st.Upsert(ctx, "document", docID, map[string]any{
			"title":   "Today Checklist · " + tk.Title(),
			"format":  "md",
			"status":  prog.Health,
			"taskId":  tk.ID,
			"body":    prog.ChecklistMarkdown,
			"summary": prog.StatusLine,
		})
		if derr == nil {
			_, _ = st.Relate(ctx, tk.Ref(), "has_checklist", docRec.Ref(), nil)
		}
		_, _ = st.Patch(ctx, tk.Ref(), map[string]any{
			"todayHealth":         prog.Health,
			"todayProgress":       prog.StatusLine,
			"todayBlockedOn":      prog.BlockedOn,
			"todayUserActions":    prog.UserActions,
			"todayAgentActions":   prog.AgentActions,
			"todayChecklistDocId": docID,
			"todayCheckedAt":      now.UTC().Format(time.RFC3339),
		})
		todayTasksUpdated++
	}

	return map[string]any{
		"date":                today,
		"sweptTurns":          sweptTurns,
		"skippedAlreadySwept": skippedAlreadySwept,
		"reportsUpdated":      reportsUpdated,
		"todayTasksUpdated":   todayTasksUpdated,
	}, nil
}

func (d *Dispatcher) dispatchSummaryAndServiceAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "service.create":
		title := strArg(args, "title")
		url := strArg(args, "url")
		port := intArg(args, "port")
		pid := intArg(args, "pid")
		if title == "" {
			if port > 0 {
				title = fmt.Sprintf("Service :%d", port)
			} else {
				title = cmp.Or(url, "Local Service")
			}
		}
		paneID := strArg(args, "paneId")
		taskID := strArg(args, "taskId")
		projID := strArg(args, "projectId")
		rec, err := d.store.Create(ctx, "service", strArg(args, "id"), map[string]any{
			"title":     title,
			"url":       url,
			"port":      port,
			"pid":       pid,
			"command":   strArg(args, "command"),
			"status":    cmp.Or(strArg(args, "status"), "running"),
			"paneId":    paneID,
			"taskId":    taskID,
			"projectId": projID,
		})
		if err != nil {
			return Result{}, err
		}
		if paneID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "runs_service", rec.Ref(), nil)
			_, _, _ = UpsertPaneSummaryReport(ctx, d.store, paneID)
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "has_artifact", rec.Ref(), nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(projID), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Registered service %s (%s)", rec.Title(), cmp.Or(url, "running")), Data: rec}, nil

	case "service.list":
		rows, err := d.store.List(ctx, domain.Query{Kind: "service"})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d service(s)", len(rows)), Data: rows}, nil

	case "service.stop":
		id := strArg(args, "id")
		if id == "" {
			return Result{}, errors.New("id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "service", ID: id})
		if err != nil {
			return Result{}, err
		}
		if pid := rec.IntProp("pid"); pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "status", "stopped")
		if err != nil {
			return Result{}, err
		}
		if paneID := rec.StringProp("paneId"); paneID != "" {
			_, _, _ = UpsertPaneSummaryReport(ctx, d.store, paneID)
		}
		return Result{ActionID: actionID, Message: "Stopped service " + updated.Title(), Data: updated}, nil

	case "service.ask_stop":
		id := strArg(args, "id")
		if id == "" {
			return Result{}, errors.New("id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "service", ID: id})
		if err != nil {
			return Result{}, err
		}
		paneID := rec.StringProp("paneId")
		if paneID == "" {
			return Result{}, fmt.Errorf("service %s has no owning pane", rec.Title())
		}
		prompt := fmt.Sprintf("Please stop the running service %s (%s) and confirm once it has stopped.", rec.Title(), cmp.Or(rec.StringProp("url"), rec.StringProp("command")))
		if d.mux != nil {
			if err := d.mux.SendLine(paneID, prompt, true); err != nil {
				return Result{}, fmt.Errorf("send stop request to pane %s: %w", paneID, err)
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Asked pane %s to stop %s", paneID, rec.Title()), Data: rec}, nil

	case "service.open":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "service", ID: id})
		if err != nil {
			return Result{}, err
		}
		url := strings.TrimSpace(rec.StringProp("url"))
		if url == "" {
			return Result{}, fmt.Errorf("service %s has no URL", rec.Title())
		}
		openExternalAsync(url)
		return Result{ActionID: actionID, Message: "Opened " + url, Data: rec}, nil

	case "summary.refresh":
		paneID := strArg(args, "paneId")
		if paneID != "" {
			rec, ok, err := UpsertPaneSummaryReport(ctx, d.store, paneID)
			if err != nil {
				return Result{}, err
			}
			if !ok {
				return Result{ActionID: actionID, Message: "No unread summary updates for pane " + paneID}, nil
			}
			return Result{ActionID: actionID, Message: "Updated summary report " + rec.Title(), Data: rec}, nil
		}
		// Refresh all panes with unread turns or running services, plus open PRs
		panes, _ := d.store.List(ctx, domain.Query{Kind: "pane"})
		count := 0
		for _, p := range panes {
			if _, ok, _ := UpsertPaneSummaryReport(ctx, d.store, p.ID); ok {
				count++
			}
		}
		prs, _ := d.store.List(ctx, domain.Query{Kind: "pr"})
		for _, pr := range prs {
			if pr.StringProp("status") == "open" {
				if _, ok, _ := UpsertRecordSummaryReport(ctx, d.store, pr); ok {
					count++
				}
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Refreshed %d summary report(s)", count)}, nil

	case "summary.mark_read", "summary.toggle_read":
		id := strArg(args, "id")
		if id == "" {
			return Result{}, errors.New("id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "summary_report", ID: id})
		if err != nil {
			return Result{}, err
		}
		targetRead := true
		if actionID == "summary.toggle_read" {
			targetRead = !rec.BoolProp("read")
		}
		updated, turnsMarked, err := MarkSummaryRead(ctx, d.store, id, targetRead)
		if err != nil {
			return Result{}, err
		}
		if targetRead {
			return Result{ActionID: actionID, Message: fmt.Sprintf("Marked read: %s (%d turn(s) marked read)", updated.Title(), turnsMarked), Data: updated}, nil
		}
		return Result{ActionID: actionID, Message: "Marked unread: " + updated.Title(), Data: updated}, nil

	case "summary.dont_care", "summary.care":
		addIgnore := actionID == "summary.dont_care"
		scope := strings.ToLower(strings.TrimSpace(strArg(args, "scope")))
		sourceKind := strings.ToLower(strings.TrimSpace(strArg(args, "sourceKind")))
		sourceID := strings.TrimSpace(strArg(args, "sourceId"))
		if id := strArg(args, "id"); id != "" && sourceKind == "" {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "summary_report", ID: id}); err == nil {
				sourceKind = rec.StringProp("sourceKind")
				sourceID = rec.StringProp("sourceId")
			}
		}
		if sourceKind == "" {
			return Result{}, errors.New("sourceKind or id is required")
		}
		settingID := "summary.ignored_types"
		val := sourceKind
		if scope == "source" && sourceID != "" {
			settingID = "summary.ignored_sources"
			val = sourceKind + ":" + sourceID
		}
		list, err := updateSettingCSV(ctx, d.store, settingID, val, addIgnore)
		if err != nil {
			return Result{}, err
		}
		verb := "Ignored (don't care)"
		if !addIgnore {
			verb = "Re-enabled"
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s in summaries", verb, val), Data: list}, nil

	case "today.sweep":
		res, err := RunTodaySweep(ctx, d.store, time.Now())
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message: fmt.Sprintf("Today sweep: %d turn(s) swept, %d skipped, %d report(s), %d Today task(s) updated",
				res["sweptTurns"], res["skippedAlreadySwept"], res["reportsUpdated"], res["todayTasksUpdated"]),
			Data: res,
		}, nil
	}
	return Result{}, fmt.Errorf("unknown summary/service action %q", actionID)
}

func extractStringSlice(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(domain.FormatValue(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

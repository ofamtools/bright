package dispatch

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

// OutgoingAutoTagResult reports the immediate heuristic summary and semantic tags applied
// when an outgoing prompt is sent to an agent.
type OutgoingAutoTagResult struct {
	PromptSummary string
	Tags          []string
	TaggedRefs    []domain.Ref
	Skipped       bool
}

func settingBool(ctx context.Context, st *store.Store, id string, defaultVal bool) bool {
	if st == nil {
		return defaultVal
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return defaultVal
	}
	v, ok := rec.Prop("value")
	if !ok || v == nil {
		return defaultVal
	}
	return domain.Truthy(v)
}

// IsSummaryIgnored checks whether a sourceKind or specific kind:id is marked "don't care".
func IsSummaryIgnored(ctx context.Context, st *store.Store, sourceKind, sourceID string) bool {
	if st == nil {
		return false
	}
	kind := strings.ToLower(strings.TrimSpace(sourceKind))
	if kind != "" && settingCSVSet(ctx, st, "summary.ignored_types")[kind] {
		return true
	}
	if kind != "" && strings.TrimSpace(sourceID) != "" {
		return settingCSVSet(ctx, st, "summary.ignored_sources")[strings.ToLower(kind+":"+strings.TrimSpace(sourceID))]
	}
	return false
}

func settingCSVSet(ctx context.Context, st *store.Store, id string) map[string]bool {
	out := map[string]bool{}
	val, ok := settingString(ctx, st, id)
	if !ok {
		return out
	}
	for _, part := range strings.Split(val, ",") {
		if t := strings.ToLower(strings.TrimSpace(part)); t != "" {
			out[t] = true
		}
	}
	return out
}

func updateSettingCSV(ctx context.Context, st *store.Store, id, item string, add bool) ([]string, error) {
	item = strings.ToLower(strings.TrimSpace(item))
	set := settingCSVSet(ctx, st, id)
	if add && item != "" {
		set[item] = true
	} else if !add {
		delete(set, item)
	}
	list := make([]string, 0, len(set))
	for k := range set {
		list = append(list, k)
	}
	slices.Sort(list)
	joined := strings.Join(list, ",")
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: id}, "value", joined); err != nil {
		if _, err = st.Upsert(ctx, "setting", id, map[string]any{"title": id, "value": joined, "category": "summary"}); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func collectExistingTagNames(ctx context.Context, st *store.Store) []string {
	if st == nil {
		return nil
	}
	recs := listKind(ctx, st, "tag")
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		if name := domain.NormalizeTagName(cmp.Or(r.StringProp("name"), r.ID)); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func autoTagColor(name string) string {
	palette := []string{"cyan", "amber", "emerald", "violet", "blue", "pink", "magenta", "rose"}
	sum := 0
	for _, r := range name {
		sum += int(r)
	}
	return palette[sum%len(palette)]
}

func ensureTagRecordInStore(ctx context.Context, st *store.Store, name string) (domain.Record, error) {
	norm := domain.NormalizeTagName(name)
	if norm == "" {
		return domain.Record{}, nil
	}
	slug := tagSlugID(norm)
	for _, tg := range listKind(ctx, st, "tag") {
		if strings.EqualFold(tg.StringProp("name"), norm) || strings.EqualFold(tg.ID, norm) || strings.EqualFold(tg.ID, slug) {
			return tg, nil
		}
	}
	return st.Upsert(ctx, "tag", slug, map[string]any{
		"name":  norm,
		"color": autoTagColor(norm),
	})
}

// mergeTagsIntoRecord appends new unique tags to ref without removing any existing tags,
// ensuring each new semantic tag also has a canonical tag record and tagged edge.
func mergeTagsIntoRecord(ctx context.Context, st *store.Store, ref domain.Ref, tags []string) ([]string, bool) {
	if st == nil || ref.IsZero() || len(tags) == 0 {
		return nil, false
	}
	rec, err := st.Get(ctx, ref)
	if err != nil {
		return nil, false
	}
	existing := rec.Tags()
	merged, changed := domain.MergeRecordTags(existing, tags)
	if !changed {
		return merged, false
	}
	existingLower := make(map[string]bool, len(existing))
	for _, t := range existing {
		existingLower[strings.ToLower(t)] = true
	}
	for _, raw := range tags {
		norm := domain.NormalizeTagName(raw)
		if norm == "" || existingLower[strings.ToLower(norm)] {
			continue
		}
		if tgRec, terr := ensureTagRecordInStore(ctx, st, norm); terr == nil && tgRec.ID != "" {
			_, _ = st.Relate(ctx, ref, "tagged", tgRec.Ref(), nil)
		}
	}
	if _, err := st.SetProperty(ctx, ref, "tags", merged); err != nil {
		return existing, false
	}
	return merged, true
}

func isActiveLaneStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "merged", "cancelled":
		return false
	default:
		return true
	}
}

// FindActiveLanesForTurn returns deduplicated lane IDs linked to a turn via explicit laneId,
// linked taskId, or paneId (filtering out completed/merged/cancelled lanes when activeOnly is true).
func FindActiveLanesForTurn(ctx context.Context, st *store.Store, taskID, paneID, explicitLaneID string) []string {
	return findLinkedLaneIDs(ctx, st, taskID, paneID, explicitLaneID, true)
}

func findLinkedLaneIDs(ctx context.Context, st *store.Store, taskID, paneID, explicitLaneID string, activeOnly bool) []string {
	if st == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	addIfEligible := func(lane domain.Record) {
		if lane.ID == "" || seen[lane.ID] {
			return
		}
		if activeOnly && !isActiveLaneStatus(domain.LaneStatus(lane)) {
			return
		}
		seen[lane.ID] = true
		out = append(out, lane.ID)
	}

	allLanes := listKind(ctx, st, "lane")
	byID := make(map[string]domain.Record, len(allLanes))
	for _, l := range allLanes {
		byID[l.ID] = l
	}
	if lid := strings.TrimSpace(explicitLaneID); lid != "" {
		if l, ok := byID[lid]; ok {
			addIfEligible(l)
		} else if rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: lid}); err == nil {
			addIfEligible(rec)
		}
	}
	for _, l := range allLanes {
		if (taskID != "" && l.StringProp("taskId") == taskID) ||
			(paneID != "" && (l.StringProp("paneId") == paneID || l.StringProp("orchestratorPaneId") == paneID)) {
			addIfEligible(l)
		}
	}
	for _, ref := range []domain.Ref{{Kind: "task", ID: taskID}, {Kind: "pane", ID: paneID}} {
		if ref.IsZero() {
			continue
		}
		rels, _ := st.Related(ctx, ref, "")
		for _, rel := range rels {
			other := rel.To
			if other == ref {
				other = rel.From
			}
			if other.Kind != "lane" {
				continue
			}
			if l, ok := byID[other.ID]; ok {
				addIfEligible(l)
			} else if rec, err := st.Get(ctx, other); err == nil {
				addIfEligible(rec)
			}
		}
	}
	slices.Sort(out)
	return out
}

func collectLaneScope(ctx context.Context, st *store.Store, targetID string) (scopeData, error) {
	lane, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: targetID})
	if err != nil {
		return scopeData{}, err
	}
	var linkedTasks, linkedPanes []string
	rels, _ := st.Related(ctx, lane.Ref(), "")
	for _, rel := range rels {
		other := rel.To
		if other == lane.Ref() {
			other = rel.From
		}
		switch other.Kind {
		case "task":
			linkedTasks = append(linkedTasks, other.ID)
		case "pane":
			linkedPanes = append(linkedPanes, other.ID)
		}
	}
	refCandidates := []domain.Ref{lane.Ref()}
	primaryTaskID := strings.TrimSpace(lane.StringProp("taskId"))
	if primaryTaskID == "" && len(linkedTasks) > 0 {
		primaryTaskID = linkedTasks[0]
	}
	primaryPaneID := strings.TrimSpace(lane.StringProp("paneId"))
	if primaryPaneID == "" && len(linkedPanes) > 0 {
		primaryPaneID = linkedPanes[0]
	}
	if primaryTaskID != "" {
		refCandidates = append(refCandidates, domain.Ref{Kind: "task", ID: primaryTaskID})
	}
	if primaryPaneID != "" {
		refCandidates = append(refCandidates, domain.Ref{Kind: "pane", ID: primaryPaneID})
	}
	projID, projTitle := projectForRefs(ctx, st, refCandidates...)
	in := domain.AssembleLaneSummaryInput(lane, projTitle, linkedTasks, linkedPanes,
		listKind(ctx, st, "lane"), listKind(ctx, st, "task"), listKind(ctx, st, "pane"),
		listKind(ctx, st, "turn"), listKind(ctx, st, "document"), listKind(ctx, st, "link"), listKind(ctx, st, "service"))
	cwd := strings.TrimSpace(lane.StringProp("cwd"))
	if cwd == "" && len(in.Panes) > 0 {
		cwd = in.Panes[0].StringProp("cwd")
	}
	if cwd == "" && len(in.Tasks) > 0 {
		cwd = in.Tasks[0].StringProp("cwd")
	}
	return scopeData{
		targetRef: lane.Ref(), targetTitle: cmp.Or(lane.Title(), lane.ID),
		paneID: primaryPaneID, taskID: primaryTaskID, laneID: lane.ID, projectID: projID, cwd: cwd,
		heuristic: domain.BuildLaneSummaryReport(in), contextText: domain.RenderLaneSummaryContext(in),
		runningSvcs: in.RunningServices,
	}, nil
}

// applySummaryAutoTags non-destructively merges semantic tags onto the summary report,
// the summarized target record, and (for turn/pane scopes) linked task and active lanes.
func applySummaryAutoTags(ctx context.Context, st *store.Store, reportRef domain.Ref, sd scopeData, tags []string) []string {
	semantic := domain.FilterSemanticTags(tags)
	if st == nil || len(semantic) == 0 {
		return nil
	}
	for _, t := range semantic {
		_, _ = ensureTagRecordInStore(ctx, st, t)
	}
	if !reportRef.IsZero() {
		mergeTagsIntoRecord(ctx, st, reportRef, semantic)
	}
	if !sd.targetRef.IsZero() {
		mergeTagsIntoRecord(ctx, st, sd.targetRef, semantic)
	}
	if sd.targetRef.Kind == domain.SummaryScopeTurn || sd.targetRef.Kind == domain.SummaryScopePane {
		if sd.taskID != "" {
			mergeTagsIntoRecord(ctx, st, domain.Ref{Kind: "task", ID: sd.taskID}, semantic)
		}
		for _, lid := range findLinkedLaneIDs(ctx, st, sd.taskID, sd.paneID, sd.laneID, true) {
			mergeTagsIntoRecord(ctx, st, domain.Ref{Kind: "lane", ID: lid}, semantic)
		}
	}
	return semantic
}

// UpsertTaskSummaryReportHeuristic refreshes a task's unread summary report deterministically
// without spawning an extra headless agent process.
func UpsertTaskSummaryReportHeuristic(ctx context.Context, st *store.Store, taskID string) (domain.Record, bool, error) {
	if st == nil || strings.TrimSpace(taskID) == "" {
		return domain.Record{}, false, nil
	}
	res, err := Summarize(ctx, st, SummaryRequest{
		Scope: domain.SummaryScopeTask, TargetID: taskID, Mode: domain.SummaryModeHeuristic,
	})
	if err != nil || res.Skipped || res.Report.ID == "" {
		return domain.Record{}, false, err
	}
	return res.Report, true, nil
}

// UpsertLaneSummaryReportHeuristic refreshes a lane's unread summary report deterministically
// without spawning an extra headless agent process.
func UpsertLaneSummaryReportHeuristic(ctx context.Context, st *store.Store, laneID string) (domain.Record, bool, error) {
	if st == nil || strings.TrimSpace(laneID) == "" {
		return domain.Record{}, false, nil
	}
	res, err := Summarize(ctx, st, SummaryRequest{
		Scope: domain.SummaryScopeLane, TargetID: laneID, Mode: domain.SummaryModeHeuristic,
	})
	if err != nil || res.Skipped || res.Report.ID == "" {
		return domain.Record{}, false, err
	}
	return res.Report, true, nil
}

// AutoTagAndSummarizeOutgoing runs a fast, non-blocking heuristic pass whenever an outgoing
// prompt is sent to an agent (via task.send_prompt, pane.send, or turn.reply).
// It records a concise promptSummary on the outgoing turn (without clobbering turn.summary so
// incoming turn-completion auto-summarization still fires) and non-destructively merges
// inferred semantic tags onto the turn, linked task, and active lanes.
func AutoTagAndSummarizeOutgoing(ctx context.Context, st *store.Store, turnID, taskID, paneID string) OutgoingAutoTagResult {
	if st == nil {
		return OutgoingAutoTagResult{Skipped: true}
	}
	cfg := LoadSummaryConfig(ctx, st)
	if cfg.Mode == domain.SummaryModeOff || (!cfg.AutoTag && !cfg.AutoSummarize) {
		return OutgoingAutoTagResult{Skipped: true}
	}

	var turnRec domain.Record
	hasTurn := false
	if tid := strings.TrimSpace(turnID); tid != "" {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: tid}); err == nil {
			turnRec, hasTurn = rec, true
			taskID = cmp.Or(strings.TrimSpace(taskID), rec.StringProp("taskId"))
			paneID = cmp.Or(strings.TrimSpace(paneID), rec.StringProp("paneId"))
		}
	}
	laneID := ""
	if hasTurn {
		laneID = turnRec.StringProp("laneId")
	}
	if pid := strings.TrimSpace(paneID); pid != "" {
		if paneRec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: pid}); err == nil {
			taskID = cmp.Or(strings.TrimSpace(taskID), paneRec.StringProp("taskId"))
			laneID = cmp.Or(laneID, paneRec.StringProp("laneId"))
		}
	}
	taskTitle := ""
	if tkID := strings.TrimSpace(taskID); tkID != "" {
		if tkRec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: tkID}); err == nil {
			taskTitle = tkRec.Title()
			laneID = cmp.Or(laneID, tkRec.StringProp("laneId"))
		}
	}

	promptText := ""
	if hasTurn {
		promptText = strings.TrimSpace(turnRec.StringProp("prompt"))
	}
	if promptText == "" {
		promptText = taskTitle
	}
	if promptText == "" {
		return OutgoingAutoTagResult{Skipped: true}
	}

	var out OutgoingAutoTagResult
	if cfg.AutoSummarize {
		out.PromptSummary = domain.BuildOutgoingPromptSummary(promptText)
		if hasTurn && out.PromptSummary != "" && strings.TrimSpace(turnRec.StringProp("promptSummary")) == "" {
			_, _ = st.SetProperty(ctx, turnRec.Ref(), "promptSummary", out.PromptSummary)
		}
	}

	if cfg.AutoTag {
		existingTags := collectExistingTagNames(ctx, st)
		inferred := domain.FilterSemanticTags(domain.InferHeuristicTags(taskTitle, promptText, existingTags))
		if len(inferred) > 0 {
			for _, t := range inferred {
				_, _ = ensureTagRecordInStore(ctx, st, t)
			}
			out.Tags = inferred
			if hasTurn {
				if _, changed := mergeTagsIntoRecord(ctx, st, turnRec.Ref(), inferred); changed {
					out.TaggedRefs = append(out.TaggedRefs, turnRec.Ref())
				}
			}
			if tkID := strings.TrimSpace(taskID); tkID != "" {
				ref := domain.Ref{Kind: "task", ID: tkID}
				if _, changed := mergeTagsIntoRecord(ctx, st, ref, inferred); changed {
					out.TaggedRefs = append(out.TaggedRefs, ref)
				}
			}
			for _, lid := range findLinkedLaneIDs(ctx, st, taskID, paneID, laneID, true) {
				ref := domain.Ref{Kind: "lane", ID: lid}
				if _, changed := mergeTagsIntoRecord(ctx, st, ref, inferred); changed {
					out.TaggedRefs = append(out.TaggedRefs, ref)
				}
			}
		}
	}
	return out
}

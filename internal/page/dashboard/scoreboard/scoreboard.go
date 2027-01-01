// Package scoreboard builds the top Dashboard scoreboard tiles from a frozen snapshot.
package scoreboard

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// UnreadCounts holds the Dashboard Unread box breakdown so the unread tile matches it exactly.
type UnreadCounts struct{ Total, Agents, Pages, Questions, Links int }

// LegacyCounts carries list-derived counts used only when ui.dashboard_scoreboard_mode == "legacy".
type LegacyCounts struct {
	PaneNeedsYou, AgentNeedsYou, AgentRunning, AgentUnread int
	QuestionUnread, QuestionOpen, FlowsActive              int
	HasAgentTasks                                          bool
	OpenTasks, LivePaneCount                               int
}

// Input holds the pre-read snapshot and derived inputs needed to build the top scoreboard.
type Input struct {
	Snap          page.Snapshot
	LivePanes     []domain.Record
	ActiveFlows   []board.ActiveFlow
	Calls         []domain.AICall
	Unread        UnreadCounts
	UnreadVisible bool
	Found         func(title string, more ...string) bool
	Legacy        LegacyCounts
}

// Build returns the Dashboard top scoreboard tiles according to ui.dashboard_scoreboard_mode
// (default "active") and ui.dashboard_scoreboard_tiles.
func Build(in Input) []board.Gauge {
	if strings.EqualFold(settingString(in.Snap, domain.DashboardScoreboardModeSetting), domain.DashboardScoreboardLegacy) {
		return buildLegacy(in)
	}
	builders := map[string]func(Input) board.Gauge{
		"panes": panesTile, "tasks": tasksTile, "lanes": lanesTile, "pipelines": pipelinesTile,
		"releases": releasesTile, "helpers": helpersTile, "decisions": decisionsTile, "unread": unreadTile,
	}
	tiles := domain.ParseDashboardScoreboardTiles(settingString(in.Snap, domain.DashboardScoreboardTilesSetting))
	out := make([]board.Gauge, 0, len(tiles))
	for _, key := range tiles {
		if build, ok := builders[key]; ok {
			out = append(out, build(in))
		}
	}
	return out
}

func panesTile(in Input) board.Gauge {
	childPaneIDs, seenSub := map[string]bool{}, map[string]bool{}
	activeSubs, subNeeds := 0, 0
	if roster, ok := in.Snap.(page.SubagentRoster); ok {
		for _, sub := range roster.ActiveSubagents() {
			if (sub.State != "" && !sub.State.Active()) || (sub.ChildPaneID != "" && in.Snap != nil && !in.Snap.PaneAlive(sub.ChildPaneID)) {
				continue
			}
			if sub.ID != "" {
				if seenSub[sub.ID] {
					continue
				}
				seenSub[sub.ID] = true
			}
			if sub.ChildPaneID != "" {
				childPaneIDs[sub.ChildPaneID] = true
			}
			if !matches(in.Found, sub.Name, sub.PaneID, sub.ChildPaneID) {
				continue
			}
			activeSubs++
			if sub.State == domain.SubagentNeedsInput {
				subNeeds++
			}
		}
	}

	topLive, activePanes, needsYou := 0, 0, subNeeds
	for _, rec := range in.LivePanes {
		if childPaneIDs[rec.ID] || !matches(in.Found, rec.Title(), rec.StringProp("harness"), rec.StringProp("model"), taskTitle(in.Snap, rec.StringProp("taskId"))) {
			continue
		}
		topLive++
		st := paneStatus(rec)
		if isActivePaneStatus(st) {
			activePanes++
		}
		if st == "needs_input" || st == "waits_for_you" {
			needsYou++
		}
	}
	detail := fmt.Sprintf("%d live panes", topLive)
	if needsYou > 0 {
		detail = fmt.Sprintf("%d need you · %d live", needsYou, topLive)
	}
	tone := toneOf(activePanes+activeSubs, "cyan")
	if needsYou > 0 {
		tone = "gold"
	}
	target := "agents"
	if flag(in.Snap, domain.ByPanePageSetting, true) && flag(in.Snap, domain.PanesReplacesAgentsSetting, true) {
		target = "by_pane"
	}
	return board.Gauge{Figure: fmt.Sprintf("%d+%d", activePanes, activeSubs), Label: "panes + subs", Detail: detail, Tone: tone, Share: -1, Page: target}
}

func tasksTile(in Input) board.Gauge {
	linked := map[string]bool{}
	addLinked := func(id string) {
		if id = strings.TrimSpace(id); id != "" {
			linked[id] = true
		}
	}
	for _, rec := range in.LivePanes {
		if !isActivePaneStatus(paneStatus(rec)) {
			continue
		}
		addLinked(rec.StringProp("taskId"))
		if in.Snap != nil {
			for _, id := range in.Snap.LinkedTasks(rec.Ref()) {
				addLinked(id)
			}
		}
	}
	if in.Snap != nil {
		for rec := range in.Snap.Records("lane") {
			if rec.BoolProp("archived") || !domain.LaneStateOf(rec).Running() {
				continue
			}
			addLinked(rec.StringProp("taskId"))
			addLinked(strings.TrimPrefix(strings.TrimSpace(rec.StringProp("task")), "task:"))
			for _, id := range in.Snap.LinkedTasks(rec.Ref()) {
				addLinked(id)
			}
		}
	}

	seen := map[string]bool{}
	active, open, activeAgentTasks := 0, 0, 0
	if in.Snap != nil {
		for rec := range in.Snap.Records("task") {
			if rec.BoolProp("archived") || seen[rec.ID] {
				continue
			}
			seen[rec.ID] = true
			if !matches(in.Found, rec.Title(), rec.StringProp("body"), rec.StringProp("description")) {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
			if st == "done" || st == "cancelled" {
				continue
			}
			open++
			if st == "in_progress" || st == "running" || st == "working" || linked[rec.ID] {
				active++
			}
		}
		for rec := range in.Snap.Records("agent_task") {
			if !rec.BoolProp("archived") && !domain.AgentTaskStatusOf(rec).Finished() && matches(in.Found, rec.Title(), rec.StringProp("request")) {
				activeAgentTasks++
			}
		}
	}
	detail := fmt.Sprintf("%d open", open)
	if activeAgentTasks > 0 {
		detail = fmt.Sprintf("%d open · %d agent", open, activeAgentTasks)
	}
	return board.Gauge{Figure: fmt.Sprint(active), Label: "active tasks", Detail: detail, Tone: toneOf(active, "emerald"), Share: -1, Page: "tasks"}
}

func lanesTile(in Input) board.Gauge {
	running, attention, open := 0, 0, 0
	if in.Snap != nil {
		for rec := range in.Snap.Records("lane") {
			if rec.BoolProp("archived") || !matches(in.Found, rec.Title(), rec.StringProp("summary")) {
				continue
			}
			st := domain.LaneStateOf(rec)
			if st.Running() {
				running++
			}
			if st.Attention() {
				attention++
			}
			if st.Open() {
				open++
			}
		}
	}
	detail, tone := fmt.Sprintf("%d open", open), toneOf(attention, "gold")
	if attention > 0 {
		detail = fmt.Sprintf("%d review/blocked", attention)
	}
	if running > 0 {
		tone = "pink"
	}
	target := "pipelines"
	if flag(in.Snap, domain.LanesOwnPageSetting, true) {
		target = "lanes"
	}
	return board.Gauge{Figure: fmt.Sprint(running), Label: "active lanes", Detail: detail, Tone: tone, Share: -1, Page: target}
}

func pipelinesTile(in Input) board.Gauge {
	total, running, waiting := 0, 0, 0
	for _, flow := range in.ActiveFlows {
		if flow.Kind != "pipeline" {
			continue
		}
		total++
		switch flow.Status {
		case "running":
			running++
		case "waiting", "paused":
			waiting++
		}
	}
	detail := "none running"
	switch {
	case waiting > 0:
		detail = fmt.Sprintf("%d waiting", waiting)
	case running > 0:
		detail = "running now"
	case total > 0:
		detail = fmt.Sprintf("%d queued", total)
	}
	return board.Gauge{Figure: fmt.Sprint(total), Label: "pipelines", Detail: detail, Tone: toneOf(total, "amber"), Share: -1, Page: "pipelines"}
}

func releasesTile(in Input) board.Gauge {
	seenRun, seenRel := map[string]bool{}, map[string]bool{}
	count := 0
	for _, flow := range in.ActiveFlows {
		if flow.Kind != "release" {
			continue
		}
		count++
		if flow.Record.Kind == "run" && flow.Record.ID != "" {
			seenRun[flow.Record.ID] = true
		}
		if flow.Record.Kind == "release" && flow.Record.ID != "" {
			seenRel[flow.Record.ID] = true
		}
		if rid := strings.TrimSpace(flow.Record.StringProp("releaseId")); rid != "" {
			seenRel[rid] = true
		}
	}
	if in.Snap != nil {
		for rec := range in.Snap.Records("release") {
			if rec.BoolProp("archived") {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(cmp.Or(rec.StringProp("state"), rec.StringProp("status"))))
			if !isActiveReleaseState(st) || !matches(in.Found, rec.Title(), rec.StringProp("version"), rec.StringProp("summary"), st) {
				continue
			}
			if seenRel[rec.ID] || (rec.StringProp("runId") != "" && seenRun[strings.TrimSpace(rec.StringProp("runId"))]) {
				continue
			}
			seenRel[rec.ID] = true
			count++
		}
	}
	target := "queues"
	if flag(in.Snap, domain.ReleasesPageSetting, true) {
		target = "releases"
	}
	g := board.Gauge{Figure: fmt.Sprint(count), Label: "releases", Detail: "none active", Tone: toneOf(count, "sky"), Share: -1, Page: target}
	if count > 0 {
		g.Detail = "in progress"
	}
	held, waiting := false, 0
	if in.Snap != nil {
		for queue := range in.Snap.Records("queue") {
			if queue.StringProp("queueKind") != "pipeline" || queue.BoolProp("archived") {
				continue
			}
			if run, ok := releaseRun(in.Snap, queue); ok {
				share, _, step := runProgress(in.Snap, run)
				share = max(0, share)
				g.Figure, g.Share = fmt.Sprint(max(count, 1)), share
				g.Detail, g.Tone = fmt.Sprintf("%d%% · %s", share, cmp.Or(step, "starting")), runStatusTone(run.StringProp("status"))
				return g
			}
			held = held || queue.BoolProp("held")
			waiting += queueWaiting(in.Snap, queue.ID)
		}
	}
	if held {
		g.Detail, g.Tone = "queue held", "gold"
	} else if waiting > 0 {
		g.Detail, g.Tone = fmt.Sprintf("%d in queue", waiting), toneOf(max(count, waiting), "sky")
	}
	return g
}

func helpersTile(in Input) board.Gauge {
	running := 0
	for _, c := range in.Calls {
		if c.State == domain.AIRunning {
			running++
		}
	}
	target := "pipelines"
	if flag(in.Snap, domain.HelpersPageSetting, true) {
		target = "helpers"
	}
	return board.Gauge{Figure: fmt.Sprint(running), Label: "helpers", Detail: fmt.Sprintf("%d calls seen", len(in.Calls)), Tone: toneOf(running, "violet"), Share: -1, Page: target}
}

func decisionsTile(in Input) board.Gauge {
	seen := map[string]bool{}
	total, unseen := 0, 0
	if in.Snap != nil {
		for _, kind := range []string{"decision", "question"} {
			for rec := range in.Snap.Records(kind) {
				if !domain.NeedsAnswer(rec) || seen[rec.ID] || !matches(in.Found, rec.Title(), rec.StringProp("details"), rec.StringProp("answer")) {
					continue
				}
				seen[rec.ID] = true
				total++
				if strings.TrimSpace(rec.StringProp("seenAt")) == "" {
					unseen++
				}
			}
		}
	}
	detail := "all answered"
	if unseen > 0 {
		detail = fmt.Sprintf("%d new · waiting", unseen)
	} else if total > 0 {
		detail = "waiting on you"
	}
	return board.Gauge{Figure: fmt.Sprint(total), Label: "decisions", Detail: detail, Tone: toneOf(total, "gold"), Share: -1, Page: "questions"}
}

func unreadTile(in Input) board.Gauge {
	u := in.Unread
	var parts []string
	for _, item := range []struct {
		n          int
		one, multi string
	}{
		{u.Agents, "agent", "agents"},
		{u.Pages, "page", "pages"},
		{u.Questions, "question", "questions"},
		{u.Links, "link", "links"},
	} {
		if item.n > 0 {
			parts = append(parts, plural(item.n, item.one, item.multi))
		}
	}
	detail := "all caught up"
	if len(parts) > 0 {
		detail = strings.Join(parts, " · ")
	}
	g := board.Gauge{Figure: fmt.Sprint(u.Total), Label: "unread", Detail: detail, Tone: toneOf(u.Total, "gold"), Share: -1, Page: "feed"}
	if in.UnreadVisible {
		g.Section, g.Filter = board.Unread, board.All
	}
	return g
}

// buildLegacy preserves the prior 6-tile scoreboard when ui.dashboard_scoreboard_mode == "legacy".
func buildLegacy(in Input) []board.Gauge {
	decisions, helpersNow := 0, 0
	if in.Snap != nil {
		for rec := range in.Snap.Records("decision") {
			if domain.NeedsAnswer(rec) {
				decisions++
			}
		}
	}
	for _, c := range in.Calls {
		if c.State == domain.AIRunning {
			helpersNow++
		}
	}
	l := in.Legacy
	needs, news := l.PaneNeedsYou, l.AgentUnread+l.QuestionUnread
	waits, work := board.Agents, "agents at work"
	if l.HasAgentTasks {
		waits, work = board.Panes, "agent tasks open"
	}
	needYou, needDetail := needs+decisions, fmt.Sprintf("%d agents · %d decisions", needs, decisions)
	if l.HasAgentTasks && flag(in.Snap, domain.DashboardNeedsYouIncludeAgentTasksSetting, true) {
		needYou = needs + l.AgentNeedsYou + decisions
		needDetail = fmt.Sprintf("%d panes · %d tasks · %d decisions", needs, l.AgentNeedsYou, decisions)
		if needs == 0 && l.AgentNeedsYou > 0 {
			waits = board.Agents
		}
	}
	return []board.Gauge{
		{Figure: fmt.Sprint(needYou), Label: "need you", Detail: needDetail, Tone: toneOf(needYou, "gold"), Share: -1, Section: waits, Filter: board.NeedsYou},
		{Figure: fmt.Sprint(l.AgentRunning), Label: work, Detail: fmt.Sprintf("in %d panes", l.LivePaneCount), Tone: toneOf(l.AgentRunning, "cyan"), Share: -1, Section: board.Agents, Filter: board.Running},
		{Figure: fmt.Sprint(news), Label: "unread", Detail: fmt.Sprintf("%d agents · %d questions", l.AgentUnread, l.QuestionUnread), Tone: toneOf(news, "gold"), Share: -1, Section: board.Agents, Filter: board.Unread},
		legacyReleaseGauge(in.Snap, l.FlowsActive),
		{Figure: fmt.Sprint(helpersNow), Label: "helpers", Detail: fmt.Sprintf("%d calls seen", len(in.Calls)), Tone: toneOf(helpersNow, "violet"), Share: -1, Section: board.Helpers, Filter: board.All},
		{Figure: fmt.Sprint(l.OpenTasks), Label: "open tasks", Detail: fmt.Sprintf("%d questions wait", l.QuestionOpen), Tone: "emerald", Share: -1, Section: board.Tasks, Filter: board.Open},
	}
}

func legacyReleaseGauge(s page.Snapshot, active int) board.Gauge {
	g := board.Gauge{Figure: fmt.Sprint(active), Label: "flows at work", Tone: toneOf(active, "amber"), Share: -1, Section: board.Flows, Filter: board.Active}
	if s == nil {
		return g
	}
	for queue := range s.Records("queue") {
		if queue.StringProp("queueKind") != "pipeline" || queue.BoolProp("archived") {
			continue
		}
		waiting := queueWaiting(s, queue.ID)
		if run, ok := releaseRun(s, queue); ok {
			share, count, step := runProgress(s, run)
			g.Figure, g.Label, g.Detail, g.Share, g.Tone = fmt.Sprintf("%d%%", max(0, share)), "release "+count, cmp.Or(step, "starting"), max(0, share), runStatusTone(run.StringProp("status"))
			return g
		}
		if queue.BoolProp("held") {
			g.Detail, g.Tone = "the release queue is held", "gold"
		} else if g.Detail == "" {
			g.Detail = fmt.Sprintf("%d wait for a release", waiting)
		}
	}
	return g
}

func releaseRun(s page.Snapshot, queue domain.Record) (domain.Record, bool) {
	var newest domain.Record
	for run := range s.Records("run") {
		if id := run.StringProp("pipelineId"); id != "" && id == queue.StringProp("runPipelineId") && isActiveRunStatus(run.StringProp("status")) && run.CreatedAt.After(newest.CreatedAt) {
			newest = run
		}
	}
	return newest, newest.ID != ""
}

func runProgress(s page.Snapshot, run domain.Record) (share int, count, now string) {
	info := s.Run(run)
	total := len(info.Results)
	if pipe, ok := s.Record(domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")}); ok {
		total = max(total, len(s.Steps(pipe)))
	}
	done := 0
	for _, step := range info.Results {
		if step.Status == "passed" || step.Status == "skipped" {
			done++
		} else if step.Name != "" {
			now = step.Name
		}
	}
	now = cmp.Or(now, strings.TrimSpace(run.StringProp("currentStep")))
	if total <= 0 {
		return -1, "0/0", now
	}
	return done * 100 / total, fmt.Sprintf("%d/%d", done, total), now
}

func queueWaiting(s page.Snapshot, queueID string) (n int) {
	for rec := range s.Records("queue_entry") {
		state := rec.StringProp("state")
		if rec.StringProp("queueId") == queueID && (domain.EntryWaits(state) || state == domain.EntryTaken || state == domain.EntryWaitsForYou) {
			n++
		}
	}
	return n
}

func isActivePaneStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "working", "queued", "needs_input", "waits_for_you", "blocked", "waiting":
		return true
	}
	return false
}

func isActiveRunStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued", "running", "paused", "waiting", "needs_input":
		return true
	}
	return false
}

func isActiveReleaseState(state string) bool {
	switch state {
	case domain.ReleaseAtWork, "running", "building", domain.ReleaseWaits, "needs_repair":
		return true
	}
	return false
}

func runStatusTone(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "working", "queued":
		return "cyan"
	case "paused", "waiting", "needs_input":
		return "gold"
	case "failed", "error":
		return "crimson"
	}
	return "sky"
}

func paneStatus(pane domain.Record) string {
	return strings.ToLower(strings.TrimSpace(cmp.Or(pane.StringProp("runStatus"), pane.StringProp("status"))))
}

func toneOf(n int, tone string) string {
	if n == 0 {
		return "slate"
	}
	return tone
}

func plural(n int, singular, many string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, many)
}

func matches(found func(string, ...string) bool, title string, more ...string) bool {
	return found == nil || found(title, more...)
}

func flag(s page.Snapshot, id string, fallback bool) bool {
	if s == nil {
		return fallback
	}
	return s.Flag(id, fallback)
}

func settingString(s page.Snapshot, id string) string {
	if s == nil {
		return ""
	}
	rec, ok := s.Record(domain.Ref{Kind: "setting", ID: id})
	if !ok {
		return ""
	}
	return strings.TrimSpace(domain.FormatValue(rec.Props["value"]))
}

func taskTitle(s page.Snapshot, id string) string {
	if s == nil || id == "" {
		return ""
	}
	return s.TaskTitle(id)
}

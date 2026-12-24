package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// SummaryPromptDirective is appended to every prompt that generates summary or status-update
// content so outputs minimize cognitive load and stay scannable.
const SummaryPromptDirective = `Format this summary to minimize cognitive load and maximize scannability:
- Start with a short top-level outline (1-3 concise bullets).
- Use short bullet items, sub-bullets, and clear headings — NO large paragraphs.
- Put detailed sections below the outline.
- Include explicit links/refs to source panes, turns, documents, shared links, PRs, and running services for full context.`

// WrapSummaryPrompt ensures any summary-generating prompt carries the low-cognitive-load directive.
func WrapSummaryPrompt(prompt string) string {
	p := strings.TrimSpace(prompt)
	if strings.Contains(p, "minimize cognitive load") {
		return p
	}
	if p == "" {
		return SummaryPromptDirective
	}
	return p + "\n\n" + SummaryPromptDirective
}

// PaneSummaryInput gathers all domain records needed to build a single pane summary report.
type PaneSummaryInput struct {
	Pane            Record
	Turns           []Record // unread turns since last read (or latest turns)
	Documents       []Record
	Links           []Record
	RunningServices []Record // ALL currently running services for this pane regardless of age
	TaskTitle       string
	ProjectTitle    string
}

// PaneSummaryOutput is the pure projected summary report content.
type PaneSummaryOutput struct {
	Title        string
	Outline      string
	Body         string
	TurnIDs      []string
	DocCount     int
	LinkCount    int
	ServiceCount int
	Links        []map[string]any
}

// BuildPaneSummaryReport builds a single low-cognitive-load pane status report covering
// all unread turns since last read, plus document/link counts and all running services.
func BuildPaneSummaryReport(in PaneSummaryInput) PaneSummaryOutput {
	turns := slices.Clone(in.Turns)
	slices.SortStableFunc(turns, func(a, b Record) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})

	paneTitle := cmp.Or(in.Pane.Title(), in.Pane.ID)
	paneStatus := cmp.Or(in.Pane.StringProp("runStatus"), in.Pane.StringProp("status"), "idle")

	var turnIDs []string
	var outlineBullets []string
	var links []map[string]any

	links = append(links, map[string]any{
		"kind":  "pane",
		"id":    in.Pane.ID,
		"ref":   "pane:" + in.Pane.ID,
		"label": paneTitle,
	})

	for _, t := range turns {
		turnIDs = append(turnIDs, t.ID)
		links = append(links, map[string]any{
			"kind":   "turn",
			"id":     t.ID,
			"ref":    "turn:" + t.ID,
			"label":  trimLine(cmp.Or(firstMeaningfulLine(t.StringProp("summary")), firstMeaningfulLine(t.StringProp("prompt")), t.ID), 72),
			"unread": t.BoolProp("unread"),
		})
		if len(outlineBullets) < 3 {
			headline := firstMeaningfulLine(t.StringProp("summary"))
			if headline == "" {
				headline = firstMeaningfulLine(t.StringProp("prompt"))
			}
			if headline != "" {
				outlineBullets = append(outlineBullets, "- "+trimLine(headline, 84))
			}
		}
	}

	if len(in.RunningServices) > 0 {
		svc := in.RunningServices[0]
		url := cmp.Or(svc.StringProp("url"), svc.Title())
		outlineBullets = append(outlineBullets, fmt.Sprintf("- Running service: %s (%d active)", url, len(in.RunningServices)))
	}
	if len(outlineBullets) == 0 {
		outlineBullets = append(outlineBullets, fmt.Sprintf("- %s [%s]", paneTitle, strings.ToUpper(paneStatus)))
	}

	var b strings.Builder
	b.WriteString("## Outline\n")
	for _, ob := range outlineBullets {
		b.WriteString(ob + "\n")
	}

	b.WriteString(fmt.Sprintf("\n## Activity Summary\n- **Pane:** %s (`pane:%s`) · **Status:** %s\n", paneTitle, in.Pane.ID, paneStatus))
	if in.ProjectTitle != "" || in.TaskTitle != "" {
		b.WriteString(fmt.Sprintf("- **Context:** Project=%s · Task=%s\n", cmp.Or(in.ProjectTitle, "Unassigned"), cmp.Or(in.TaskTitle, "Unassigned")))
	}
	b.WriteString(fmt.Sprintf("- **Counts:** %d turn(s) · %d doc(s) · %d link(s) · %d running service(s)\n",
		len(turns), len(in.Documents), len(in.Links), len(in.RunningServices)))

	if len(turns) > 0 {
		b.WriteString(fmt.Sprintf("\n## Turns (%d)\n", len(turns)))
		for _, t := range turns {
			readBadge := "READ"
			if t.BoolProp("unread") {
				readBadge = "UNREAD"
			}
			st := cmp.Or(t.StringProp("status"), "done")
			prompt := trimLine(cmp.Or(firstMeaningfulLine(t.StringProp("prompt")), t.ID), 80)
			b.WriteString(fmt.Sprintf("- [%s] **%s** (`turn:%s`, %s)\n", readBadge, prompt, t.ID, st))
			sum := strings.TrimSpace(t.StringProp("summary"))
			if sum == "" {
				sum = BuildTurnSummary(t, nil)
			}
			for _, line := range meaningfulLines(sum) {
				if trimLine(line, 80) == prompt {
					continue
				}
				b.WriteString("  - " + trimLine(line, 100) + "\n")
			}
		}
	}

	if len(in.RunningServices) > 0 {
		b.WriteString(fmt.Sprintf("\n## Running Services (%d)\n", len(in.RunningServices)))
		for _, svc := range in.RunningServices {
			url := cmp.Or(svc.StringProp("url"), svc.StringProp("command"), svc.Title())
			port := svc.IntProp("port")
			pid := svc.IntProp("pid")
			meta := svc.StringProp("status")
			if port > 0 {
				meta += fmt.Sprintf(" :%d", port)
			}
			if pid > 0 {
				meta += fmt.Sprintf(" pid=%d", pid)
			}
			b.WriteString(fmt.Sprintf("- **%s** — %s (`service:%s`, %s)\n", svc.Title(), url, svc.ID, strings.TrimSpace(meta)))
			b.WriteString("  - Server is running; open URL or stop / ask agent to stop.\n")
			links = append(links, map[string]any{
				"kind":  "service",
				"id":    svc.ID,
				"ref":   "service:" + svc.ID,
				"label": svc.Title(),
				"url":   url,
			})
		}
	}

	if len(in.Documents) > 0 || len(in.Links) > 0 {
		b.WriteString("\n## Documents & Shared Links\n")
		for _, d := range in.Documents {
			b.WriteString(fmt.Sprintf("- Doc: **%s** (`document:%s`) %s\n", d.Title(), d.ID, d.StringProp("path")))
			links = append(links, map[string]any{
				"kind":  "document",
				"id":    d.ID,
				"ref":   "document:" + d.ID,
				"label": d.Title(),
			})
		}
		for _, l := range in.Links {
			b.WriteString(fmt.Sprintf("- Link: **%s** (`link:%s`) %s\n", l.Title(), l.ID, l.StringProp("url")))
			links = append(links, map[string]any{
				"kind":  "link",
				"id":    l.ID,
				"ref":   "link:" + l.ID,
				"label": l.Title(),
				"url":   l.StringProp("url"),
			})
		}
	}

	title := paneTitle
	if len(turns) > 1 {
		title = fmt.Sprintf("%s (%d turns)", paneTitle, len(turns))
	} else if len(turns) == 1 {
		if h := firstMeaningfulLine(turns[0].StringProp("summary")); h != "" {
			title = fmt.Sprintf("%s · %s", paneTitle, trimLine(h, 48))
		}
	} else if len(in.RunningServices) > 0 {
		title = fmt.Sprintf("%s · %d running svc", paneTitle, len(in.RunningServices))
	}

	return PaneSummaryOutput{
		Title:        title,
		Outline:      strings.Join(outlineBullets, "\n"),
		Body:         strings.TrimSpace(b.String()),
		TurnIDs:      turnIDs,
		DocCount:     len(in.Documents),
		LinkCount:    len(in.Links),
		ServiceCount: len(in.RunningServices),
		Links:        links,
	}
}

// BuildRecordSummaryReport creates a concise low-cognitive-load report for non-pane records
// such as PR changes, open agent questions, documents, or links.
func BuildRecordSummaryReport(rec Record, projectTitle, taskTitle string) PaneSummaryOutput {
	st := cmp.Or(rec.StringProp("status"), rec.StringProp("checks"), "updated")
	title := fmt.Sprintf("%s: %s", strings.ToUpper(rec.Kind), rec.Title())
	outline := fmt.Sprintf("- %s [%s]", trimLine(rec.Title(), 80), st)
	var b strings.Builder
	b.WriteString("## Outline\n")
	b.WriteString(outline + "\n")
	b.WriteString("\n## Details\n")
	b.WriteString(fmt.Sprintf("- **Source:** `%s` · **Status:** %s\n", rec.Ref().String(), st))
	if projectTitle != "" || taskTitle != "" {
		b.WriteString(fmt.Sprintf("- **Context:** Project=%s · Task=%s\n", cmp.Or(projectTitle, "Unassigned"), cmp.Or(taskTitle, "Unassigned")))
	}
	if url := rec.StringProp("url"); url != "" {
		b.WriteString("- **URL:** " + url + "\n")
	}
	if body := firstMeaningfulLine(cmp.Or(rec.StringProp("summary"), rec.StringProp("body"), rec.StringProp("notes"))); body != "" {
		b.WriteString("- **Note:** " + trimLine(body, 110) + "\n")
	}
	links := []map[string]any{{
		"kind":  rec.Kind,
		"id":    rec.ID,
		"ref":   rec.Ref().String(),
		"label": rec.Title(),
		"url":   rec.StringProp("url"),
	}}
	return PaneSummaryOutput{
		Title:   title,
		Outline: outline,
		Body:    strings.TrimSpace(b.String()),
		Links:   links,
	}
}

// AgentActionItem describes what a single agent pane can do autonomously for a Today task.
type AgentActionItem struct {
	PaneID    string `json:"paneId"`
	AgentName string `json:"agentName"`
	Summary   string `json:"summary"`
}

// TodayTaskProgress is the short, task-focused Today progress update (distinct from full summary reports).
type TodayTaskProgress struct {
	Health            string            `json:"health"` // done, good, blocked, needs_you, in_progress
	StatusLine        string            `json:"statusLine"`
	BlockedOn         []string          `json:"blockedOn,omitempty"`
	UserActions       []string          `json:"userActions,omitempty"`
	AgentActions      []AgentActionItem `json:"agentActions,omitempty"`
	ChecklistMarkdown string            `json:"checklistMarkdown"`
}

// BuildTodayTaskProgress computes the concise Today progress update and detailed user checklist
// for a single Today task.
func BuildTodayTaskProgress(task Record, panes, turns, questions, services []Record) TodayTaskProgress {
	st := strings.ToLower(strings.TrimSpace(task.StringProp("status")))
	var blocked []string
	var userActions []string
	var agentActions []AgentActionItem

	for _, q := range questions {
		if q.StringProp("status") == "open" {
			blocked = append(blocked, "Open question: "+trimLine(q.Title(), 72))
			userActions = append(userActions, fmt.Sprintf("Answer question (%s): %s", q.ID, trimLine(q.Title(), 68)))
		}
	}

	activePanes := 0
	for _, p := range panes {
		pst := strings.ToLower(cmp.Or(p.StringProp("runStatus"), p.StringProp("status"), "idle"))
		switch pst {
		case "needs_input":
			blocked = append(blocked, "Agent waiting on input: "+p.Title())
			userActions = append(userActions, fmt.Sprintf("Reply to %s (`pane:%s`) to unblock execution", p.Title(), p.ID))
		case "running", "working":
			activePanes++
			agentActions = append(agentActions, AgentActionItem{
				PaneID:    p.ID,
				AgentName: p.Title(),
				Summary:   "Currently running — monitor until turn completes",
			})
		case "idle":
			agentActions = append(agentActions, AgentActionItem{
				PaneID:    p.ID,
				AgentName: p.Title(),
				Summary:   "Idle — can continue next implementation or verification step when prompted",
			})
		case "failed":
			blocked = append(blocked, "Pane failed: "+p.Title())
			userActions = append(userActions, fmt.Sprintf("Inspect failure in %s (`pane:%s`) and re-prompt or fix", p.Title(), p.ID))
		}
	}

	unreadTurns := 0
	for _, tr := range turns {
		if tr.BoolProp("unread") {
			unreadTurns++
		}
	}
	if unreadTurns > 0 {
		userActions = append(userActions, fmt.Sprintf("Review %d unread turn update(s) in Feed", unreadTurns))
	}

	for _, svc := range services {
		if svc.StringProp("status") == "running" {
			url := cmp.Or(svc.StringProp("url"), svc.Title())
			userActions = append(userActions, fmt.Sprintf("Verify or stop running service %s (%s)", svc.Title(), url))
		}
	}

	health := "in_progress"
	statusLine := "In progress"
	switch {
	case st == "done":
		health = "done"
		statusLine = "Done — all set for today"
	case st == "blocked" || len(blocked) > 0:
		health = "blocked"
		if len(blocked) > 0 {
			statusLine = "Blocked — " + blocked[0]
		} else {
			statusLine = "Blocked — needs resolution"
		}
	case st == "review":
		health = "needs_you"
		statusLine = "Ready for your review"
		userActions = append(userActions, "Review completed work and mark task done or request changes")
	case activePanes > 0:
		health = "good"
		statusLine = fmt.Sprintf("Good — %d agent(s) actively making progress", activePanes)
	case len(panes) == 0:
		health = "needs_you"
		statusLine = "No agent assigned yet"
		userActions = append(userActions, "Dispatch an agent (`a`) or start work on this task")
	default:
		health = "good"
		statusLine = "On track — ready for next step"
	}

	if len(userActions) == 0 && health != "done" {
		userActions = append(userActions, "Confirm acceptance criteria and mark task done when ready")
	}

	// Build detailed, simple-to-read step-by-step checklist document
	var md strings.Builder
	md.WriteString(fmt.Sprintf("# Today Checklist: %s\n\n", task.Title()))
	md.WriteString(fmt.Sprintf("- **Status:** %s (`%s`)\n", statusLine, health))
	md.WriteString(fmt.Sprintf("- **Task:** `task:%s`\n", task.ID))

	if len(blocked) > 0 {
		md.WriteString("\n## Blocked / Waiting On\n")
		for _, bl := range blocked {
			md.WriteString("- " + bl + "\n")
		}
	}

	md.WriteString("\n## Steps for You\n")
	if len(userActions) == 0 {
		md.WriteString("- [x] Nothing waiting on you right now.\n")
	} else {
		for _, act := range userActions {
			md.WriteString("- [ ] " + act + "\n")
		}
	}

	md.WriteString("\n## What Agents Can Do\n")
	if len(agentActions) == 0 {
		md.WriteString("- No active agent panes linked yet — press `a` on the task to dispatch one.\n")
	} else {
		for _, aa := range agentActions {
			md.WriteString(fmt.Sprintf("- **%s** (`pane:%s`): %s\n", aa.AgentName, aa.PaneID, aa.Summary))
		}
	}

	if len(services) > 0 {
		md.WriteString("\n## Running Services\n")
		for _, svc := range services {
			if svc.StringProp("status") == "running" {
				md.WriteString(fmt.Sprintf("- **%s**: %s (`service:%s`)\n", svc.Title(), cmp.Or(svc.StringProp("url"), svc.StringProp("command")), svc.ID))
			}
		}
	}

	return TodayTaskProgress{
		Health:            health,
		StatusLine:        statusLine,
		BlockedOn:         blocked,
		UserActions:       userActions,
		AgentActions:      agentActions,
		ChecklistMarkdown: strings.TrimSpace(md.String()),
	}
}

// TurnSummaryInput gathers domain records for a single turn-scope summary.
type TurnSummaryInput struct {
	Turn         Record
	PaneTitle    string
	TaskTitle    string
	ProjectTitle string
	FallbackTail []string
}

// TaskSummaryInput gathers domain records for a task-scope summary.
type TaskSummaryInput struct {
	Task            Record
	Subtasks        []Record
	Panes           []Record
	Turns           []Record
	Questions       []Record
	Documents       []Record
	Links           []Record
	RunningServices []Record
	ProjectTitle    string
}

// ProjectSummaryInput gathers domain records for a project-scope summary.
type ProjectSummaryInput struct {
	Project         Record
	Tasks           []Record
	Panes           []Record
	Turns           []Record
	Documents       []Record
	Links           []Record
	RunningServices []Record
}

// LaneSummaryInput gathers domain records for a lane-scope summary.
type LaneSummaryInput struct {
	Lane            Record
	ChildLanes      []Record
	Tasks           []Record
	Panes           []Record
	Turns           []Record
	Documents       []Record
	Links           []Record
	RunningServices []Record
	ProjectTitle    string
}

// BuildTurnSummaryReport creates a deterministic low-cognitive-load report for one turn.
func BuildTurnSummaryReport(in TurnSummaryInput) PaneSummaryOutput {
	sum := strings.TrimSpace(in.Turn.StringProp("summary"))
	if sum == "" {
		sum = BuildTurnSummary(in.Turn, in.FallbackTail)
	}
	headline := cmp.Or(firstMeaningfulLine(sum), firstMeaningfulLine(in.Turn.StringProp("prompt")), in.Turn.Title(), in.Turn.ID)
	st := cmp.Or(in.Turn.StringProp("status"), "done")
	var outlineBullets []string
	for _, line := range meaningfulLines(sum) {
		if len(outlineBullets) >= 3 {
			break
		}
		outlineBullets = append(outlineBullets, "- "+trimLine(line, 90))
	}
	if len(outlineBullets) == 0 {
		outlineBullets = append(outlineBullets, fmt.Sprintf("- %s [%s]", trimLine(headline, 84), st))
	}
	var b strings.Builder
	b.WriteString("## Outline\n")
	for _, ob := range outlineBullets {
		b.WriteString(ob + "\n")
	}
	b.WriteString(fmt.Sprintf("\n## Turn Details\n- **Turn:** `%s` · **Status:** %s\n", in.Turn.Ref().String(), st))
	if in.PaneTitle != "" || in.TaskTitle != "" || in.ProjectTitle != "" {
		b.WriteString(fmt.Sprintf("- **Context:** Project=%s · Task=%s · Pane=%s\n",
			cmp.Or(in.ProjectTitle, "Unassigned"), cmp.Or(in.TaskTitle, "Unassigned"), cmp.Or(in.PaneTitle, "None")))
	}
	if p := firstMeaningfulLine(in.Turn.StringProp("prompt")); p != "" {
		b.WriteString("- **Prompt:** " + trimLine(p, 120) + "\n")
	}
	if sum != "" {
		b.WriteString("\n## Summary\n")
		for _, line := range meaningfulLines(sum) {
			b.WriteString("- " + trimLine(line, 120) + "\n")
		}
	}
	links := []map[string]any{{
		"kind":  "turn",
		"id":    in.Turn.ID,
		"ref":   in.Turn.Ref().String(),
		"label": trimLine(headline, 72),
	}}
	return PaneSummaryOutput{
		Title:   trimLine(headline, 80),
		Outline: strings.Join(outlineBullets, "\n"),
		Body:    strings.TrimSpace(b.String()),
		TurnIDs: []string{in.Turn.ID},
		Links:   links,
	}
}

// BuildTaskSummaryReport creates a deterministic low-cognitive-load report for a task and its work.
func BuildTaskSummaryReport(in TaskSummaryInput) PaneSummaryOutput {
	prog := BuildTodayTaskProgress(in.Task, in.Panes, in.Turns, in.Questions, in.RunningServices)
	doneSubs := 0
	for _, sub := range in.Subtasks {
		if strings.EqualFold(sub.StringProp("status"), "done") {
			doneSubs++
		}
	}
	var outlineBullets []string
	outlineBullets = append(outlineBullets, fmt.Sprintf("- %s [%s]", trimLine(in.Task.Title(), 72), prog.Health))
	outlineBullets = append(outlineBullets, "- "+trimLine(prog.StatusLine, 84))
	if len(in.Subtasks) > 0 {
		outlineBullets = append(outlineBullets, fmt.Sprintf("- Subtasks: %d/%d done · %d pane(s) · %d turn(s)", doneSubs, len(in.Subtasks), len(in.Panes), len(in.Turns)))
	}

	var turnIDs []string
	links := []map[string]any{{
		"kind":  "task",
		"id":    in.Task.ID,
		"ref":   in.Task.Ref().String(),
		"label": in.Task.Title(),
	}}
	for _, t := range in.Turns {
		turnIDs = append(turnIDs, t.ID)
	}
	for _, p := range in.Panes {
		links = append(links, map[string]any{"kind": "pane", "id": p.ID, "ref": p.Ref().String(), "label": p.Title()})
	}
	for _, svc := range in.RunningServices {
		links = append(links, map[string]any{"kind": "service", "id": svc.ID, "ref": svc.Ref().String(), "label": svc.Title(), "url": svc.StringProp("url")})
	}

	var b strings.Builder
	b.WriteString("## Outline\n")
	for _, ob := range outlineBullets {
		b.WriteString(ob + "\n")
	}
	b.WriteString(fmt.Sprintf("\n## Task Summary\n- **Task:** %s (`task:%s`) · **Status:** %s\n", in.Task.Title(), in.Task.ID, cmp.Or(in.Task.StringProp("status"), "todo")))
	if in.ProjectTitle != "" {
		b.WriteString("- **Project:** " + in.ProjectTitle + "\n")
	}
	b.WriteString(fmt.Sprintf("- **Progress:** %s (%d/%d subtasks done)\n", prog.StatusLine, doneSubs, len(in.Subtasks)))
	if len(prog.BlockedOn) > 0 {
		b.WriteString("\n## Blockers\n")
		for _, bl := range prog.BlockedOn {
			b.WriteString("- " + bl + "\n")
		}
	}
	if len(prog.UserActions) > 0 {
		b.WriteString("\n## Next Steps\n")
		for _, act := range prog.UserActions {
			b.WriteString("- " + act + "\n")
		}
	}

	return PaneSummaryOutput{
		Title:        fmt.Sprintf("Task: %s", trimLine(in.Task.Title(), 68)),
		Outline:      strings.Join(outlineBullets, "\n"),
		Body:         strings.TrimSpace(b.String()),
		TurnIDs:      turnIDs,
		DocCount:     len(in.Documents),
		LinkCount:    len(in.Links),
		ServiceCount: len(in.RunningServices),
		Links:        links,
	}
}

// BuildProjectSummaryReport creates a deterministic low-cognitive-load roll-up report for a project.
func BuildProjectSummaryReport(in ProjectSummaryInput) PaneSummaryOutput {
	doneTasks, activeTasks, blockedTasks := 0, 0, 0
	for _, tk := range in.Tasks {
		switch strings.ToLower(strings.TrimSpace(tk.StringProp("status"))) {
		case "done":
			doneTasks++
		case "blocked":
			blockedTasks++
		default:
			activeTasks++
		}
	}
	outlineBullets := []string{
		fmt.Sprintf("- %s: %d/%d tasks done (%d active, %d blocked)", trimLine(in.Project.Title(), 52), doneTasks, len(in.Tasks), activeTasks, blockedTasks),
		fmt.Sprintf("- Activity: %d pane(s) · %d turn(s) · %d running service(s)", len(in.Panes), len(in.Turns), len(in.RunningServices)),
	}
	var turnIDs []string
	for _, t := range in.Turns {
		turnIDs = append(turnIDs, t.ID)
	}
	links := []map[string]any{{
		"kind":  "project",
		"id":    in.Project.ID,
		"ref":   in.Project.Ref().String(),
		"label": in.Project.Title(),
	}}
	for _, tk := range in.Tasks {
		if len(links) >= 12 {
			break
		}
		links = append(links, map[string]any{"kind": "task", "id": tk.ID, "ref": tk.Ref().String(), "label": tk.Title()})
	}

	var b strings.Builder
	b.WriteString("## Outline\n")
	for _, ob := range outlineBullets {
		b.WriteString(ob + "\n")
	}
	b.WriteString(fmt.Sprintf("\n## Project Roll-up\n- **Project:** %s (`project:%s`) · **Status:** %s\n",
		in.Project.Title(), in.Project.ID, cmp.Or(in.Project.StringProp("status"), "active")))
	b.WriteString(fmt.Sprintf("- **Tasks:** %d total (%d done · %d active · %d blocked)\n", len(in.Tasks), doneTasks, activeTasks, blockedTasks))
	if len(in.Tasks) > 0 {
		b.WriteString("\n## Tasks\n")
		for i, tk := range in.Tasks {
			if i >= 10 {
				b.WriteString(fmt.Sprintf("- ...and %d more task(s)\n", len(in.Tasks)-i))
				break
			}
			b.WriteString(fmt.Sprintf("- [%s] **%s** (`task:%s`)\n", cmp.Or(tk.StringProp("status"), "todo"), trimLine(tk.Title(), 72), tk.ID))
		}
	}
	if len(in.RunningServices) > 0 {
		b.WriteString(fmt.Sprintf("\n## Running Services (%d)\n", len(in.RunningServices)))
		for _, svc := range in.RunningServices {
			b.WriteString(fmt.Sprintf("- **%s** — %s (`service:%s`)\n", svc.Title(), cmp.Or(svc.StringProp("url"), svc.StringProp("command")), svc.ID))
		}
	}

	return PaneSummaryOutput{
		Title:        fmt.Sprintf("Project: %s", trimLine(in.Project.Title(), 68)),
		Outline:      strings.Join(outlineBullets, "\n"),
		Body:         strings.TrimSpace(b.String()),
		TurnIDs:      turnIDs,
		DocCount:     len(in.Documents),
		LinkCount:    len(in.Links),
		ServiceCount: len(in.RunningServices),
		Links:        links,
	}
}

// BuildLaneSummaryReport creates a deterministic low-cognitive-load report for a workstream lane.
func BuildLaneSummaryReport(in LaneSummaryInput) PaneSummaryOutput {
	laneStatus := cmp.Or(LaneStatus(in.Lane), "planned")
	wave := strings.TrimSpace(in.Lane.StringProp("wave"))
	branch := strings.TrimSpace(in.Lane.StringProp("branch"))
	laneSum := strings.TrimSpace(in.Lane.StringProp("summary"))

	doneChildren := 0
	for _, ch := range in.ChildLanes {
		if st := strings.ToLower(strings.TrimSpace(LaneStatus(ch))); st == "done" || st == "merged" {
			doneChildren++
		}
	}

	headerLine := fmt.Sprintf("- %s [%s]", trimLine(in.Lane.Title(), 68), laneStatus)
	if wave != "" {
		headerLine += fmt.Sprintf(" (wave %s)", wave)
	}
	outlineBullets := []string{headerLine}
	if sumLine := firstMeaningfulLine(laneSum); sumLine != "" {
		outlineBullets = append(outlineBullets, "- "+trimLine(sumLine, 84))
	}
	if len(in.ChildLanes) > 0 {
		outlineBullets = append(outlineBullets, fmt.Sprintf("- Child lanes: %d/%d done · %d task(s) · %d pane(s) · %d turn(s)",
			doneChildren, len(in.ChildLanes), len(in.Tasks), len(in.Panes), len(in.Turns)))
	} else {
		outlineBullets = append(outlineBullets, fmt.Sprintf("- %d task(s) · %d pane(s) · %d turn(s)", len(in.Tasks), len(in.Panes), len(in.Turns)))
	}

	var turnIDs []string
	for _, t := range in.Turns {
		turnIDs = append(turnIDs, t.ID)
	}
	links := []map[string]any{{"kind": "lane", "id": in.Lane.ID, "ref": in.Lane.Ref().String(), "label": in.Lane.Title()}}
	appendLinks := func(recs []Record, maxTotal int, withURL bool) {
		for _, r := range recs {
			if maxTotal > 0 && len(links) >= maxTotal {
				break
			}
			entry := map[string]any{"kind": r.Kind, "id": r.ID, "ref": r.Ref().String(), "label": r.Title()}
			if withURL {
				entry["url"] = r.StringProp("url")
			}
			links = append(links, entry)
		}
	}
	appendLinks(in.ChildLanes, 16, false)
	appendLinks(in.Tasks, 0, false)
	appendLinks(in.Panes, 0, false)
	appendLinks(in.RunningServices, 0, true)

	var b strings.Builder
	b.WriteString("## Outline\n" + strings.Join(outlineBullets, "\n") + "\n")
	b.WriteString(fmt.Sprintf("\n## Lane Summary\n- **Lane:** %s (`lane:%s`) · **Status:** %s\n", in.Lane.Title(), in.Lane.ID, laneStatus))
	for _, meta := range [][2]string{
		{"Wave", wave}, {"Branch", branch}, {"Project", in.ProjectTitle}, {"Summary", trimLine(firstMeaningfulLine(laneSum), 120)},
	} {
		if meta[1] != "" {
			if meta[0] == "Branch" {
				b.WriteString("- **Branch:** `" + meta[1] + "`\n")
			} else {
				b.WriteString("- **" + meta[0] + ":** " + meta[1] + "\n")
			}
		}
	}
	writeRefSection := func(heading string, recs []Record, statusOf func(Record) string) {
		if len(recs) == 0 {
			return
		}
		b.WriteString("\n## " + heading + "\n")
		for _, r := range recs {
			b.WriteString(fmt.Sprintf("- [%s] **%s** (`%s`)\n", statusOf(r), trimLine(r.Title(), 72), r.Ref().String()))
		}
	}
	writeRefSection(fmt.Sprintf("Child Lanes (%d/%d done)", doneChildren, len(in.ChildLanes)), in.ChildLanes, func(r Record) string { return cmp.Or(LaneStatus(r), "planned") })
	writeRefSection(fmt.Sprintf("Linked Tasks (%d)", len(in.Tasks)), in.Tasks, func(r Record) string { return cmp.Or(r.StringProp("status"), "todo") })
	writeRefSection(fmt.Sprintf("Linked Panes (%d)", len(in.Panes)), in.Panes, func(r Record) string { return cmp.Or(r.StringProp("runStatus"), r.StringProp("status"), "idle") })
	if len(in.Turns) > 0 {
		b.WriteString(fmt.Sprintf("\n## Recent Turns (%d)\n", len(in.Turns)))
		for i, tr := range in.Turns {
			if i >= 8 {
				b.WriteString(fmt.Sprintf("- ...and %d more turn(s)\n", len(in.Turns)-i))
				break
			}
			b.WriteString(fmt.Sprintf("- [%s] %s (`turn:%s`)\n", cmp.Or(tr.StringProp("status"), "done"),
				trimLine(cmp.Or(firstMeaningfulLine(tr.StringProp("summary")), firstMeaningfulLine(tr.StringProp("prompt")), tr.ID), 96), tr.ID))
		}
	}
	if len(in.RunningServices) > 0 {
		b.WriteString(fmt.Sprintf("\n## Running Services (%d)\n", len(in.RunningServices)))
		for _, svc := range in.RunningServices {
			b.WriteString(fmt.Sprintf("- **%s** — %s (`service:%s`)\n", svc.Title(), cmp.Or(svc.StringProp("url"), svc.StringProp("command")), svc.ID))
		}
	}

	return PaneSummaryOutput{
		Title: fmt.Sprintf("Lane: %s", trimLine(in.Lane.Title(), 68)), Outline: strings.Join(outlineBullets, "\n"),
		Body: strings.TrimSpace(b.String()), TurnIDs: turnIDs,
		DocCount: len(in.Documents), LinkCount: len(in.Links), ServiceCount: len(in.RunningServices), Links: links,
	}
}

// RenderTurnSummaryContext builds a bounded text context block for agent turn summarization.
func RenderTurnSummaryContext(in TurnSummaryInput) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Turn: %s (%s)\n", in.Turn.Ref().String(), cmp.Or(in.Turn.StringProp("status"), "done")))
	if in.ProjectTitle != "" {
		b.WriteString("Project: " + in.ProjectTitle + "\n")
	}
	if in.TaskTitle != "" {
		b.WriteString("Task: " + in.TaskTitle + "\n")
	}
	if in.PaneTitle != "" {
		b.WriteString("Pane: " + in.PaneTitle + "\n")
	}
	if p := strings.TrimSpace(in.Turn.StringProp("prompt")); p != "" {
		b.WriteString("\nPrompt:\n" + trimLine(p, 1200) + "\n")
	}
	if resp := strings.TrimSpace(in.Turn.StringProp("response")); resp != "" {
		b.WriteString("\nResponse:\n" + trimLine(resp, 2400) + "\n")
	} else if len(in.FallbackTail) > 0 {
		b.WriteString("\nRecent Terminal Output:\n" + trimLine(strings.Join(in.FallbackTail, "\n"), 1600) + "\n")
	}
	return strings.TrimSpace(b.String())
}

// RenderPaneSummaryContext builds a bounded text context block for agent pane summarization.
func RenderPaneSummaryContext(in PaneSummaryInput) string {
	rep := BuildPaneSummaryReport(in)
	return trimLine(rep.Body, 4000)
}

// RenderTaskSummaryContext builds a bounded text context block for agent task summarization.
func RenderTaskSummaryContext(in TaskSummaryInput) string {
	rep := BuildTaskSummaryReport(in)
	var b strings.Builder
	b.WriteString(rep.Body)
	if notes := strings.TrimSpace(cmp.Or(in.Task.StringProp("body"), in.Task.StringProp("notes"))); notes != "" {
		b.WriteString("\n\n## Task Notes\n" + trimLine(notes, 1000))
	}
	if len(in.Turns) > 0 {
		b.WriteString("\n\n## Recent Turns\n")
		for i, tr := range in.Turns {
			if i >= 6 {
				break
			}
			b.WriteString(fmt.Sprintf("- %s [%s]: %s\n", tr.ID, cmp.Or(tr.StringProp("status"), "done"),
				trimLine(cmp.Or(firstMeaningfulLine(tr.StringProp("summary")), firstMeaningfulLine(tr.StringProp("prompt"))), 120)))
		}
	}
	return trimLine(b.String(), 4000)
}

// RenderProjectSummaryContext builds a bounded text context block for agent project summarization.
func RenderProjectSummaryContext(in ProjectSummaryInput) string {
	rep := BuildProjectSummaryReport(in)
	var b strings.Builder
	b.WriteString(rep.Body)
	if desc := strings.TrimSpace(in.Project.StringProp("description")); desc != "" {
		b.WriteString("\n\n## Description\n" + trimLine(desc, 800))
	}
	return trimLine(b.String(), 4000)
}

// RenderLaneSummaryContext builds a bounded text context block for agent lane summarization.
func RenderLaneSummaryContext(in LaneSummaryInput) string {
	rep := BuildLaneSummaryReport(in)
	var b strings.Builder
	b.WriteString(rep.Body)
	if sum := strings.TrimSpace(in.Lane.StringProp("summary")); sum != "" {
		b.WriteString("\n\n## Lane Notes\n" + trimLine(sum, 1000))
	}
	return trimLine(b.String(), 4000)
}

// AssembleTaskSummaryInput filters flat store record lists into a TaskSummaryInput for one task.
func AssembleTaskSummaryInput(tk Record, projTitle string, allTasks, allPanes, allTurns, allQs, allDocs, allLinks, allSvcs []Record) TaskSummaryInput {
	in := TaskSummaryInput{Task: tk, ProjectTitle: projTitle}
	paneSet := map[string]bool{}
	for _, sub := range allTasks {
		if sub.StringProp("parentId") == tk.ID {
			in.Subtasks = append(in.Subtasks, sub)
		}
	}
	for _, p := range allPanes {
		if p.StringProp("taskId") == tk.ID {
			in.Panes = append(in.Panes, p)
			paneSet[p.ID] = true
		}
	}
	owns := func(r Record) bool { return r.StringProp("taskId") == tk.ID || paneSet[r.StringProp("paneId")] }
	for _, tr := range allTurns {
		if owns(tr) {
			in.Turns = append(in.Turns, tr)
		}
	}
	for _, q := range allQs {
		if owns(q) {
			in.Questions = append(in.Questions, q)
		}
	}
	for _, d := range allDocs {
		if owns(d) {
			in.Documents = append(in.Documents, d)
		}
	}
	for _, l := range allLinks {
		if owns(l) {
			in.Links = append(in.Links, l)
		}
	}
	for _, svc := range allSvcs {
		if strings.EqualFold(svc.StringProp("status"), "running") && owns(svc) {
			in.RunningServices = append(in.RunningServices, svc)
		}
	}
	return in
}

// AssembleProjectSummaryInput filters flat store record lists into a ProjectSummaryInput for one project.
func AssembleProjectSummaryInput(proj Record, allTasks, allPanes, allTurns, allDocs, allLinks, allSvcs []Record) ProjectSummaryInput {
	in := ProjectSummaryInput{Project: proj}
	taskSet, paneSet := map[string]bool{}, map[string]bool{}
	for _, tk := range allTasks {
		if tk.StringProp("projectId") == proj.ID {
			in.Tasks = append(in.Tasks, tk)
			taskSet[tk.ID] = true
		}
	}
	for _, p := range allPanes {
		if p.StringProp("projectId") == proj.ID || taskSet[p.StringProp("taskId")] {
			in.Panes = append(in.Panes, p)
			paneSet[p.ID] = true
		}
	}
	owns := func(r Record) bool {
		return r.StringProp("projectId") == proj.ID || taskSet[r.StringProp("taskId")] || paneSet[r.StringProp("paneId")]
	}
	for _, tr := range allTurns {
		if owns(tr) {
			in.Turns = append(in.Turns, tr)
		}
	}
	for _, d := range allDocs {
		if owns(d) {
			in.Documents = append(in.Documents, d)
		}
	}
	for _, l := range allLinks {
		if owns(l) {
			in.Links = append(in.Links, l)
		}
	}
	for _, svc := range allSvcs {
		if strings.EqualFold(svc.StringProp("status"), "running") && owns(svc) {
			in.RunningServices = append(in.RunningServices, svc)
		}
	}
	return in
}

// AssemblePaneSummaryInput filters pane turns and services into PaneSummaryInput and reports
// whether there are no unread turns and no running services (empty == true).
func AssemblePaneSummaryInput(pane Record, taskTitle, projTitle string, allTurns, allDocs, allLinks, allSvcs []Record) (PaneSummaryInput, bool) {
	var unreadTurns, runningSvcs []Record
	for _, t := range allTurns {
		if t.BoolProp("unread") {
			unreadTurns = append(unreadTurns, t)
		}
	}
	for _, svc := range allSvcs {
		if strings.EqualFold(svc.StringProp("status"), "running") {
			runningSvcs = append(runningSvcs, svc)
		}
	}
	turns := unreadTurns
	if len(turns) == 0 {
		turns = allTurns
	}
	return PaneSummaryInput{
		Pane: pane, Turns: turns, Documents: allDocs, Links: allLinks,
		RunningServices: runningSvcs, TaskTitle: taskTitle, ProjectTitle: projTitle,
	}, len(unreadTurns) == 0 && len(runningSvcs) == 0
}

// AssembleLaneSummaryInput filters flat store record lists into a LaneSummaryInput for one lane,
// collecting child lanes, linked tasks, linked panes, turns, docs, links, and running services.
func AssembleLaneSummaryInput(
	lane Record, projTitle string,
	linkedTaskIDs, linkedPaneIDs []string,
	allLanes, allTasks, allPanes, allTurns, allDocs, allLinks, allSvcs []Record,
) LaneSummaryInput {
	in := LaneSummaryInput{Lane: lane, ProjectTitle: projTitle}
	laneSet := map[string]bool{lane.ID: true}
	for added := true; added; {
		added = false
		for _, ch := range allLanes {
			if !laneSet[ch.ID] && laneSet[ch.StringProp("parentId")] {
				laneSet[ch.ID] = true
				in.ChildLanes = append(in.ChildLanes, ch)
				added = true
			}
		}
	}

	taskSet, paneSet := map[string]bool{}, map[string]bool{}
	addID := func(set map[string]bool, id string) {
		if id = strings.TrimSpace(id); id != "" {
			set[id] = true
		}
	}
	addID(taskSet, lane.StringProp("taskId"))
	addID(paneSet, lane.StringProp("paneId"))
	addID(paneSet, lane.StringProp("orchestratorPaneId"))
	for _, ch := range in.ChildLanes {
		addID(taskSet, ch.StringProp("taskId"))
		addID(paneSet, ch.StringProp("paneId"))
		addID(paneSet, ch.StringProp("orchestratorPaneId"))
	}
	for _, id := range linkedTaskIDs {
		addID(taskSet, id)
	}
	for _, id := range linkedPaneIDs {
		addID(paneSet, id)
	}
	for _, tk := range allTasks {
		if taskSet[tk.ID] {
			in.Tasks = append(in.Tasks, tk)
		}
	}
	for _, p := range allPanes {
		if paneSet[p.ID] || laneSet[p.StringProp("laneId")] || taskSet[p.StringProp("taskId")] {
			in.Panes = append(in.Panes, p)
			paneSet[p.ID] = true
		}
	}
	owns := func(r Record) bool {
		return laneSet[r.StringProp("laneId")] || paneSet[r.StringProp("paneId")] || taskSet[r.StringProp("taskId")]
	}
	filterOwned := func(recs []Record, runningOnly bool) []Record {
		var out []Record
		for _, r := range recs {
			if (!runningOnly || strings.EqualFold(r.StringProp("status"), "running")) && owns(r) {
				out = append(out, r)
			}
		}
		return out
	}
	in.Turns = filterOwned(allTurns, false)
	slices.SortStableFunc(in.Turns, func(a, b Record) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	in.Documents = filterOwned(allDocs, false)
	in.Links = filterOwned(allLinks, false)
	in.RunningServices = filterOwned(allSvcs, true)
	return in
}

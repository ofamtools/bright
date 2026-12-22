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

package store

import (
	"context"
	"os"

	"bright/internal/domain"
)

// SeedDemo populates a rich, realistic workspace showcasing multi-agent sessions,
// hierarchical tasks (with stable outliner ordering), pipelines with 5 tasks
// at different stages, and custom minor-mode nouns
// (PRs, Slack messages, videos, links).
func SeedDemo(ctx context.Context, s *Store) error {
	cwd, _ := os.Getwd()
	if cwd == "" {
		cwd = "."
	}

	// Hierarchical tasks with explicit `order` for effortless outliner editing (o / O / Enter / Backspace)
	tasks := []struct {
		id    string
		props map[string]any
	}{
		{"task-01", map[string]any{"title": "Ship Bright v1 Zero-Lag Multiplexer", "status": "in_progress", "priority": "p0", "level": 1, "order": 100, "harness": "claude", "cwd": cwd, "starred": true}},
		{"task-02", map[string]any{"title": "Wire Mode-2026 cell-diff renderer", "status": "done", "priority": "p0", "level": 2, "order": 110, "parentId": "task-01", "harness": "claude", "cwd": cwd}},
		{"task-03", map[string]any{"title": "Verify 4 agent harnesses (claude, codex, agy, omp)", "status": "in_progress", "priority": "p0", "level": 2, "order": 120, "parentId": "task-01", "harness": "codex", "cwd": cwd}},
		{"task-04", map[string]any{"title": "Add Emacs minor-mode bindings for PR / Slack / Video / Link", "status": "review", "priority": "p1", "level": 2, "order": 130, "parentId": "task-01", "harness": "antigravity", "cwd": cwd}},
		{"task-05", map[string]any{"title": "7-Step Deterministic TDD Pipeline Rollout", "status": "in_progress", "priority": "p1", "level": 1, "order": 200, "harness": "omp", "cwd": cwd}},
		{"task-06", map[string]any{"title": "Add JSON & Markdown live file watcher", "status": "todo", "priority": "p1", "level": 2, "order": 210, "parentId": "task-05", "harness": "antigravity", "cwd": cwd}},
		{"task-07", map[string]any{"title": "Unify Vim motions into Catalog actions", "status": "in_progress", "priority": "p1", "level": 2, "order": 220, "parentId": "task-05", "harness": "claude", "cwd": cwd}},
		{"task-08", map[string]any{"title": "Tasks drawer outliner editing (o/O/Enter/Backspace)", "status": "in_progress", "priority": "p0", "level": 2, "order": 230, "parentId": "task-05", "harness": "codex", "cwd": cwd}},
		{"task-09", map[string]any{"title": "Agent-authored custom UI pages (ui.page JSON)", "status": "review", "priority": "p1", "level": 2, "order": 240, "parentId": "task-05", "harness": "claude", "cwd": cwd}},
		{"task-10", map[string]any{"title": "Mode-2026 zero-alloc framebuffer & PTY replies", "status": "done", "priority": "p0", "level": 2, "order": 250, "parentId": "task-05", "harness": "antigravity", "cwd": cwd}},
	}
	for _, t := range tasks {
		if err := ensure(ctx, s, "task", t.id, t.props); err != nil {
			return err
		}
	}

	// Feed turns across multiple agents
	turns := []struct {
		id    string
		props map[string]any
	}{
		{"turn-01", map[string]any{
			"title": "Wire Mode-2026 framebuffer",
			"role":  "user", "status": "working", "harness": "claude", "taskId": "task-01",
			"prompt":   "Wire the double-buffered framebuffer and coalesced PTY dirty-bit wakeup.",
			"response": "Step 1: attach VT100 flat cell grid\nStep 2: coalesce 32KB PTY chunks at 60Hz\nStep 3: emit minimal SGR diff wrapped in Mode 2026\nStep 4: benchmark 220x60 frame under 0.03ms (0 B/op)",
			"unread":   true, "pinned": true, "starred": true,
		}},
		{"turn-02", map[string]any{
			"title": "Verify CLI/MCP/Keymap parity",
			"role":  "user", "status": "queued", "harness": "codex", "taskId": "task-03",
			"prompt":   "Run parity verification across CLI subcommands, MCP tools/list, and keybindings.",
			"response": "Queued for codex runner...",
			"unread":   true,
		}},
		{"turn-03", map[string]any{
			"title": "Implement stackable minor modes",
			"role":  "agent", "status": "done", "harness": "antigravity", "taskId": "task-04",
			"prompt":   "Implement stackable Emacs minor modes for PR, Slack, Video, and Link elements.",
			"response": "Added minor.pr, minor.slack_message, minor.video, minor.link with single-key contextual actions, Inspector top actions, and footer hints.",
			"unread":   false,
		}},
		{"turn-04", map[string]any{
			"title": "Repaint theme colours immediately",
			"role":  "user", "status": "answered", "harness": "omp", "taskId": "task-05",
			"prompt":   "Editing a theme colour in Config should repaint the running app immediately.",
			"response": "Theme records are subscribed via store.Subscribe; any commit reloads active tokens and marks the screen dirty.",
			"unread":   false,
		}},
	}
	for _, tr := range turns {
		if err := ensure(ctx, s, "turn", tr.id, tr.props); err != nil {
			return err
		}
	}

	if err := seedDemoPipelines(ctx, s, cwd); err != nil {
		return err
	}

	// Custom minor-mode domain elements: PR, Slack message, Video, Link
	if err := ensure(ctx, s, "pr", "pr-142", map[string]any{
		"title":  "feat(render): Mode 2026 synchronized cell diffing",
		"repo":   "unixsuperhero/bright",
		"number": 142,
		"branch": "feat/sync-cell-diff",
		"status": "open",
		"checks": "passing",
		"url":    "https://github.com/unixsuperhero/bright/pull/142",
		"taskId": "task-01",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "pr", "pr-145", map[string]any{
		"title":  "feat(keymap): Emacs minor-mode binding stack",
		"repo":   "unixsuperhero/bright",
		"number": 145,
		"branch": "feat/minor-modes",
		"status": "approved",
		"checks": "passing",
		"url":    "https://github.com/unixsuperhero/bright/pull/145",
		"taskId": "task-04",
	}); err != nil {
		return err
	}

	if err := ensure(ctx, s, "slack_message", "slk-801", map[string]any{
		"title":   "Can we support omp and antigravity alongside claude and codex?",
		"channel": "#agent-ops",
		"author":  "@alex",
		"body":    "We want to run claude, codex, agy, and omp simultaneously on one screen without switching tabs.",
		"status":  "open",
		"unread":  true,
		"url":     "https://slack.example.com/archives/C01/p1734730001",
	}); err != nil {
		return err
	}

	if err := ensure(ctx, s, "video", "vid-01", map[string]any{
		"title":      "bright-demo-60fps-capture.mp4",
		"path":       "~/Movies/bright-demo-60fps-capture.mp4",
		"duration":   "02:14",
		"resolution": "3456x2234",
		"status":     "raw",
	}); err != nil {
		return err
	}

	if err := ensure(ctx, s, "link", "lnk-01", map[string]any{
		"title":  "Synchronized Output Spec (DEC Mode 2026)",
		"url":    "https://gist.github.com/christianparpart/d8a62cc1ab659194337d73e399004036",
		"topic":  "terminal-performance",
		"status": "saved",
		"taskId": "task-01",
		"paneId": "pane-shell",
	}); err != nil {
		return err
	}

	// Captured Documents, Code Snippets, Agent Questions & Owner Q&As (all task-anchored!)
	if err := ensure(ctx, s, "document", "doc-arch", map[string]any{
		"title":  "Design Principles & DB Schema",
		"path":   "docs/design-principles-and-architecture.md",
		"format": "md",
		"status": "final",
		"taskId": "task-01",
		"paneId": "pane-shell",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "document", "doc-state", map[string]any{
		"title":  "State, Focus & Motion Mechanics",
		"path":   "docs/state-focus-and-motions.md",
		"format": "md",
		"status": "final",
		"taskId": "task-01",
		"paneId": "pane-shell",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "snippet", "snp-diff", map[string]any{
		"title":    "[go] Mode-2026 zero-alloc diff flush",
		"language": "go",
		"code":     "s.buf.WriteString(\"\\x1b[?2026h\\x1b[?25l\")\n// emit only changed cells\ns.buf.WriteString(\"\\x1b[?2026l\")",
		"taskId":   "task-01",
		"paneId":   "pane-shell",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "question", "qst-agent-01", map[string]any{
		"title":       "Should pr.approve run `gh pr review --approve` immediately or ask for confirmation first?",
		"details":     "Approving immediately saves a keypress when triaging small PRs; a confirmation dialog adds a safety check before posting to GitHub.",
		"direction":   "from_agent",
		"status":      "open",
		"choices":     []string{"Run immediately via gh CLI", "Prompt confirm dialog first"},
		"recommended": "Run immediately via gh CLI",
		"groupId":     "grp-pr-workflow",
		"groupTitle":  "PR Review & Approval Workflow",
		"taskId":      "task-01",
		"paneId":      "pane-shell",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "question", "qst-agent-02", map[string]any{
		"title":       "After approving a PR, should bright automatically mark linked tasks as done or keep them in review?",
		"details":     "Keeping tasks in review waits for CI merge; marking done immediately closes the loop right from the PR action.",
		"direction":   "from_agent",
		"status":      "open",
		"choices":     []string{"Keep in review until merged", "Mark linked tasks done immediately"},
		"recommended": "Keep in review until merged",
		"groupId":     "grp-pr-workflow",
		"groupTitle":  "PR Review & Approval Workflow",
		"taskId":      "task-01",
		"paneId":      "pane-shell",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "question", "qst-agent-03", map[string]any{
		"title":      "Any default review comment template or checklist items to include when approving PRs?",
		"details":    "Leave blank to approve without a body, or enter a short template / checklist note.",
		"direction":  "from_agent",
		"status":     "open",
		"groupId":    "grp-pr-workflow",
		"groupTitle": "PR Review & Approval Workflow",
		"taskId":     "task-01",
		"paneId":     "pane-shell",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "question", "qst-user-01", map[string]any{
		"title":     "How fast is the 220x60 cell framebuffer diff?",
		"direction": "from_user",
		"status":    "answered",
		"answer":    "29.6 microseconds per frame (0 B/op, 0 allocs/op) on Apple M1 Max.",
		"taskId":    "task-01",
	}); err != nil {
		return err
	}

	// Demo recurring schedule / agent loop & reminder
	if err := ensure(ctx, s, "schedule", "sched-pr-watch", map[string]any{
		"title":        "PR Checks & Review Loop (every 10m)",
		"enabled":      false,
		"everySeconds": 600,
		"maxRuns":      0,
		"runCount":     0,
		"action":       "pane.spawn",
		"harness":      "claude",
		"prompt":       "Check open PRs for task-01, summarize any failing CI checks, and report back.",
		"taskId":       "task-01",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "schedule", "sched-standup", map[string]any{
		"title":        "Hourly Focus Check-In Reminder",
		"enabled":      false,
		"everySeconds": 3600,
		"maxRuns":      0,
		"runCount":     0,
		"action":       "question.ask",
		"args":         map[string]any{"title": "Hourly check-in: are all active agents still aligned with top priority?", "direction": "from_agent"},
		"taskId":       "task-01",
	}); err != nil {
		return err
	}

	// Demo first-class Projects (with icon, color, themeId, and M:N links across tasks & artifacts)
	if err := ensure(ctx, s, "project", "proj-bright", map[string]any{
		"title":       "Bright Core",
		"icon":        "✦",
		"color":       "violet",
		"themeId":     "obsidian",
		"status":      "active",
		"description": "Core TUI runtime, data-first graph, and agent workflows.",
	}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "project", "proj-tui-perf", map[string]any{
		"title":       "60fps Rendering",
		"icon":        "⚡",
		"color":       "emerald",
		"themeId":     "emerald",
		"status":      "active",
		"description": "Zero-alloc framebuffer diffing and synchronized terminal output.",
	}); err != nil {
		return err
	}

	// Wire semantic relations
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "in_project", domain.Ref{Kind: "project", ID: "proj-bright"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "in_project", domain.Ref{Kind: "project", ID: "proj-tui-perf"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-04"}, "in_project", domain.Ref{Kind: "project", ID: "proj-bright"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-05"}, "in_project", domain.Ref{Kind: "project", ID: "proj-bright"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "link", ID: "lnk-01"}, "in_project", domain.Ref{Kind: "project", ID: "proj-bright"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "link", ID: "lnk-01"}, "in_project", domain.Ref{Kind: "project", ID: "proj-tui-perf"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "document", ID: "doc-arch"}, "in_project", domain.Ref{Kind: "project", ID: "proj-bright"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "document", ID: "doc-state"}, "in_project", domain.Ref{Kind: "project", ID: "proj-bright"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "snippet", ID: "snp-diff"}, "in_project", domain.Ref{Kind: "project", ID: "proj-tui-perf"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "tracks", domain.Ref{Kind: "pr", ID: "pr-142"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "has_artifact", domain.Ref{Kind: "document", ID: "doc-arch"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "has_artifact", domain.Ref{Kind: "snippet", ID: "snp-diff"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "asks", domain.Ref{Kind: "question", ID: "qst-agent-01"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-04"}, "tracks", domain.Ref{Kind: "pr", ID: "pr-145"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "references", domain.Ref{Kind: "link", ID: "lnk-01"}, nil)

	return nil
}

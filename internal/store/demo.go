package store

import (
	"context"
	"os"

	"bright/internal/domain"
)

// SeedDemo populates a rich, realistic workspace showcasing multi-agent sessions,
// hierarchical tasks (with stable outliner ordering), the 7-step deterministic+AI
// TDD pipeline with 5 tasks at different stages, and custom minor-mode nouns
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

	// 1. Flagship 7-Step Deterministic TDD + Hill-Climbing Pipeline (adapted from mtm-next)
	tddSteps := []map[string]any{
		{
			"id": "s1-spec", "name": "Spec & Design", "kind": "agent", "harness": "antigravity",
			"prompt": "Write zero-ambiguity spec with disjoint ownedGlobs, all UI states (empty/loading/populated/error/esc), wiring map, and observable acceptance criteria for {{taskId}}.",
		},
		{
			"id": "s2-tdd", "name": "Red TDD Contract", "kind": "agent", "harness": "claude",
			"prompt": "Translate acceptance criteria for {{taskId}} into deterministic failing behavioral + keystroke tests before production code. Emit lockedFiles[] manifest.",
		},
		{
			"id": "s3-impl", "name": "Hill-Climb Impl", "kind": "agent", "harness": "codex",
			"prompt": "Implement {{taskId}} strictly inside ownedGlobs until all locked contract tests turn green. Never modify lockedFiles[].",
		},
		{
			"id": "s4-gate", "name": "Affected Tests & UX Gate", "kind": "shell",
			"command": "go vet ./... && go test -count=1 ./internal/archtest ./internal/keymap ./internal/render",
		},
		{
			"id": "s5-qa", "name": "1-by-1 QA Checklist", "kind": "gate",
			"expect": "PASS",
			"prompt": "Build isolated trial binary and verify How-to-Get-There, What-to-Test, Expected Result, and 8 standing UX checks.",
		},
		{
			"id": "s6-review", "name": "Arch Review", "kind": "agent", "harness": "antigravity",
			"prompt": "Strictly read-only 8-point architecture & encapsulation review of {{taskId}} diff. Emit ACCEPT or REVISE with Before/After fixes.",
		},
		{
			"id": "s7-land", "name": "Conflict-Safe Merge", "kind": "record",
			"action": "record.set",
			"args":   map[string]any{"kind": "task", "id": "task-05", "key": "status", "value": "done"},
		},
	}

	if err := ensure(ctx, s, "pipeline", "pipe-tdd-7step", map[string]any{
		"title":       "OFAM 7-Step TDD & Hill-Climbing Pipeline",
		"description": "Deterministic orchestration + narrow LLM stages: Spec -> Red TDD -> Hill-Climb -> Affected Tests/UX Gate -> 1-by-1 QA -> Arch Review -> Conflict-Safe Merge.",
		"status":      "running",
		"taskId":      "task-05",
		"cwd":         cwd,
		"steps":       tddSteps,
		"lastRunId":   "run-tdd-3",
	}); err != nil {
		return err
	}
	// Seed first-class editable `step` records for pipe-tdd-7step
	for i, stp := range tddSteps {
		stepID, _ := stp["id"].(string)
		props := map[string]any{
			"pipelineId": "pipe-tdd-7step",
			"order":      (i + 1) * 10,
			"name":       stp["name"],
			"title":      stp["name"],
			"stepKind":   stp["kind"],
			"harness":    stp["harness"],
			"prompt":     stp["prompt"],
			"command":    stp["command"],
			"expect":     stp["expect"],
			"action":     stp["action"],
		}
		if err := ensure(ctx, s, "step", "step-tdd-"+stepID, props); err != nil {
			return err
		}
	}

	// 5 Realistic Tasks in Various Stages of the 7-Step Pipeline!
	demoRuns := []struct {
		id    string
		props map[string]any
	}{
		{
			id: "run-tdd-1",
			props: map[string]any{
				"pipelineId":  "pipe-tdd-7step",
				"taskId":      "task-06",
				"taskTitle":   "Add JSON & Markdown live file watcher",
				"status":      "queued",
				"currentStep": "1. Spec & Design",
				"summary":     "Prepped & queued — waiting for Spec Architect slot (antigravity)",
				"stepLogs": []map[string]any{
					{"id": "s1-spec", "name": "1. Spec & Design", "kind": "agent", "status": "queued", "output": "Context bundle staged (repo-conventions + store.go); ready to dispatch antigravity."},
					{"id": "s2-tdd", "name": "2. Red TDD Contract", "kind": "agent", "status": "pending", "output": ""},
					{"id": "s3-impl", "name": "3. Hill-Climb Impl", "kind": "agent", "status": "pending", "output": ""},
					{"id": "s4-gate", "name": "4. Affected Tests & UX Gate", "kind": "shell", "status": "pending", "output": ""},
					{"id": "s5-qa", "name": "5. 1-by-1 QA Checklist", "kind": "gate", "status": "pending", "output": ""},
					{"id": "s6-review", "name": "6. Arch Review", "kind": "agent", "status": "pending", "output": ""},
					{"id": "s7-land", "name": "7. Conflict-Safe Merge", "kind": "record", "status": "pending", "output": ""},
				},
			},
		},
		{
			id: "run-tdd-2",
			props: map[string]any{
				"pipelineId":  "pipe-tdd-7step",
				"taskId":      "task-07",
				"taskTitle":   "Unify Vim motions into Catalog actions",
				"status":      "running",
				"currentStep": "2. Red TDD Contract",
				"summary":     "claude writing failing keystroke contract tests & lockedFiles manifest",
				"stepLogs": []map[string]any{
					{"id": "s1-spec", "name": "1. Spec & Design", "kind": "agent", "status": "passed", "durationMs": 41200, "output": "ownedGlobs: [internal/catalog/builtins.go, internal/app/app.go] · 6 acceptance criteria locked."},
					{"id": "s2-tdd", "name": "2. Red TDD Contract", "kind": "agent", "status": "running", "durationMs": 18400, "output": "Authoring TestVimMotionsViaCatalog in internal/app/app_test.go (proving red failure)..."},
					{"id": "s3-impl", "name": "3. Hill-Climb Impl", "kind": "agent", "status": "pending", "output": ""},
					{"id": "s4-gate", "name": "4. Affected Tests & UX Gate", "kind": "shell", "status": "pending", "output": ""},
					{"id": "s5-qa", "name": "5. 1-by-1 QA Checklist", "kind": "gate", "status": "pending", "output": ""},
					{"id": "s6-review", "name": "6. Arch Review", "kind": "agent", "status": "pending", "output": ""},
					{"id": "s7-land", "name": "7. Conflict-Safe Merge", "kind": "record", "status": "pending", "output": ""},
				},
			},
		},
		{
			id: "run-tdd-3",
			props: map[string]any{
				"pipelineId":  "pipe-tdd-7step",
				"taskId":      "task-08",
				"taskTitle":   "Tasks drawer outliner editing (o/O/Enter/Backspace)",
				"status":      "running",
				"currentStep": "3. Hill-Climb Impl",
				"summary":     "codex hill-climbing in worktree — 4/5 locked contract tests green",
				"stepLogs": []map[string]any{
					{"id": "s1-spec", "name": "1. Spec & Design", "kind": "agent", "status": "passed", "durationMs": 36800, "output": "Spec signed off: T focuses drawer, ctrl+w w switches panes, Esc never deletes blank tasks."},
					{"id": "s2-tdd", "name": "2. Red TDD Contract", "kind": "agent", "status": "passed", "durationMs": 29100, "output": "Locked 5 failing tests in internal/app/outliner_test.go (contractSHA=8f3c91a)."},
					{"id": "s3-impl", "name": "3. Hill-Climb Impl", "kind": "agent", "status": "running", "durationMs": 54300, "output": "Passing: o below, O push-down, Enter insert, Esc keep-blank. Fixing Backspace merge cursor..."},
					{"id": "s4-gate", "name": "4. Affected Tests & UX Gate", "kind": "shell", "status": "pending", "output": ""},
					{"id": "s5-qa", "name": "5. 1-by-1 QA Checklist", "kind": "gate", "status": "pending", "output": ""},
					{"id": "s6-review", "name": "6. Arch Review", "kind": "agent", "status": "pending", "output": ""},
					{"id": "s7-land", "name": "7. Conflict-Safe Merge", "kind": "record", "status": "pending", "output": ""},
				},
			},
		},
		{
			id: "run-tdd-4",
			props: map[string]any{
				"pipelineId":  "pipe-tdd-7step",
				"taskId":      "task-09",
				"taskTitle":   "Agent-authored custom UI pages (ui.page JSON)",
				"status":      "review",
				"currentStep": "5. 1-by-1 QA Checklist",
				"summary":     "Deterministic gates green in 4.1s — walking 1-by-1 QA checklist (3/5 passed)",
				"stepLogs": []map[string]any{
					{"id": "s1-spec", "name": "1. Spec & Design", "kind": "agent", "status": "passed", "durationMs": 44000, "output": "Declarative ViewNode JSON schema: stack, split, table, card, badge, markdown."},
					{"id": "s2-tdd", "name": "2. Red TDD Contract", "kind": "agent", "status": "passed", "durationMs": 31500, "output": "Locked 4 MCP ui.create_page -> render round-trip tests."},
					{"id": "s3-impl", "name": "3. Hill-Climb Impl", "kind": "agent", "status": "passed", "durationMs": 92000, "output": "All locked tests green; zero changes to lockedFiles[]."},
					{"id": "s4-gate", "name": "4. Affected Tests & UX Gate", "kind": "shell", "status": "passed", "durationMs": 4120, "output": "contractSHA verified · go vet ok · 13/13 packages PASS · encapsulation 0 violations."},
					{"id": "s5-qa", "name": "5. 1-by-1 QA Checklist", "kind": "gate", "status": "running", "durationMs": 12000, "output": "Trial build /tmp/bright-qa-09 · [3/5] checked: MCP page live mount, resize reflow, Esc focus return."},
					{"id": "s6-review", "name": "6. Arch Review", "kind": "agent", "status": "pending", "output": ""},
					{"id": "s7-land", "name": "7. Conflict-Safe Merge", "kind": "record", "status": "pending", "output": ""},
				},
			},
		},
		{
			id: "run-tdd-5",
			props: map[string]any{
				"pipelineId":  "pipe-tdd-7step",
				"taskId":      "task-10",
				"taskTitle":   "Mode-2026 zero-alloc framebuffer & PTY replies",
				"status":      "passed",
				"currentStep": "",
				"summary":     "All 7 steps passed — 29.6us/frame (0 allocs), conflict-free merge landed",
				"stepLogs": []map[string]any{
					{"id": "s1-spec", "name": "1. Spec & Design", "kind": "agent", "status": "passed", "durationMs": 32000, "output": "Flat []vt.Cell double buffer + DEC Mode 2026 + DSR/DA/OSC replies."},
					{"id": "s2-tdd", "name": "2. Red TDD Contract", "kind": "agent", "status": "passed", "durationMs": 22400, "output": "Locked TestScreenZeroLag220x60Budget & TestTerminalCapabilityReplies."},
					{"id": "s3-impl", "name": "3. Hill-Climb Impl", "kind": "agent", "status": "passed", "durationMs": 71800, "output": "Implemented zero-alloc diff flush and PTY reply hook."},
					{"id": "s4-gate", "name": "4. Affected Tests & UX Gate", "kind": "shell", "status": "passed", "durationMs": 3400, "output": "BenchmarkScreenDiff220x60: 29,637 ns/op, 0 B/op, 0 allocs/op · -race clean."},
					{"id": "s5-qa", "name": "5. 1-by-1 QA Checklist", "kind": "gate", "status": "passed", "durationMs": 19500, "output": "5/5 QA items passed across claude, codex, agy, and omp live PTYs."},
					{"id": "s6-review", "name": "6. Arch Review", "kind": "agent", "status": "passed", "durationMs": 24100, "output": "APPROVE — zero exported fields, clean unidirectional DAG."},
					{"id": "s7-land", "name": "7. Conflict-Safe Merge", "kind": "record", "status": "passed", "durationMs": 1420, "output": "Conflict matrix clear -> merged cleanly -> worktree removed."},
				},
			},
		},
	}
	for _, r := range demoRuns {
		r.props["title"] = "7-Step TDD · " + domain.FormatValue(r.props["taskTitle"])
		if err := ensure(ctx, s, "run", r.id, r.props); err != nil {
			return err
		}
		_, _ = s.Relate(ctx, domain.Ref{Kind: "run", ID: r.id}, "executes", domain.Ref{Kind: "pipeline", ID: "pipe-tdd-7step"}, nil)
		if tid, ok := r.props["taskId"].(string); ok && tid != "" {
			_, _ = s.Relate(ctx, domain.Ref{Kind: "run", ID: r.id}, "tracks", domain.Ref{Kind: "task", ID: tid}, nil)
		}
	}

	// 2. Fast runnable deterministic smoke pipeline (press `r` to watch live execution!)
	verifySteps := []map[string]any{
		{"id": "step-1", "name": "Check workspace status", "kind": "shell", "command": "pwd && ls -la | head -n 8"},
		{"id": "step-2", "name": "Verify Go toolchain", "kind": "shell", "command": "go version"},
		{"id": "step-3", "name": "Gate: output contains go1", "kind": "gate", "expect": "go1"},
		{"id": "step-4", "name": "Mark task in_progress", "kind": "record", "action": "record.set", "args": map[string]any{"kind": "task", "id": "task-01", "key": "status", "value": "in_progress"}},
		{"id": "step-5", "name": "Log pipeline turn", "kind": "record", "action": "turn.create", "args": map[string]any{"role": "system", "status": "done", "harness": "pipeline", "taskId": "task-01", "prompt": "Deterministic pipeline verification completed."}},
	}
	if err := ensure(ctx, s, "pipeline", "pipe-verify", map[string]any{
		"title":       "Deterministic Build, Test & Record Gate",
		"description": "Runnable local deterministic pipeline: executes shell checks, gates output, and updates task/turn records with zero LLM cost.",
		"status":      "ready",
		"taskId":      "task-01",
		"cwd":         cwd,
		"steps":       verifySteps,
	}); err != nil {
		return err
	}
	for i, stp := range verifySteps {
		stepID, _ := stp["id"].(string)
		_ = ensure(ctx, s, "step", "step-ver-"+stepID, map[string]any{
			"pipelineId": "pipe-verify",
			"order":      (i + 1) * 10,
			"name":       stp["name"],
			"title":      stp["name"],
			"stepKind":   stp["kind"],
			"command":    stp["command"],
			"expect":     stp["expect"],
			"action":     stp["action"],
			"args":       stp["args"],
		})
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
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-05"}, "automates", domain.Ref{Kind: "pipeline", ID: "pipe-tdd-7step"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "automates", domain.Ref{Kind: "pipeline", ID: "pipe-verify"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-04"}, "tracks", domain.Ref{Kind: "pr", ID: "pr-145"}, nil)
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: "task-01"}, "references", domain.Ref{Kind: "link", ID: "lnk-01"}, nil)

	return nil
}

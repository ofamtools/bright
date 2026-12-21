package fable

// Fake records from bright's world. Every call returns a fresh copy.

type agentRow struct {
	id, name, model, task, state, note string
	mins, tokens                       int
}

func agents() []agentRow {
	return []agentRow{
		{"p-41", "daemon-mux", "fable-5.2", "T-212", "working", "rewriting socket handshake retry", 38, 184200},
		{"p-42", "pr-babysit", "opus-5.5", "T-207", "needs_input", "merge #318 with 1 failing optional check?", 12, 62100},
		{"p-43", "store-migrate", "sol-6.1", "T-219", "working", "backfilling lane.project on 1,204 rows", 71, 240800},
		{"p-44", "docs-handoff", "sonnet-5.5", "T-198", "idle", "waiting for review of v0.3.0 notes", 143, 28400},
		{"p-45", "keymap-audit", "astra-6.3", "T-221", "blocked", "archtest: cross-receiver access in form.go", 9, 51300},
		{"p-46", "worktree-gc", "haiku-5.5", "T-204", "done", "removed 6 merged worktrees, freed 1.8 GB", 26, 19700},
		{"p-47", "pipeline-ci", "opus-5.5", "T-215", "working", "bisecting flaky vt resize test", 54, 97600},
		{"p-48", "question-triage", "fable-5.2", "T-223", "needs_input", "which default for scheduler jitter?", 4, 8800},
	}
}

type taskRow struct {
	id, title, status, project, prio, owner string
	lanes                                   int
}

func tasks() []taskRow {
	return []taskRow{
		{"T-212", "Detached daemon survives TUI restart", "in_progress", "bright", "p0", "daemon-mux", 3},
		{"T-207", "Reusable PR create and babysit steps", "review", "bright", "p1", "pr-babysit", 2},
		{"T-219", "Repo and Worktree nouns in the store", "in_progress", "bright", "p1", "store-migrate", 4},
		{"T-198", "Session handoff doc for v0.3.0", "done", "docs", "p2", "docs-handoff", 1},
		{"T-221", "Keymap clash audit across modes", "blocked", "bright", "p1", "keymap-audit", 1},
		{"T-204", "Delayed safe worktree cleanup", "done", "bright", "p2", "worktree-gc", 1},
		{"T-215", "Pipeline engine: retry with backoff", "in_progress", "pipeline", "p0", "pipeline-ci", 2},
		{"T-223", "Scheduler jitter and missed-run policy", "open", "scheduler", "p2", "question-triage", 0},
		{"T-225", "Prototype gallery for TUI templates", "in_progress", "bright", "p1", "", 4},
		{"T-226", "Unix socket tutorial: interactive steps", "open", "docs", "p3", "", 0},
		{"T-229", "Signals extractor misses OSC 133 marks", "open", "signals", "p1", "", 0},
		{"T-231", "Theme records drive the palette live", "queued", "bright", "p2", "", 1},
	}
}

type prRow struct {
	num                                  int
	title, branch, state, checks, author string
	add, del, mins                       int
}

func prs() []prRow {
	return []prRow{
		{318, "Detached daemon with Unix socket mux", "lane/daemon-mux", "review", "failing", "daemon-mux", 1840, 212, 95},
		{321, "Repo/Worktree nouns and manifest handoff", "lane/store-migrate", "open", "running", "store-migrate", 964, 88, 40},
		{316, "Delayed safe worktree cleanup", "lane/worktree-gc", "merged", "passing", "worktree-gc", 301, 47, 1440},
		{322, "Pipeline retry with exponential backoff", "lane/pipeline-ci", "draft", "running", "pipeline-ci", 412, 31, 22},
		{319, "Keymap: forbid cross-mode clashes", "lane/keymap-audit", "open", "failing", "keymap-audit", 127, 19, 310},
		{314, "Session handoff doc for v0.3.0", "lane/docs-handoff", "merged", "passing", "docs-handoff", 188, 0, 2900},
		{323, "Prototype component contract", "proto/contract", "review", "passing", "question-triage", 652, 4, 180},
	}
}

type stageRow struct {
	name, state string
	secs        int
}

type pipeRow struct {
	name, trigger, state string
	stages               []stageRow
}

func pipelines() []pipeRow {
	return []pipeRow{
		{"release-0.4", "tag v0.4.0-rc1", "running", []stageRow{
			{"plan", "done", 14}, {"implement", "done", 1260}, {"gofmt + vet", "done", 22},
			{"test", "running", 148}, {"neon review", "queued", 0}, {"open PR", "queued", 0}, {"babysit", "queued", 0}}},
		{"pr-318-babysit", "push lane/daemon-mux", "failed", []stageRow{
			{"fetch", "done", 3}, {"ci watch", "failed", 412}, {"fix", "queued", 0}, {"merge", "queued", 0}}},
		{"nightly-archtest", "schedule 02:00", "done", []stageRow{
			{"checkout", "done", 2}, {"archtest", "done", 41}, {"report", "done", 1}}},
		{"docs-publish", "merge #314", "done", []stageRow{
			{"render", "done", 9}, {"link check", "done", 17}, {"publish", "done", 4}}},
		{"worktree-gc", "schedule hourly", "queued", []stageRow{
			{"scan", "queued", 0}, {"wait 30m", "queued", 0}, {"remove", "queued", 0}}},
	}
}

type questionRow struct {
	id, from, text string
	options        []string
	mins           int
}

func questions() []questionRow {
	return []questionRow{
		{"Q-31", "pr-babysit", "Merge #318 while the optional lint check is red?",
			[]string{"Merge now", "Wait for lint", "Re-run the check"}, 12},
		{"Q-32", "question-triage", "Which default for scheduler jitter?",
			[]string{"None", "Up to 30s", "Up to 10% of the interval"}, 4},
		{"Q-29", "store-migrate", "Backfill lane.project from the task, or leave empty?",
			[]string{"Backfill from task", "Leave empty"}, 66},
		{"Q-27", "keymap-audit", "ctrl+t clashes in insert mode. Which binding keeps it?",
			[]string{"readline transpose", "new tab", "Unbind both"}, 190},
	}
}

type docRow struct {
	title, kind, task string
	lines, mins       int
}

func docs() []docRow {
	return []docRow{
		{"Daemon handshake: retry design", "design", "T-212", 214, 35},
		{"v0.3.0 session handoff", "handoff", "T-198", 96, 1500},
		{"Worktree cleanup runbook", "runbook", "T-204", 58, 2880},
		{"Pipeline retry: backoff table", "design", "T-215", 131, 80},
		{"Keymap clash report", "report", "T-221", 77, 300},
		{"Prototype component contract", "spec", "T-225", 100, 200},
	}
}

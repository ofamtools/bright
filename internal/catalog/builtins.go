package catalog

// BuiltinActions declares the complete data-driven action catalog.
// Every action listed here automatically appears in:
//  1. Keybindings (Vim major + Emacs minor modes)
//  2. Command Palette (':' / ';')
//  3. Contextual Help ('?') & Inspector Top Actions
//  4. CLI subcommands ('bright <noun> <verb>')
//  5. MCP Server Tools ('bright mcp serve')
func BuiltinActions() []ActionSpec {
	return []ActionSpec{
		// --- Universal Atomic Record & Schema Actions ---
		{
			ID: "record.list", Noun: "record", Verb: "list",
			Title: "List records", Description: "Query records of any noun kind with optional search and filters.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Description: "Noun kind (task, pane, pr, slack_message, video, link, or custom)"},
				{Name: "search", Type: "string", Description: "Case-insensitive substring filter"},
				{Name: "limit", Type: "int", Description: "Maximum rows to return"},
			},
		},
		{
			ID: "record.show", Noun: "record", Verb: "show",
			Title: "Show record", Description: "Inspect all properties and relations of any record.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "id", Type: "string", Required: true},
			},
		},
		{
			ID: "record.create", Noun: "record", Verb: "create",
			Title: "Create record", Description: "Create a record of any noun kind (even brand new kinds without migrations).",
			Tier: "atomic", Mode: "normal", DefaultKey: "n", ShortLabel: "new",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "id", Type: "string", Description: "Optional explicit ID"},
				{Name: "title", Type: "string", Description: "Primary title"},
				{Name: "props", Type: "json", Description: "Additional arbitrary JSON properties"},
			},
		},
		{
			ID: "record.set", Noun: "record", Verb: "set",
			Title: "Set property", Description: "Edit or add any property on any record on the fly.",
			Tier: "atomic", Mode: "normal", DefaultKey: "e", ShortLabel: "edit",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "id", Type: "string", Required: true},
				{Name: "key", Type: "string", Required: true},
				{Name: "value", Type: "string", Required: true},
			},
		},
		{
			ID: "record.delete", Noun: "record", Verb: "delete",
			Title: "Delete record", Description: "Delete a record and its incident relations.",
			Tier: "atomic", Mode: "normal", DefaultKey: "d", ShortLabel: "delete", Destructive: true,
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "id", Type: "string", Required: true},
			},
		},
		{
			ID: "record.duplicate", Noun: "record", Verb: "duplicate",
			Title: "Duplicate record", Description: "Clone a record with all its properties under a new ID.",
			Tier: "mid", Mode: "normal", DefaultKey: "y", ShortLabel: "duplicate",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "id", Type: "string", Required: true},
			},
		},
		{
			ID: "record.undo", Noun: "record", Verb: "undo",
			Title: "Undo last change", Description: "Revert the most recent record mutation using the event ledger.",
			Tier: "atomic", Mode: "normal", DefaultKey: "u", ShortLabel: "undo",
		},
		{
			ID: "relation.add", Noun: "relation", Verb: "add",
			Title: "Relate records", Description: "Create a directed typed edge between any two records.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "fromKind", Type: "string", Required: true},
				{Name: "fromId", Type: "string", Required: true},
				{Name: "edge", Type: "string", Required: true},
				{Name: "toKind", Type: "string", Required: true},
				{Name: "toId", Type: "string", Required: true},
			},
		},
		{
			ID: "relation.list", Noun: "relation", Verb: "list",
			Title: "List relations", Description: "List all incoming and outgoing edges for a record.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "id", Type: "string", Required: true},
				{Name: "edge", Type: "string"},
			},
		},
		{
			ID: "noun.define", Noun: "noun", Verb: "define",
			Title: "Define new noun", Description: "Register a brand new entity type on the fly with zero migrations.",
			Tier: "mid", Mode: "normal", DefaultKey: "g N", ShortLabel: "new noun",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "plural", Type: "string"},
				{Name: "icon", Type: "string"},
				{Name: "color", Type: "string"},
				{Name: "minorMode", Type: "string"},
				{Name: "description", Type: "string"},
			},
		},
		{
			ID: "noun.list", Noun: "noun", Verb: "list",
			Title: "List noun schemas", Description: "List all built-in and user-defined noun schemas.",
			Tier: "atomic", Mode: "normal",
		},

		// --- Task Management & Agent Wiring (minor.task) ---
		{
			ID: "task.list", Noun: "task", Verb: "list",
			Title: "List tasks", Description: "List hierarchical tasks with optional status filter.",
			Tier: "atomic", Mode: "minor.task",
			Params: []ParamSpec{
				{Name: "status", Type: "string", Enum: []string{"todo", "in_progress", "review", "blocked", "done"}},
			},
		},
		{
			ID: "task.create", Noun: "task", Verb: "create",
			Title: "Create task", Description: "Create a new root or child task.",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "c", ShortLabel: "new task",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true},
				{Name: "parentId", Type: "string"},
				{Name: "priority", Type: "string", Enum: []string{"p0", "p1", "p2", "p3"}, Default: "p1"},
				{Name: "harness", Type: "string", Enum: []string{"claude", "codex", "antigravity", "omp", "shell"}, Default: "claude"},
				{Name: "cwd", Type: "string"},
			},
		},
		{
			ID: "task.cycle_status", Noun: "task", Verb: "cycle_status",
			Title: "Cycle task status", Description: "Advance task status (todo -> in_progress -> review -> done).",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "s", ShortLabel: "cycle status",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
			},
		},
		{
			ID: "task.dispatch_agent", Noun: "task", Verb: "dispatch_agent",
			Title: "Dispatch agent to task", Description: "Spawn a live CLI agent pane (claude/codex/antigravity/omp), link it to the task, and send the prompt.",
			Tier: "high", Mode: "minor.task", DefaultKey: "a", ShortLabel: "dispatch agent",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "harness", Type: "string", Enum: []string{"claude", "codex", "antigravity", "omp", "shell"}, Default: "claude"},
				{Name: "prompt", Type: "string"},
				{Name: "cwd", Type: "string"},
			},
		},
		{
			ID: "task.run_pipeline", Noun: "task", Verb: "run_pipeline",
			Title: "Run linked pipeline", Description: "Trigger the deterministic + AI pipeline associated with this task.",
			Tier: "high", Mode: "minor.task", DefaultKey: "p", ShortLabel: "run pipeline",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
			},
		},

		// --- Multiplexer & Agent Pane Actions (minor.pane) ---
		{
			ID: "pane.list", Noun: "pane", Verb: "list",
			Title: "List agent panes", Description: "List all active and historical multiplexed agent panes.",
			Tier: "atomic", Mode: "minor.pane",
		},
		{
			ID: "pane.spawn", Noun: "pane", Verb: "spawn",
			Title: "Spawn agent pane", Description: "Launch a real PTY session for claude, codex, antigravity, omp, or shell.",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "s", ShortLabel: "spawn pane",
			Params: []ParamSpec{
				{Name: "harness", Type: "string", Enum: []string{"claude", "codex", "antigravity", "omp", "shell"}, Default: "claude"},
				{Name: "title", Type: "string"},
				{Name: "command", Type: "string", Description: "Optional explicit command override"},
				{Name: "cwd", Type: "string"},
				{Name: "taskId", Type: "string"},
				{Name: "prompt", Type: "string"},
			},
		},
		{
			ID: "pane.send", Noun: "pane", Verb: "send",
			Title: "Send prompt to pane", Description: "Write text + enter to a running multiplexed PTY session and record a Feed turn.",
			Tier: "mid", Mode: "minor.pane", DefaultKey: "p", ShortLabel: "prompt pane",
			When: "focusedKind==pane",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "text", Type: "string", Required: true},
				{Name: "submit", Type: "bool", Default: true},
			},
		},
		{
			ID: "pane.snapshot", Noun: "pane", Verb: "snapshot",
			Title: "Snapshot pane screen", Description: "Capture current visible VT100 terminal text from a live pane.",
			Tier: "atomic", Mode: "minor.pane",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
			},
		},
		{
			ID: "pane.attach", Noun: "pane", Verb: "attach",
			Title: "Attach live terminal", Description: "Enter live PTY keyboard passthrough mode (ctrl+a d to detach).",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "enter", ShortLabel: "attach",
			When: "focusedKind==pane",
			Params: []ParamSpec{
				{Name: "id", Type: "string"},
			},
		},
		{
			ID: "pane.stop", Noun: "pane", Verb: "stop",
			Title: "Stop pane", Description: "Gracefully terminate a running PTY process.",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "x", ShortLabel: "stop pane", Destructive: true,
			When: "focusedKind==pane",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
			},
		},
		{
			ID: "pane.assign_task", Noun: "pane", Verb: "assign_task",
			Title: "Assign pane to task", Description: "Link an agent pane to a task record.",
			Tier: "mid", Mode: "minor.pane", DefaultKey: "A", ShortLabel: "assign task",
			When: "focusedKind==pane",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "taskId", Type: "string", Required: true},
			},
		},
		{
			ID: "pane.cycle_layout", Noun: "pane", Verb: "cycle_layout",
			Title: "Cycle mux layout", Description: "Switch simultaneous multi-agent screen layout (grid / columns / stack / focus).",
			Tier: "atomic", Mode: "normal", DefaultKey: "g L", ShortLabel: "layout",
		},

		// --- Multi-Agent Feed Turn Actions (minor.turn) ---
		{
			ID: "turn.create", Noun: "turn", Verb: "create",
			Title: "Create feed turn", Description: "Record a prompt/response turn in the multi-agent feed.",
			Tier: "atomic", Mode: "minor.turn",
			Params: []ParamSpec{
				{Name: "prompt", Type: "string", Required: true},
				{Name: "harness", Type: "string", Default: "claude"},
				{Name: "role", Type: "string", Default: "user"},
				{Name: "status", Type: "string", Default: "queued"},
				{Name: "paneId", Type: "string"},
				{Name: "taskId", Type: "string"},
			},
		},
		{
			ID: "turn.reply", Noun: "turn", Verb: "reply",
			Title: "Reply to turn", Description: "Send a follow-up prompt to the turn's linked agent pane (spawning one if needed).",
			Tier: "high", Mode: "minor.turn", DefaultKey: "r", ShortLabel: "reply",
			When: "focusedKind==turn",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "text", Type: "string", Required: true},
			},
		},
		{
			ID: "turn.toggle_read", Noun: "turn", Verb: "toggle_read",
			Title: "Toggle read state", Description: "Mark a feed turn read or unread.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "U", ShortLabel: "toggle read",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "turn.toggle_star", Noun: "turn", Verb: "toggle_star",
			Title: "Toggle star", Description: "Star or unstar a feed turn.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "f", ShortLabel: "star",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "turn.summarize", Noun: "turn", Verb: "summarize",
			Title: "Summarize turn", Description: "Generate a concise deterministic summary of a feed turn.",
			Tier: "mid", Mode: "minor.turn", DefaultKey: "S", ShortLabel: "summarize",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "turn.toggle_expand", Noun: "turn", Verb: "toggle_expand",
			Title: "Expand / collapse turn card", Description: "Expand the focused Feed card to show full live agent output and response.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "space", ShortLabel: "expand",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "string"}},
		},
		{
			ID: "turn.open_pane", Noun: "turn", Verb: "open_pane",
			Title: "Open turn live pane", Description: "Jump to the Agents multiplexer focused on this turn's live PTY session.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "v", ShortLabel: "open pane",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "string"}},
		},

		// --- Deterministic + AI Pipeline Automation Actions (minor.pipeline) ---
		{
			ID: "pipeline.list", Noun: "pipeline", Verb: "list",
			Title: "List pipelines", Description: "List all configured deterministic and AI pipelines.",
			Tier: "atomic", Mode: "minor.pipeline",
		},
		{
			ID: "pipeline.run", Noun: "pipeline", Verb: "run",
			Title: "Run pipeline", Description: "Execute a pipeline's deterministic shell/gate/record steps and AI agent steps.",
			Tier: "high", Mode: "minor.pipeline", DefaultKey: "r", ShortLabel: "run pipeline",
			When: "focusedKind==pipeline",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
			},
		},
		{
			ID: "pipeline.status", Noun: "pipeline", Verb: "status",
			Title: "Inspect pipeline run", Description: "Show step-by-step execution status and logs for a pipeline run.",
			Tier: "atomic", Mode: "minor.pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "string", Required: true},
			},
		},

		// --- Element-Specific Emacs Minor Mode Catalogs ---
		// 1) Pull Requests (minor.pr)
		{
			ID: "pr.diff", Noun: "pr", Verb: "diff",
			Title: "Inspect PR diff", Description: "Open or log a diff summary for the focused pull request.",
			Tier: "mid", Mode: "minor.pr", DefaultKey: "D", ShortLabel: "PR diff",
			When:   "focusedKind==pr",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "pr.review", Noun: "pr", Verb: "review",
			Title: "Review PR with agent", Description: "Dispatch an AI agent pane to review this pull request and link the turn.",
			Tier: "high", Mode: "minor.pr", DefaultKey: "r", ShortLabel: "PR review",
			When: "focusedKind==pr",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "harness", Type: "string", Default: "claude"},
			},
		},
		{
			ID: "pr.approve", Noun: "pr", Verb: "approve",
			Title: "Approve PR", Description: "Mark pull request status as approved.",
			Tier: "atomic", Mode: "minor.pr", DefaultKey: "a", ShortLabel: "approve PR",
			When:   "focusedKind==pr",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "pr.open", Noun: "pr", Verb: "open",
			Title: "Open PR URL", Description: "Record/open the pull request URL in browser.",
			Tier: "atomic", Mode: "minor.pr", DefaultKey: "o", ShortLabel: "open PR",
			When:   "focusedKind==pr",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},

		// 2) Slack Messages (minor.slack_message)
		{
			ID: "slack.reply", Noun: "slack", Verb: "reply",
			Title: "Reply to Slack message", Description: "Log a reply and mark the Slack message replied.",
			Tier: "mid", Mode: "minor.slack_message", DefaultKey: "r", ShortLabel: "reply Slack",
			When: "focusedKind==slack_message",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "text", Type: "string", Default: "Acknowledged — tracked in bright."},
			},
		},
		{
			ID: "slack.promote_task", Noun: "slack", Verb: "promote_task",
			Title: "Promote Slack message to task", Description: "Create a linked task from this Slack message and relate them.",
			Tier: "high", Mode: "minor.slack_message", DefaultKey: "t", ShortLabel: "-> task",
			When:   "focusedKind==slack_message",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "slack.resolve", Noun: "slack", Verb: "resolve",
			Title: "Resolve Slack thread", Description: "Mark the Slack message resolved and read.",
			Tier: "atomic", Mode: "minor.slack_message", DefaultKey: "x", ShortLabel: "resolve",
			When:   "focusedKind==slack_message",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},

		// 3) Videos (minor.video)
		{
			ID: "video.play", Noun: "video", Verb: "play",
			Title: "Play video", Description: "Launch or log playback for the focused video file.",
			Tier: "atomic", Mode: "minor.video", DefaultKey: "p", ShortLabel: "play video",
			When:   "focusedKind==video",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "video.transcribe", Noun: "video", Verb: "transcribe",
			Title: "Transcribe video", Description: "Dispatch an agent/pipeline job to transcribe the video and store transcript.",
			Tier: "high", Mode: "minor.video", DefaultKey: "x", ShortLabel: "transcribe",
			When:   "focusedKind==video",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "video.extract_frames", Noun: "video", Verb: "extract_frames",
			Title: "Extract video keyframes", Description: "Create a deterministic frame-extraction step for this video.",
			Tier: "mid", Mode: "minor.video", DefaultKey: "f", ShortLabel: "keyframes",
			When:   "focusedKind==video",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},

		// 4) Links (minor.link)
		{
			ID: "link.open", Noun: "link", Verb: "open",
			Title: "Open link", Description: "Open the focused URL.",
			Tier: "atomic", Mode: "minor.link", DefaultKey: "o", ShortLabel: "open link",
			When:   "focusedKind==link",
			Params: []ParamSpec{{Name: "id", Type: "string", Required: true}},
		},
		{
			ID: "link.summarize", Noun: "link", Verb: "summarize",
			Title: "Summarize link with agent", Description: "Send this link to an agent pane to summarize and save onto the record.",
			Tier: "high", Mode: "minor.link", DefaultKey: "s", ShortLabel: "summarize link",
			When: "focusedKind==link",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "harness", Type: "string", Default: "claude"},
			},
		},
		{
			ID: "link.attach_task", Noun: "link", Verb: "attach_task",
			Title: "Attach link to task", Description: "Relate the focused link to a task.",
			Tier: "mid", Mode: "minor.link", DefaultKey: "t", ShortLabel: "attach task",
			When: "focusedKind==link",
			Params: []ParamSpec{
				{Name: "id", Type: "string", Required: true},
				{Name: "taskId", Type: "string"},
			},
		},

		// --- Navigation, UI, Modes & Config Actions ---
		{
			ID: "ui.page.prev", Noun: "ui", Verb: "page_prev",
			Title: "Previous page", Description: "Switch to the previous workspace page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "[", ShortLabel: "prev page",
		},
		{
			ID: "ui.page.next", Noun: "ui", Verb: "page_next",
			Title: "Next page", Description: "Switch to the next workspace page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "]", ShortLabel: "next page",
		},
		{
			ID: "ui.page.goto", Noun: "ui", Verb: "page_goto",
			Title: "Jump to page", Description: "Switch directly to a named or numbered workspace page.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{{Name: "page", Type: "string", Required: true}},
		},
		{
			ID: "ui.palette.open", Noun: "ui", Verb: "palette",
			Title: "Command palette", Description: "Open fuzzy-searchable command palette over all catalog actions.",
			Tier: "atomic", Mode: "normal", DefaultKey: ":", ShortLabel: "commands",
		},
		{
			ID: "ui.actions.open", Noun: "ui", Verb: "actions",
			Title: "Contextual actions", Description: "Open action picker filtered to active minor modes.",
			Tier: "atomic", Mode: "normal", DefaultKey: ";", ShortLabel: "actions",
		},
		{
			ID: "ui.help.open", Noun: "ui", Verb: "help",
			Title: "Contextual help", Description: "Show active major mode, active Emacs minor modes, and live keybindings.",
			Tier: "atomic", Mode: "normal", DefaultKey: "?", ShortLabel: "help",
		},
		{
			ID: "ui.inspector.toggle", Noun: "ui", Verb: "toggle_inspector",
			Title: "Toggle inspector", Description: "Show or hide the right-hand Inspector drawer.",
			Tier: "atomic", Mode: "normal", DefaultKey: "I", ShortLabel: "inspector",
		},
		{
			ID: "ui.tasks_drawer.toggle", Noun: "ui", Verb: "toggle_tasks_drawer",
			Title: "Toggle tasks drawer", Description: "Open or close the quick Tasks drawer beside any page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "T", ShortLabel: "tasks drawer",
		},
		{
			ID: "ui.search.open", Noun: "ui", Verb: "search",
			Title: "Search / filter", Description: "Filter items on the current page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "/", ShortLabel: "search",
		},
		{
			ID: "ui.theme.cycle", Noun: "ui", Verb: "cycle_theme",
			Title: "Cycle theme", Description: "Cycle active color theme and repaint immediately.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g t", ShortLabel: "theme",
		},
		{
			ID: "ui.minor_mode.toggle", Noun: "ui", Verb: "toggle_minor_mode",
			Title: "Toggle minor mode", Description: "Enable or disable an Emacs-style minor mode by name.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{{Name: "mode", Type: "string", Required: true}},
		},
		{
			ID: "ui.quit", Noun: "ui", Verb: "quit",
			Title: "Quit bright", Description: "Cleanly stop live PTYs and exit the TUI.",
			Tier: "atomic", Mode: "normal", DefaultKey: "ctrl+q", ShortLabel: "quit",
		},
		{
			ID: "catalog.list", Noun: "catalog", Verb: "list",
			Title: "Inspect action catalog", Description: "Dump every registered action with its params, mode, and default key.",
			Tier: "atomic", Mode: "normal",
		},
	}
}

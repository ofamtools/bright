package store

import "bright/internal/domain"

// summarySettings say how summaries are made, and by which model.
func summarySettings() map[string]map[string]any {
	return map[string]map[string]any{
		"summary.mode": {
			"title":       "Summarization Mode",
			"value":       "agent",
			"valueType":   "enum",
			"options":     []string{"agent", "heuristic", "off"},
			"category":    "summary",
			"description": "Use a headless AI agent CLI (agent), deterministic local summarizer (heuristic opt-out/fallback), or disable auto-summaries (off).",
		},
		"summary.harness": {
			"title":       "Summarization Agent Harness",
			"value":       "auto",
			"valueType":   "enum",
			"options":     []string{"auto", "claude", "codex", "gemini", "antigravity", "omp"},
			"category":    "summary",
			"description": "Headless CLI harness used for agent summarization (auto probes claude, codex, gemini).",
		},
		"summary.model": {
			"title":       "Summarization Model Override",
			"value":       "",
			"valueType":   "string",
			"category":    "summary",
			"description": "Model that writes summaries (e.g. haiku, sonnet, flash). Empty: haiku for a turn with Claude, else the default of the harness.",
		},
		"summary.write_mode": {
			"title":       "Summarization Write Mode",
			"value":       "json",
			"valueType":   "enum",
			"options":     []string{"json", "mcp"},
			"category":    "summary",
			"description": "How summary agents persist output: json (parse structured JSON stdout) or mcp (agent writes directly via bright MCP).",
		},
		"summary.timeout_sec": {
			"title":       "Summarization Timeout (sec)",
			"value":       45,
			"valueType":   "int",
			"category":    "summary",
			"description": "Maximum seconds allowed for a headless summary agent invocation before timing out and falling back to heuristic.",
		},
		domain.SummariesPerHourSetting: {
			"title":       "Summary Calls per Hour",
			"value":       60,
			"valueType":   "int",
			"category":    "summary",
			"description": "At most this many model calls in an hour for the summaries that Bright makes by itself. More turns than that wait. 0 stops the calls.",
		},
		"summary.auto_tag": {
			"title":       "Auto-Apply Summarizer Tags",
			"value":       true,
			"valueType":   "bool",
			"category":    "summary",
			"description": "Automatically apply tags suggested by the summarizer agent to turns, panes, tasks, and lanes.",
		},
		"summary.auto_summarize": {
			"title":       "Auto-Summarize Prompts & Completions",
			"value":       true,
			"valueType":   "bool",
			"category":    "summary",
			"description": "Summarize each finished turn once, from your prompt and the answer of the agent only, never from the screen. Older turns are left alone. Also tags the prompts that Bright sends.",
		},
	}
}

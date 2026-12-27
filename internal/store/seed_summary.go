package store

import (
	"context"

	"bright/internal/domain"
)

const (
	turnPromptText    = "Answer directly what the person asked, in short plain sentences. If the agent went on after that, say in one more sentence how it ended."
	turnPromptTextOld = "Write a crisp 1-line outcome summary of this turn focused on observable results."

	summaryTagHelp    = "Apply the tags that a summary suggests. An automatic summary of a turn tags that turn only. A summary that you start by hand also tags its target and, for a turn or a pane, the task and the active lanes."
	summaryTagHelpOld = "Automatically apply tags suggested by the summarizer agent to turns, panes, tasks, and lanes."

	summaryQuietHelp    = "Seconds a finished turn must stay unchanged before it is summarized and sorted into topics, when the agent does not say whether helpers of its own still run (Codex, Gemini, omp, and turns without hooks). Claude and Antigravity say it, so their turns do not wait for this."
	summaryQuietHelpOld = "Seconds a finished turn must stay unchanged before its summary is written."
)

// seedSummaryHelp corrects the help of settings about summaries, and what the model is told
// about a turn, unless the user wrote another text. The old one asked for the outcome only, so the
// answer was lost when a turn went on after it.
func seedSummaryHelp(ctx context.Context, s *Store) error {
	for id, text := range map[string]struct{ old, now string }{
		"summary.auto_tag":          {summaryTagHelpOld, summaryTagHelp},
		"feed.summary_debounce_sec": {summaryQuietHelpOld, summaryQuietHelp},
	} {
		rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil || rec.StringProp("description") != text.old {
			continue // deleted, or not the first text
		}
		if _, err = s.SetProperty(Automatic(ctx), rec.Ref(), "description", text.now); err != nil {
			return err
		}
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: "prompt", ID: "prompt-summary-turn"})
	if err != nil || rec.StringProp("body") != turnPromptTextOld {
		return nil // deleted, or the owner wrote another one
	}
	_, err = s.SetProperty(Automatic(ctx), rec.Ref(), "body", turnPromptText)
	return err
}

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
			"description": summaryAgentHelp,
		},
		"summary.model": {
			"title":       "Summarization Model Override",
			"value":       "",
			"valueType":   "string",
			"category":    "summary",
			"description": summaryModelHelp,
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
		domain.SummaryRemakesSetting: {
			"title":       "Summaries Made Again per Turn",
			"value":       2,
			"valueType":   "int",
			"category":    "summary",
			"description": "When an agent goes on with a turn after its summary was written, Bright makes the summary again, at most this many times for one turn. It never replaces a summary that you wrote or asked for. 0: never again.",
		},
		domain.QuestionFirstSetting: {
			"title":       "Question First in Summaries of Turns",
			"value":       true,
			"valueType":   "bool",
			"category":    "summary",
			"description": "The summary of a turn begins with what you asked, in your words, then a blank line, then the answer and how it ended. Off: only the answer. Summaries that are there already stay as they are.",
		},
		"summary.auto_tag": {
			"title":       "Auto-Apply Summarizer Tags",
			"value":       true,
			"valueType":   "bool",
			"category":    "summary",
			"description": summaryTagHelp,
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

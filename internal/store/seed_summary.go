package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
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
// about a turn, unless the user wrote another text.
func seedSummaryHelp(ctx context.Context, s *Store) error {
	for id, text := range map[string]struct{ old, now string }{
		"summary.auto_tag":          {summaryTagHelpOld, summaryTagHelp},
		"feed.summary_debounce_sec": {summaryQuietHelpOld, summaryQuietHelp},
	} {
		rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil || rec.StringProp("description") != text.old {
			continue
		}
		if _, err = s.SetProperty(Automatic(ctx), rec.Ref(), "description", text.now); err != nil {
			return err
		}
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: "prompt", ID: "prompt-summary-turn"})
	if err != nil || rec.StringProp("body") != turnPromptTextOld {
		return nil
	}
	_, err = s.SetProperty(Automatic(ctx), rec.Ref(), "body", turnPromptText)
	return err
}

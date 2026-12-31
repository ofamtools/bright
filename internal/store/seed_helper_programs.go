package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/harnesses"
)

// helperProgramFacts say how each program that Mabuchii comes with takes a model, and how it
// answers one question for a helper: without its tools, settings and memory, or with as little
// of them as it allows. A program without answerArgs only makes summaries that somebody asks for.
func helperProgramFacts() map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, h := range harnesses.Runnable() {
		if h.ModelArgs == "" && h.HelperModel == "" && h.AnswerArgs == "" {
			continue
		}
		out[h.ID] = map[string]any{
			domain.ModelArgsProp:   h.ModelArgs,
			domain.HelperModelProp: h.HelperModel,
			domain.AnswerArgsProp:  h.AnswerArgs,
		}
	}
	return out
}

func olderHelp() map[string][]string {
	return map[string][]string{
		domain.TopicsModelSetting:  {"The Claude model that finds the topics of an exchange. It runs without any tools."},
		domain.CheckerModelSetting: {"The Claude model that reads a message when a rule suspects something, with your Claude login and without any tools. Without Claude, only secrets are held."},
		"summary.harness":          {"Headless CLI harness used for agent summarization (auto probes claude, codex, gemini)."},
		"summary.model": {
			"Model that writes summaries (e.g. haiku, sonnet, flash). Empty: haiku for a turn with Claude, else the default of the harness.",
			"Optional model override passed to the summary harness (e.g. haiku, sonnet, flash); empty uses harness default.",
		},
	}
}

// seedHelperHelp corrects the help of those settings, unless the user wrote another one.
func seedHelperHelp(ctx context.Context, s *Store) error {
	now := allSettings()
	for id, older := range olderHelp() {
		rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		for _, old := range older {
			if rec.StringProp("description") != old {
				continue
			}
			if _, err := s.SetProperty(Automatic(ctx), rec.Ref(), "description", now[id]["description"]); err != nil {
				return err
			}
		}
	}
	return nil
}

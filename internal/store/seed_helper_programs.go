package store

import (
	"context"
	"errors"

	"bright/internal/domain"
)

// helperProgramFacts say how each program that Bright comes with takes a model, and how it
// answers one question for a helper: without its tools, settings and memory, or with as little
// of them as it allows. A program without answerArgs only makes summaries that somebody asks for.
func helperProgramFacts() map[string]map[string]any {
	facts := func(small, answer string) map[string]any {
		return map[string]any{domain.ModelArgsProp: "--model {model}", domain.HelperModelProp: small, domain.AnswerArgsProp: answer}
	}
	return map[string]map[string]any{
		"claude":      facts("haiku", `-p {prompt} --output-format json {model} --system-prompt {system} --tools "" --strict-mcp-config --setting-sources "" --disable-slash-commands --no-session-persistence --effort low`),
		"codex":       facts("", `exec --json --ephemeral --skip-git-repo-check --ignore-user-config --ignore-rules --sandbox read-only --disable shell_tool --disable unified_exec --disable apps --disable hooks -c web_search=disabled -c model_reasoning_effort=low {model} {prompt}`),
		"antigravity": facts("", `-p {prompt} --output-format json --mode plan --sandbox --effort low {model}`),
		"omp":         facts("", `-p --no-tools --no-session --no-skills --no-rules --no-context-files --no-extensions --no-title --thinking low --system-prompt {system} {model} {prompt}`),
	}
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

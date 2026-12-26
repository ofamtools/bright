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
		"antigravity": facts("", `-p {prompt} --output-format json --mode plan --sandbox --disable-slash-commands --effort low {model}`),
		"omp":         facts("", `-p --no-tools --no-session --no-skills --no-rules --no-context-files --no-extensions --no-title --thinking low --system-prompt {system} {model} {prompt}`),
	}
}

func helperProgramProps() map[string][]map[string]any {
	return map[string][]map[string]any{"harness": {
		{"name": domain.ModelArgsProp, "label": "Arguments for a Model", "type": string(domain.PropString), "description": "What gives it a model at the start, such as --model {model}. Empty: Bright cannot start it with a model."},
		{"name": domain.AnswerArgsProp, "label": "Arguments for One Answer", "type": string(domain.PropString), "description": "How it answers one question of a helper and ends, without its tools: {prompt} is the question, {system} the rules (without it they come before the question), {model} the arguments for a model. Empty: it does not sort topics or check messages."},
		{"name": domain.HelperModelProp, "label": "Small Model", "type": string(domain.PropString), "description": "The model for the helpers when a setting names none, or one of another brand. Empty: its own choice."},
	}}
}

const helperOrderHelp = "Which program a helper asks when its own setting says auto: the first that is installed, can do it and is not off limits. One that has the model of the setting comes first. Empty: the usual order."

func helperOrderSetting() map[string]any {
	return map[string]any{
		"title": "Helpers: Order of Programs", "value": "claude,codex,gemini,antigravity,omp", "valueType": "string", "category": "agents",
		"description": helperOrderHelp,
	}
}

// Settings whose help names only Claude in an older database, with the texts they had.
const (
	topicsModelHelp   = "The model that finds the topics of an exchange, without any tools. A program that does not have it, or an empty value: the small model of the program."
	checkerModelHelp  = "The model that reads a message when a rule suspects something, with your own login and without any tools. A program that does not have it, or an empty value: the small model of the program. When no program may be asked, only secrets are held."
	summaryAgentHelp  = "The program that writes summaries. auto: the first that may do it, in the order of the setting Helpers: Order of Programs."
	summaryModelHelp  = "Model that writes summaries (e.g. haiku, sonnet, flash). Empty, or one of another brand than the program: the small model of the program for a turn, else its own choice."
	topicsHarnessHelp = "The program that finds the topics of an exchange. auto: the first that may do it, in the order of the setting Helpers: Order of Programs. Its record on Config › Programs says how it is asked."
)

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

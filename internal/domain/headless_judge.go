package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The properties of a program's record that say how it is started with a model, and how Mabuchii's
// own helpers ask it.
const (
	ModelArgsProp   = "modelArgs"
	AnswerArgsProp  = "answerArgs"
	HelperModelProp = "helperModel"
)

// The settings that choose the programs of the helpers.
const (
	HelperOrderSetting = "helpers.programs"
	// AnyProgram leaves the choice to the order.
	AnyProgram = "auto"
)

const (
	argModel  = "{model}"
	argPrompt = "{prompt}"
	argSystem = "{system}"
)

// ModelArguments are the arguments that give a program a model, by the text of its record, such
// as "--model {model}". They are empty when the model leaves the choice to the program.
func ModelArguments(text, model string) ([]string, error) {
	if model = strings.TrimSpace(model); !namesModel(model) {
		return nil, nil
	}
	args, err := argumentsIn(text)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, argModel) }) {
		return nil, errors.New("it does not say how it takes a model")
	}
	return fillIn(args, argModel, model), nil
}

// BuildHeadlessJudgeCommand gives the arguments that run a program as a plain model that only
// answers. What it reads comes from an agent and may try to give it orders, so the text
// answerArgs of its record starts it without tools, settings, hooks and memory, as far as the
// program can do that. {prompt} is the question, {system} the rules, and {model} stands for all
// that modelArgs says. Without {system} the rules come before the question.
func BuildHeadlessJudgeCommand(answerArgs, modelArgs, model, system, input string) ([]string, error) {
	args, err := argumentsIn(answerArgs)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(args, argPrompt) {
		return nil, errors.New("it does not say how it answers a question without its tools: fill in “" + AnswerArgsProp + "” in its record, with {prompt}")
	}
	withModel, err := ModelArguments(modelArgs, model)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(args, argSystem) {
		input = system + "\n\n" + input
	}
	var out []string
	for _, arg := range args {
		switch arg {
		case argModel:
			out = append(out, withModel...)
		case argPrompt:
			out = append(out, input)
		case argSystem:
			out = append(out, system)
		default:
			out = append(out, arg)
		}
	}
	return out, nil
}

// argumentsIn takes the arguments in a record apart as a shell does, so "" is an empty one.
func argumentsIn(text string) ([]string, error) {
	found, sure := ProgramsIn("program " + text)
	if !sure || len(found) != 1 {
		return nil, fmt.Errorf("its arguments cannot be read: %s", text)
	}
	return found[0].Args, nil
}

func fillIn(args []string, place, value string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = strings.ReplaceAll(arg, place, value)
	}
	return out
}

// PlainAnswer gives the output of any program the form that the Claude program has: the answer
// as result, with the use of tokens if it is told. Output in that form stays as it is.
func PlainAnswer(output string) string {
	text := strings.TrimSpace(output)
	var whole map[string]any
	if json.Unmarshal([]byte(text), &whole) == nil {
		if _, ok := whole["result"].(string); ok || text == "" {
			return output
		}
	}
	if text == "" {
		return output
	}
	answer := map[string]any{"result": text}
	events := []map[string]any{whole}
	if whole == nil {
		events = nil
		for line := range strings.Lines(text) {
			var event map[string]any
			if json.Unmarshal([]byte(line), &event) == nil {
				events = append(events, event)
			}
		}
	}
	for _, event := range events {
		if said := saidIn(event); said != "" {
			answer["result"] = said
			delete(answer, "is_error")
		} else if event["error"] != nil || event["type"] == "error" {
			answer["is_error"] = true // unless it goes on and answers
		}
		if use, ok := event["usage"].(map[string]any); ok {
			answer["usage"] = use
		}
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return output
	}
	return string(raw)
}

// saidIn is the text of the model in one JSON object of a program's output, or "".
func saidIn(event map[string]any) string {
	if item, ok := event["item"].(map[string]any); ok {
		if kind := stringField(item, "type"); kind != "" && !strings.Contains(kind, "message") {
			return "" // what it thought or did
		}
		return saidIn(item)
	}
	for _, key := range []string{"result", "response", "output", "text", "content"} {
		switch v := event[key].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return v
			}
		case map[string]any:
			if said := saidIn(v); said != "" {
				return said
			}
		}
	}
	return ""
}

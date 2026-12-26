package domain

import (
	"slices"
	"strings"
)

// WithoutModel leaves out of the arguments of a program those that name its model, so that
// another one can be given. A model for a special case, such as --fallback-model, stays.
func WithoutModel(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return append(out, args[i:]...)
		}
		_, words := modelAt(args[i:])
		if words == 0 || strings.HasPrefix(args[i], "--") && !strings.HasPrefix(args[i], "--model") && !strings.HasPrefix(args[i], "--config") {
			words = 0
			out = append(out, args[i])
		}
		i += max(0, words-1)
	}
	return out
}

// modelAt is the model that the first arguments name, and how many arguments that takes: none
// when they name no model. --fallback-model names one too.
func modelAt(args []string) (model string, words int) {
	flag, value, joined := strings.Cut(args[0], "=")
	words = 1
	if !joined && len(args) > 1 {
		value, words = args[1], 2
	}
	switch {
	case flag == "-m" || strings.HasPrefix(flag, "--") && strings.HasSuffix(flag, "model") && !strings.ContainsAny(flag, " \n"):
		return value, words
	case !joined && (flag == "-c" || flag == "--config"):
		if model, ok := strings.CutPrefix(strings.ReplaceAll(value, " ", ""), "model="); ok {
			return model, words
		}
	}
	return "", 0
}

// ModelFit says how well a model goes with a program.
type ModelFit int

const (
	ModelOfAnother ModelFit = iota // it belongs to another brand
	ModelMayFit                    // nobody knows
	ModelFits
)

// FitOf tells from the records whether a program has a model. A program without a record gets
// what it is asked for.
func (l OffLimits) FitOf(program, model string) ModelFit {
	at := slices.IndexFunc(l.programs, func(p programFacts) bool { return strings.EqualFold(p.id, program) })
	if at < 0 || !namesModel(model) {
		return ModelMayFit
	}
	facts := l.programs[at]
	if slices.ContainsFunc(facts.names, func(n string) bool { return holdsWords(modelWords(model), modelWords(n)) }) ||
		slices.ContainsFunc(l.models, func(m modelFacts) bool {
			return strings.EqualFold(m.program, facts.id) && slices.Equal(modelWords(m.model), modelWords(model))
		}) {
		return ModelFits
	}
	if brand := l.modelBrand(model); facts.brand != "" && brand != "" && !strings.EqualFold(brand, facts.brand) {
		return ModelOfAnother
	}
	return ModelMayFit
}

// NamesModel is false for an empty text and for words that leave the choice to the program.
func NamesModel(model string) bool { return namesModel(model) }

// AlsoBlocked is the error of the first of several programs that could have done something,
// with the names of the others that are off limits too.
func (e *OffLimitsError) AlsoBlocked(others []string) error {
	if len(others) == 0 {
		return e
	}
	where := " " + OffLimitsWhere(e.entry)
	text := strings.TrimSuffix(e.text, where) + " Also off limits: " + strings.Join(others, ", ") + "."
	return &OffLimitsError{entry: e.entry, text: text + where}
}

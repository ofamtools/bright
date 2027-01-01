package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// StepGave is what a step of this run gave back, for {{stepId.field}} in a later one.
type StepGave struct {
	Data   any
	Output string
}

type carefulKey struct{}

// careful marks what a run with values calls. A verb that it runs gets them as its arguments, so
// the commands of that verb are filled in with the same care.
func careful(ctx context.Context) context.Context { return context.WithValue(ctx, carefulKey{}, true) }

func isCareful(ctx context.Context) bool { return ctx.Value(carefulKey{}) != nil }

// valueName is what a value can be called, so that {{name}} is never something else.
var valueName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// plainValues are the values as they are saved with the run, so that a run that goes on after a
// restart has the same ones.
func plainValues(values map[string]any) (map[string]any, error) {
	if len(values) == 0 {
		return nil, nil
	}
	for name := range values {
		if !valueName.MatchString(name) {
			return nil, fmt.Errorf("a value cannot be called %q: letters, digits, - and _ only", name)
		}
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, fmt.Errorf("the values of the run: %w", err)
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

// reference looks like the name of a value or a field of a step. What Go templates have in
// braces, as in docker --format '{{.State}}', does not.
var reference = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*$`)

var templateWords = []string{"end", "else", "break", "continue"}

// GivenByRun reports whether every run fills in {{name}} by itself, such as artifactsDir, so that a
// pipeline does not have to name it in its needs.
func GivenByRun(name string) bool {
	_, given := pipelineLegacyVars(RunManifest{}, "", "", "", "")[name]
	return given
}

// missingValue refuses a run with values before it begins, when a step needs one that is not there.
// Without any values the text stays as it is, as it always did.
func missingValue(steps []StepSpec, values map[string]any) error {
	if len(values) == 0 {
		return nil
	}
	scope := Scope{Values: values, Results: gaveNothing(steps)}
	for i, step := range steps {
		for token := range tokensOf(step.Command, step.Prompt, step.Expect, step.PaneID, step.Args) {
			_, _, ofStep := scope.stepField(token) // it is known only when that step has run
			if _, given := values[token]; given || GivenByRun(token) || ofStep || !reference.MatchString(token) || slices.Contains(templateWords, token) {
				continue
			}
			name := normalizeStepSpec(step, i).Name
			if root, _, dotted := strings.Cut(token, "."); dotted {
				return fmt.Errorf("the step %q needs {{%s}}, and this pipeline has no step %q", name, token, root)
			}
			return fmt.Errorf("the step %q needs the value %q, and the run was started without it", name, token)
		}
	}
	return nil
}

// needsValues refuses a run without what its pipeline says that it needs, also when it was started
// without any values, and when the name is one that Mabuchii gives a meaning.
func needsValues(pipeline string, needs []string, values map[string]any) error {
	for _, name := range needs {
		if strings.TrimSpace(domain.FormatValue(values[name])) == "" {
			return fmt.Errorf("the pipeline %q needs the value %q, and the run was started without it. Give all of these: %s", pipeline, name, strings.Join(needs, ", "))
		}
	}
	return nil
}

// gaveNothing has a place for what each step will give.
func gaveNothing(steps []StepSpec) map[string]*StepGave {
	out := make(map[string]*StepGave, len(steps))
	for i, step := range steps {
		out[normalizeStepSpec(step, i).ID] = nil
	}
	return out
}

// tokenAt finds the next {{token}} from there on.
func tokenAt(text string, from int) (token string, open, end int, ok bool) {
	open = strings.Index(text[from:], "{{")
	if open < 0 {
		return "", 0, 0, false
	}
	open += from
	length := strings.Index(text[open:], "}}")
	if length < 0 {
		return "", 0, 0, false
	}
	return text[open+2 : open+length], open, open + length + 2, true
}

// tokensOf goes through what is in {{ }} in these texts, lists and maps.
func tokensOf(in ...any) iter.Seq[string] {
	return func(yield func(string) bool) {
		for text := range textsOf("", in) {
			for at := 0; ; {
				token, open, _, ok := tokenAt(text, at)
				if !ok {
					break
				}
				if !yield(token) {
					return
				}
				at = open + 1
			}
		}
	}
}

// textsOf goes through all texts in v, each with the name of the field that it is in.
func textsOf(field string, v any) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		var walk func(field string, v any) bool
		walk = func(field string, v any) bool {
			switch t := v.(type) {
			case string:
				return yield(t, field)
			case []any:
				return !slices.ContainsFunc(t, func(e any) bool { return !walk(field, e) })
			case []string:
				return !slices.ContainsFunc(t, func(e string) bool { return !walk(field, e) })
			case map[string]any:
				for _, key := range slices.Sorted(maps.Keys(t)) {
					if !walk(key, t[key]) {
						return false
					}
				}
			}
			return true
		}
		walk(field, v)
	}
}

// stepField takes {{stepId.field}} apart. The ID of a step can have dots in it, so the longest one
// counts.
func (s Scope) stepField(token string) (id string, path []string, ok bool) {
	for known := range s.Results {
		if len(known) > len(id) && strings.HasPrefix(token, known+".") && len(token) > len(known)+1 {
			id = known
		}
	}
	if id == "" {
		return "", nil, false
	}
	return id, strings.Split(token[len(id)+1:], "."), true
}

// reads is what a {{token}} stands for when it is a value of the run or a field of a step. mine is
// false for all others.
func (s Scope) reads(token string) (val any, mine bool, err error) {
	if v, ok := s.Values[token]; ok {
		return v, true, nil
	}
	id, path, ok := s.stepField(token)
	if !ok {
		return nil, false, nil
	}
	gave := s.Results[id]
	if gave == nil {
		return nil, true, fmt.Errorf("{{%s}}: the step %q has not run", token, id)
	}
	if v, found := traversePath(gave.Data, path); found {
		return v, true, nil
	}
	if len(path) == 1 && path[0] == "output" {
		return gave.Output, true, nil
	}
	return nil, true, fmt.Errorf("{{%s}}: the step %q gave no %q", token, id, strings.Join(path, "."))
}

// part is a stretch of a text: as it was written, or what a placeholder stands for. The second kind
// is never looked at again, so a value that has {{ }} or $last in it stays what it is.
type part struct {
	text   string
	val    any
	filled bool
}

// parts cuts a text at its placeholders. With all it takes the older ones too, such as
// {{lastOutput}} and $task: a value of the run can come back in them.
func (s Scope) parts(text string, all bool) ([]part, error) {
	var out []part
	written := func(t string) {
		if !all {
			out = append(out, part{text: ExpandString(t, s)})
			return
		}
		eachRef(t, func(lit string) { out = append(out, part{text: lit}) }, func(root string, path []string) {
			if v, found := resolveRootPath(s, root, path); found {
				out = append(out, part{val: v, filled: true})
			}
		})
	}
	done, at := 0, 0
	for {
		token, open, end, ok := tokenAt(text, at)
		if !ok {
			break
		}
		val, mine, err := s.reads(token)
		if err != nil {
			return nil, err
		}
		if old, is := s.Legacy[token]; !mine && all && is {
			val, mine = old, true
		}
		if !mine {
			at = open + 1
			continue
		}
		written(text[done:open])
		out = append(out, part{val: val, filled: true})
		done, at = end, end
	}
	written(text[done:])
	return slices.DeleteFunc(out, func(p part) bool { return !p.filled && p.text == "" }), nil
}

// hasOwn says whether a text has a value of the run or a field of a step in it.
func (s Scope) hasOwn(text string) bool {
	if len(s.Values) == 0 && len(s.Results) == 0 {
		return false
	}
	for token := range tokensOf(text) {
		if _, mine, _ := s.reads(token); mine {
			return true
		}
	}
	return false
}

// fillText puts the values into a text that is not a command, such as a prompt.
func (s Scope) fillText(text string) string {
	all := s.guarded()
	if !all && !s.hasOwn(text) {
		return ExpandString(text, s)
	}
	parts, err := s.parts(text, all)
	if err != nil {
		return text // ExpandStep refuses it before
	}
	var b strings.Builder
	for _, p := range parts {
		if p.filled {
			b.WriteString(formatExpandedString(p.val))
		} else {
			b.WriteString(p.text)
		}
	}
	return b.String()
}

// whole is what a text that is nothing but one placeholder stands for, with its type: a list stays
// a list.
func (s Scope) whole(text string) (any, bool) {
	token, open, end, ok := tokenAt(text, 0)
	if !ok || open != 0 || end != len(text) {
		return nil, false
	}
	val, mine, err := s.reads(token)
	return plainValue(val), mine && err == nil
}

// plainValue gives an action the same form that it gets from outside.
func plainValue(val any) any {
	switch val.(type) {
	case nil, string, bool, int, int64, float64:
		return val
	}
	raw, err := json.Marshal(val)
	var out any
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return val
	}
	return out
}

// check refuses what cannot be filled in, before anything of the step runs.
func (s Scope) check(step StepSpec) error {
	for token := range tokensOf(step.Command, step.Prompt, step.Expect, step.PaneID, step.Args) {
		if _, _, err := s.reads(token); err != nil {
			return err
		}
	}
	for text, field := range textsOf("", step.Args) {
		if field == "command" && s.fillsInto(text) {
			return errors.New("an action gets its command as text, and there a value in the middle could become a second command: give the whole command as one value, or use a step that runs a command")
		}
	}
	return nil
}

// guarded is true when also what earlier steps wrote can have a value of the run in it.
// takeCare takes the care over from what called this, and hands it on to what is called.
func (s *Scope) takeCare(ctx context.Context) context.Context {
	s.careful = s.careful || isCareful(ctx)
	if s.guarded() {
		return careful(ctx)
	}
	return ctx
}

func (s Scope) guarded() bool { return s.careful || len(s.Values) > 0 }

// fillsInto says whether a placeholder stands in a text that has more in it.
func (s Scope) fillsInto(text string) bool {
	all := s.guarded()
	if !all && !s.hasOwn(text) {
		return false
	}
	parts, err := s.parts(text, all)
	return err == nil && len(parts) > 1 && slices.ContainsFunc(parts, func(p part) bool { return p.filled })
}

// listAsJSON is for a command, which gets every list as JSON, also one that an action gave back as a
// list of Go. Joined with commas nobody could tell a comma in a text from the next one.
func listAsJSON(val any) any {
	if kind := reflect.ValueOf(val).Kind(); kind == reflect.Slice || kind == reflect.Array {
		return plainValue(val)
	}
	return val
}

// fillCommand puts the values into a command. The text of a value is never part of the command: it
// goes into the environment of the shell, and the command names only the variable, quoted for the
// place where it stands. So the shell never reads a value as anything but one piece of text.
func (s Scope) fillCommand(command string) (text string, env []string, err error) {
	all := s.guarded()
	if !all && !s.hasOwn(command) {
		return ExpandString(command, s), nil, nil
	}
	parts, err := s.parts(command, all)
	if err != nil {
		return "", nil, err
	}
	sh := newShellText()
	for _, p := range parts {
		if !p.filled {
			sh.write(p.text)
			continue
		}
		val := formatExpandedString(listAsJSON(p.val))
		if strings.ContainsRune(val, 0) {
			return "", nil, errors.New("a value for a command has a zero byte in it")
		}
		name := "RUN_VALUE_" + strconv.Itoa(len(env)+1)
		if err := sh.place(name); err != nil {
			return "", nil, err
		}
		env = append(env, name+"="+val)
	}
	return sh.text(), env, sh.end()
}

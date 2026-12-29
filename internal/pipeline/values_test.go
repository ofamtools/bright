package pipeline

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// hostile tries everything that ends a word, a quote or a command. When a shell reads any of it as
// code, there is a file with the name broken.
const hostile = `it's "x"; touch broken; $(touch broken) ` + "`touch broken`" + ` ${x:=$(touch broken)} a[$(touch broken)] \" $last.output {{other}} $$ -n * ' " | touch broken &` + "\ntouch broken\nEOF\n)}]]end"

// TestAValueIsOnlyText runs commands with a real shell, with the value in every kind of place.
func TestAValueIsOnlyText(t *testing.T) {
	dir := t.TempDir()
	scope := Scope{
		Values:  map[string]any{"v": hostile, "other": "OTHER"},
		Results: map[string]*StepGave{"dry.er": {Data: map[string]any{"field": hostile}}},
		Last:    map[string]any{"output": "LAST"}, LastOutput: hostile,
		Legacy: map[string]string{"lastOutput": hostile},
	}
	commands := []string{
		`printf %s {{v}}`,
		`printf %s "{{v}}"`,
		`printf %s '{{v}}'`,
		`printf %s {{dry.er.field}}`,
		`printf %s "{{lastOutput}}"`,
		`printf %s "$(printf %s {{v}})"`,
		`printf %s "$(printf %s "{{v}}")"`,
		"printf %s \"`printf %s \"{{v}}\"`\"",
		`x={{v}}; printf %s "$x"`,
		`export X={{v}} && printf %s "$X"`,
		`sh -c 'printf %s "$1"' - {{v}}`,
		"true # don't\nprintf %s {{v}}",
		`case a in a) printf %s {{v}} ;; esac`,
		`if [ -n {{v}} ]; then (printf %s {{v}}); fi`,
		"true <<'EOF'\nit's $((\nEOF\nprintf %s {{v}}",
		"cat <<'EOF' >/dev/null; printf %s {{v}}\nx\nEOF",
		"true <<-A <<- B\n\tA\nx\n\tB\nprintf %s {{v}}",
		// Beside a program that runs code, as an argument.
		`bash -euo pipefail -c 'printf %s "$1"' - {{v}}`,
		`python3 -c 'import sys; sys.stdout.write(sys.argv[1])' {{v}}`,
		`perl -e 'print $ARGV[0]' -- {{v}}`,
		`printf %s {{v}} | python3 -c 'import sys; sys.stdout.write(sys.stdin.read())'`,
		`printf %s {{v}} | sh -c cat`,
		`echo 'printf %s "$1"' >s.sh; sh s.sh {{v}} 2>&1`,
		`true {{v}} | true || { true; exit 1; }; echo true | sh && printf %s {{v}}`,
		`make --version >/dev/null; true >/dev/null 2>&1 &>/dev/null; printf %s {{v}}`,
	}
	// On a Mac sh is bash. Elsewhere it can be a shell that does not know these.
	if exec.Command("sh", "-c", "[[ a == a ]]").Run() == nil {
		commands = append(commands,
			`true don\'t "it's" 'a"b' $'it\'s'; printf %s {{v}}`,
			`true "${HOME:-"}"}" $((1 + (2))) <<<x; printf %s {{v}}`,
			`[[ a == a ]] && eval true && printf %s {{v}}`,
			`bash -- /dev/stdin {{v}} <<<'printf %s "$1"'`,
		)
	}
	for _, command := range commands {
		step, err := ExpandStep(StepSpec{Command: command}, scope)
		if err != nil {
			t.Errorf("%s: %v", command, err)
			continue
		}
		if out, err := runCommand(t.Context(), anyStart, step, dir, nil, nil); err != nil || out != hostile {
			t.Errorf("%s\nbecame %s\nand gave %q, %v", command, step.Command, out, err)
		}
	}
	// Here a shell would read the text of a variable as code.
	for _, command := range []string{
		`bash -c "echo {{v}}"`, `heavy bash -euo pipefail -c 'echo {{v}}'`, `/bin/sh -ec {{v}}`, `python3 -c'print({{v}})'`,
		`eval echo {{v}}`, `eval "$(echo {{v}})"`, `if true; then eval {{v}}; fi`, `echo $(( {{v}} + 1 ))`, `(( {{v}} ))`, `echo $[ {{v}} ]`,
		`echo ${HOME:{{v}}}`, `a[{{v}}]=1`, `[[ 1 -eq 1 && {{v}} -eq 1 ]]`, `let {{v}}`, `unset {{v}}`, `export {{v}}`, `printf -v {{v}} x`,
		"cat <<EOF\n{{v}}\nEOF", `echo \{{v}}`, `echo "${{v}}"`, `trap {{v}} EXIT`,
		`bash -c -- {{v}}`, `sh -c -e {{v}}`, `bash +x -c {{v}}`, `bash --rcfile x -c {{v}}`, `bash "-c" {{v}}`, `sh {{v}}`,
		`python3 -W ignore -c {{v}}`, `perl -E {{v}}`, `node -p {{v}}`, `node --eval={{v}}`, `ruby -e true -e {{v}}`,
		`bash <<<{{v}}`, `source /dev/stdin <<< {{v}}`, `bash <(echo {{v}})`, `. <(echo {{v}})`,
		`echo {{v}} | bash`, `echo {{v}} | tee x | env bash -s`, `echo {{v}} |& sh`, "echo {{v}} |\n sh", `echo {{v}} | (cd /; sh)`, `echo {{v}} | { cd /; sh; }`, `echo "$(echo {{v}} | sh)"`,
		`>/dev/null eval {{v}}`, `2>&1 eval {{v}}`, `1>&2 bash -c {{v}}`, `true &>/dev/null; eval {{v}}`, `time -p eval {{v}}`, `f() { eval {{v}}; }; f`,
		`make X={{v}}`,
	} {
		if step, err := ExpandStep(StepSpec{Command: command}, scope); err == nil || !strings.Contains(err.Error(), "a value cannot stand") || !strings.Contains(err.Error(), "Instead, ") {
			t.Errorf("%s became %s, %v", command, step.Command, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "broken")); err == nil {
		t.Error("a value was run")
	}
}

func TestARunWithValues(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dir := t.TempDir()
	steps := []any{
		map[string]any{"id": "take", "name": "Take", "kind": "record", "action": "basket.take", "args": map[string]any{"from": "{{basket}}", "note": "for {{who}}: $last"}},
		map[string]any{"id": "wash", "name": "Wash", "kind": "shell", "command": "printf '%s %s %s' {{who}} {{take.count}} {{take.shirts}}"},
		map[string]any{"id": "tell", "name": "Tell", "kind": "record", "action": "basket.tell", "args": map[string]any{"list": "{{take.shirts}}", "text": "{{wash.output}}", "last": "{{lastOutput}}"}},
	}
	if _, err := st.Create(t.Context(), "pipeline", "laundry", map[string]any{"title": "Laundry", "cwd": dir, "useWorktree": false, "steps": steps}); err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]any{}
	e := NewEngine(st, nil, func(_ context.Context, action string, args map[string]any) (any, error) {
		got[action] = args
		return struct {
			Shirts []string `json:"shirts"`
			Count  int      `json:"count"`
		}{[]string{"red", "blue"}, 2}, nil
	})
	run, err := e.Start(t.Context(), RunRequest{PipelineID: "laundry", Values: map[string]any{"who": hostile, "basket": []string{"b1", "b2"}}})
	if err != nil || run.StringProp("status") != "passed" {
		t.Fatalf("%v: %s", err, run.StringProp("summary"))
	}
	if want := map[string]any{"from": []any{"b1", "b2"}, "note": "for " + hostile + ": "}; !reflect.DeepEqual(got["basket.take"], want) {
		t.Errorf("take got %q", got["basket.take"])
	}
	if want := map[string]any{"list": []any{"red", "blue"}, "text": hostile + ` 2 ["red","blue"]`, "last": hostile + ` 2 ["red","blue"]`}; !reflect.DeepEqual(got["basket.tell"], want) {
		t.Errorf("tell got %q", got["basket.tell"])
	}
	if _, err := os.Stat(filepath.Join(dir, "broken")); err == nil {
		t.Error("a value was run")
	}
	if saved, _ := st.Get(t.Context(), run.Ref()); !reflect.DeepEqual(saved.Props["values"], map[string]any{"who": hostile, "basket": []any{"b1", "b2"}}) {
		t.Errorf("the run has the values %v", saved.Props["values"])
	}

	// What is missing is said before there is a run, and a value has a name that can be read.
	for values, want := range map[*map[string]any]string{
		{"basket": "b1"}:         `the step "Take" needs the value "who"`,
		{"who": "x", "a b": "c"}: `cannot be called "a b"`,
	} {
		if _, err := e.Start(t.Context(), RunRequest{PipelineID: "laundry", Values: *values}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", *values, err)
		}
	}
	if runs, _ := st.List(t.Context(), domain.Query{Kind: "run"}); len(runs) != 1 {
		t.Errorf("%d runs were made", len(runs))
	}
}

// An action that runs a command gets it as text, so a value must not stand in the middle of it.
func TestAValueInTheCommandOfAnAction(t *testing.T) {
	scope := Scope{Values: map[string]any{"v": "make test"}}
	step := func(command string) StepSpec {
		return StepSpec{Kind: "record", Action: "a", Args: map[string]any{"in": []any{map[string]any{"command": command}}}}
	}
	if _, err := ExpandStep(step("nice {{v}}"), scope); err == nil {
		t.Error("it was put into the command")
	}
	whole, err := ExpandStep(step("{{v}}"), scope)
	if err != nil || !reflect.DeepEqual(whole.Args["in"], []any{map[string]any{"command": "make test"}}) {
		t.Errorf("a whole command became %v, %v", whole.Args, err)
	}
}

package domain

import (
	"strings"
	"testing"
)

func offLimitsHere(list string) OffLimits {
	h := func(id, binary, brand, online, names string) Record {
		return Record{Kind: "harness", ID: id, Props: map[string]any{"binary": binary, "brand": brand, "online": online, "modelNames": names}}
	}
	p := func(harness, model, brand, online string) Record {
		return Record{Kind: "profile", ID: harness + model, Props: map[string]any{"harness": harness, "model": model, "brand": brand, "online": online}}
	}
	return NewOffLimits(list, []Record{
		h("claude", "claude", "Anthropic", "yes", "claude, opus, sonnet"), h("codex", "codex", "OpenAI", "yes", "gpt, codex"),
		h("antigravity", "agy", "Google", "yes", "gemini"), h("omp", "omp", "", "by model", ""), h("shell", "zsh", "", "no", ""),
		h("mine", "mine", "", "", ""),
	}, []Record{p("omp", "qwen3:8b", "Alibaba", "no"), p("omp", "big-one", "", "yes")})
}

func TestOffLimitsBlocksAStart(t *testing.T) {
	agent := func(id, binary string, args ...string) ProgramStart {
		return ProgramStart{Harness: id, Binary: binary, Args: args}
	}
	run := func(text string) ProgramStart { return ProgramStart{Binary: "sh", Args: []string{"-c", text}} }
	for _, tc := range []struct {
		list  string
		start ProgramStart
		by    string
	}{
		{"", agent("claude", "claude", "--model", "opus"), ""},
		{"program:codex", agent("codex", "/opt/bin/codex", "fix it"), "program:codex"},
		{"program:codex", agent("claude", "claude", "use codex"), ""},
		{"program:agy", agent("antigravity", "agy"), "program:agy"},
		{"codex", agent("codex", "codex"), "codex"},
		{"brand:anthropic", agent("claude", "claude"), "brand:anthropic"},
		{"brand:Anthropic", agent("omp", "omp", "--model", "opus"), "brand:Anthropic"},
		{"brand:Anthropic", agent("antigravity", "agy", "--model=claude-sonnet-5"), "brand:Anthropic"},
		{"brand:Alibaba", agent("omp", "omp", "--model", "qwen3:8b"), "brand:Alibaba"},
		{"brand:Google", agent("gemini", "gemini", "-p", "x"), "brand:Google"},
		{"model:opus", agent("claude", "claude", "--model", "claude-opus-5-6[1m]"), "model:opus"},
		{"model:opus", agent("claude", "claude", "--model", "sonnet", "--fallback-model", "opus"), "model:opus"},
		{"model:opus", ProgramStart{Harness: "claude", Binary: "claude", Model: "opus"}, "model:opus"},
		{"model:opus", ProgramStart{Harness: "claude", Binary: "claude", Args: []string{"--model", "sonnet"}, Model: "opus"}, ""},
		{"model:claude-opus-5-6", agent("omp", "omp", "--model", "anthropic/claude-opus-5.6"), "model:claude-opus-5-6"},
		{"model:claude-opus-5", agent("claude", "claude", "--model", "claude-opus-5-6"), ""},
		{"model:o3", agent("codex", "codex", "-c", `model="o3"`), "model:o3"},
		{"online", agent("claude", "claude"), "online"},
		{"online", agent("omp", "omp", "--model", "qwen3:8b"), ""},
		{"online", agent("omp", "omp", "--model", "big-one"), "online"},
		{"online", agent("omp", "omp"), "online"},
		{"online", agent("mine", "mine"), "online"},
		{"online", agent("shell", "zsh", "-l"), ""},
		{"online", run("make test"), ""},
		{"program:claude", run("cd x && nohup env A=1 claude -p hi"), "program:claude"},
		{"program:claude", run(`bash -lc 'echo hi; claude'`), "program:claude"},
		{"program:claude", run("x=$(claude -p hi)"), "program:claude"},
		{"program:claude", run("time (claude | tee log)"), "program:claude"},
		{"program:claude", ProgramStart{Harness: "shell", Binary: "zsh", Args: []string{"-l"}, Text: "claude"}, "program:claude"},
		{"model:opus", run("ANTHROPIC_MODEL=opus claude"), "model:opus"},
		{"program:claude", run("grep claude notes; cat ~/claude/x > claude; git commit -m 'claude; claude'"), ""},
		{"program:claude", run("cat <<EOF\nclaude\nEOF\nls"), ""},
		{"program:claude", run("sudo -u claude ls # claude"), ""},
		{"program:claude", run("case $x in claude) ls;; esac"), ""},
		{"program:claude", run("case $x in a) claude -p hi;; esac"), "program:claude"},
		{"program:claude", run(`eval "$(brew shellenv)"; claude -p hi`), "program:claude"},
	} {
		err := offLimitsHere(tc.list).Check(tc.start)
		by := ""
		if blocked, ok := err.(*OffLimitsError); ok {
			by = blocked.Entry()
		}
		if by != tc.by {
			t.Errorf("list %q, start %+v: blocked by %q, want %q (%v)", tc.list, tc.start, by, tc.by, err)
		}
	}
}

func TestOffLimitsSaysWhatIsNotKnown(t *testing.T) {
	l := offLimitsHere("model:opus")
	if got := l.NotKnown(ProgramStart{Harness: "omp", Binary: "omp"}); !strings.Contains(got, "cannot tell which model omp") {
		t.Errorf("a start without a model: %q", got)
	}
	if got := l.NotKnown(ProgramStart{Harness: "omp", Binary: "omp", Args: []string{"--model", "sonnet"}}); got != "" {
		t.Errorf("a start with a model: %q", got)
	}
	err := offLimitsHere("program:omp").Check(ProgramStart{Harness: "omp", Binary: "omp"})
	for _, want := range []string{"“program:omp”", "model it would use is not known", "bright offlimits remove --entry program:omp"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v does not say %q", err, want)
		}
	}
}

func TestOffLimitsNoteComesOffAgain(t *testing.T) {
	l := offLimitsHere("brand:Anthropic,model:gpt-5")
	note, now := l.NewsSince("")
	if again, _ := l.NewsSince(now); again != "" || !strings.Contains(note, "everything of Anthropic, the model gpt-5") {
		t.Errorf("note %q, again %q", note, again)
	}
	gone, _ := offLimitsHere("").NewsSince(now)
	for _, n := range []string{note, gone} {
		if got := WithoutOffLimitsNote("Fix [this]\n\n" + n + "\n"); got != "Fix [this]" {
			t.Errorf("left %q", got)
		}
	}
}

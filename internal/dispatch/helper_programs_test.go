package dispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/checker"
)

// fakeProgram is an agent program that writes down its arguments and says something.
func fakeProgram(t *testing.T, dir, name, says string) {
	t.Helper()
	text := "#!/bin/sh\nprintf '%s|' " + name + " \"$@\" >> " + filepath.Join(dir, "asked") + "\nprintf '%s' '" + says + "'\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestHelpersAskTheNextProgramWhenTheFirstIsOffLimits(t *testing.T) {
	r, bin := newMessageRig(t), t.TempDir()
	t.Setenv("MABUCHII_TEST_EXEC_SUMMARY", "1")
	t.Setenv("MABUCHII_NO_EXEC", "")
	t.Setenv("PATH", bin)
	fakeProgram(t, bin, "claude", `{"result":"fine"}`)
	fakeProgram(t, bin, "codex", `{"type":"item.completed","item":{"type":"agent_message","text":"hold"}}`)
	message, _ := r.st.Create(t.Context(), "message", "", map[string]any{"title": "Words", "paneId": "p1"})
	r.set("setting", domain.HelperOrderSetting, "value", "claude,codex")
	r.set("setting", domain.CheckerSetting, "value", domain.CheckerOn)
	for _, tc := range []struct {
		list, program, model, verdict string
		asked                         string // the start of the command
		says                          string // what the Helpers page tells
	}{
		{"", "", "haiku", checker.Fine, "claude|-p|Input|--output-format|json|--model|haiku|--system-prompt|", "Claude Code with haiku"},
		{"brand:Anthropic", "auto", "haiku", checker.Hold, "codex|exec|--json|", "OpenAI Codex"},
		{"", "auto", "gpt-5-mini", checker.Hold, "codex|exec|--json|", "OpenAI Codex with gpt-5-mini"},
		{"", "codex", "haiku", checker.Hold, "codex|exec|--json|", "OpenAI Codex"},
		{"model:haiku", "claude", "", judgeOffLimits, "", "“model:haiku”"},
		{"online", "auto", "haiku", judgeOffLimits, "", "Also off limits: OpenAI Codex."},
	} {
		_ = os.Remove(filepath.Join(bin, "asked"))
		r.set("setting", domain.OffLimitsSetting, "value", tc.list)
		r.set("setting", domain.CheckerHarnessSetting, "value", tc.program)
		r.set("setting", domain.CheckerModelSetting, "value", tc.model)
		verdict := r.d.askClaude(t.Context(), "Input", message)
		raw, _ := os.ReadFile(filepath.Join(bin, "asked"))
		// The Claude program is also asked who pays.
		asked := strings.Replace(string(raw), "claude|auth|status|--json|", "", 1)
		if verdict != tc.verdict || !strings.HasPrefix(asked, tc.asked) || tc.asked == "" && asked != "" ||
			strings.Contains(asked, "codex|") && strings.Contains(asked, "haiku") {
			t.Errorf("%+v: verdict %q, asked %q", tc, verdict, asked)
		}
		view, err := r.d.AIOverview(t.Context(), 1)
		if kind := view.Kind(domain.AIMessageCheck); err != nil || !strings.HasSuffix(kind.Asks+kind.Blocked, tc.says) && !strings.Contains(kind.Blocked, tc.says) {
			t.Errorf("%+v: the page says %+v (%v)", tc, kind, err)
		}
	}
}

func TestASummaryPromptWhoseProgramIsOffLimitsDoesNotHoldUpTheOthers(t *testing.T) {
	r := newSummaryRig(t)
	r.set("setting", domain.OffLimitsSetting, "value", "program:codex")
	if _, err := r.st.Create(t.Context(), "project", "blocked", map[string]any{"title": "Blocked"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.Create(t.Context(), "prompt", "own", map[string]any{"title": "Mine", "scope": "turn", "projectId": "blocked", "harness": "codex", "body": "Sum up"}); err != nil {
		t.Fatal(err)
	}
	r.turn("first", map[string]any{"projectId": "blocked"})
	r.turn("second", nil)
	r.after(60e9)
	if len(r.asked) != 1 || r.summary("first") != "" || r.summary("second") == "" {
		t.Errorf("%d calls, first %q, second %q", len(r.asked), r.summary("first"), r.summary("second"))
	}
	view, _ := r.d.AIOverview(t.Context(), 1)
	if note := view.Kind(domain.AITurnSummary).Note; !strings.Contains(note, "not with the prompt “Mine”") {
		t.Errorf("the page does not say why: %s", note)
	}
	r.set("setting", domain.OffLimitsSetting, "value", "")
	if r.after(120e9); r.summary("first") == "" {
		t.Error("the turn is lost")
	}
}

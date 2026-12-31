package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/workers"
)

func TestHelpersTakeOnlyAnAllowedProgram(t *testing.T) {
	r := newMessageRig(t)
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	r.set("setting", domain.HelperOrderSetting, "value", "claude,codex")
	asked := ""
	run := func(_ context.Context, req workers.AgentSummaryRequest) (workers.AgentSummaryResponse, error) {
		asked = req.Harness
		return workers.AgentSummaryResponse{}, nil
	}
	for _, tc := range []struct{ list, harness, asked string }{
		{"", "auto", "claude"},
		{"brand:Anthropic", "auto", "codex"},
		{"brand:Anthropic", "claude", ""},
		{"online", "auto", ""},
	} {
		r.set("setting", domain.OffLimitsSetting, "value", tc.list)
		asked = ""
		before, _ := r.st.AICalls(t.Context(), 100)
		_, err := workers.AskAI(t.Context(), r.st, run, workers.AgentSummaryRequest{Harness: tc.harness}, workers.AICall{Kind: domain.AISummary})
		after, _ := r.st.AICalls(t.Context(), 100)
		if asked != tc.asked || domain.IsOffLimits(err) != (tc.asked == "") || (len(after) > len(before)) != (tc.asked != "") {
			t.Errorf("list %q, %s: asked %q, %d calls more, %v", tc.list, tc.harness, asked, len(after)-len(before), err)
		}
	}
	r.set("setting", "summary.mode", "value", "agent")
	view, err := r.d.AIOverview(t.Context(), 1)
	if err != nil || !strings.Contains(view.Kind(domain.AISummary).Blocked, "“online”") {
		t.Errorf("the Helpers page does not say why: %+v %v", view.Kind(domain.AISummary), err)
	}
}

func TestOffLimitsActions(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "") // with it no command comes as far as the list
	r := newMessageRig(t)
	do := func(action string, args map[string]any) (Result, error) {
		return r.d.Execute(t.Context(), action, args)
	}
	list := func(want string) {
		t.Helper()
		if l, err := r.st.OffLimits(t.Context()); err != nil || strings.Join(l.Entries(), ",") != want {
			t.Errorf("the list is %v, want %s (%v)", l.Entries(), want, err)
		}
	}
	r.set("setting", domain.DefaultHarnessSetting, "value", "claude")
	res, err := do("offlimits.add", map[string]any{"entry": "Brand: Anthropic"})
	if err != nil || !strings.Contains(res.Message, "is the default program") {
		t.Errorf("adding: %+v %v", res, err)
	}
	if res, err = do("offlimits.add", map[string]any{"entry": "opuss"}); err != nil || !strings.Contains(res.Message, "Nothing here has the name “opuss”") {
		t.Errorf("an unknown name: %+v %v", res, err)
	}
	list("brand:Anthropic,opuss")
	if _, err = do("record.toggle_off_limits", map[string]any{"kind": "harness", "id": "claude"}); err == nil || !strings.Contains(err.Error(), "remove --entry brand:Anthropic") {
		t.Errorf("a wider entry blocks it: %v", err)
	}
	for _, want := range []string{"brand:Anthropic,opuss,program:codex", "brand:Anthropic,opuss"} {
		if _, err = do("record.toggle_off_limits", map[string]any{"kind": "harness", "id": "codex"}); err != nil {
			t.Fatal(err)
		}
		list(want)
	}
	if _, err = do("shell.run", map[string]any{"command": "claude -p hi", "outputMode": "temp_artifact"}); !domain.IsOffLimits(err) {
		t.Errorf("a shell command that starts it: %v", err)
	}
	if err := mayStart(context.Background(), domain.ProgramStart{Text: "ls"}); err == nil {
		t.Error("a start that nobody asked about goes through")
	}
	for _, entry := range []string{"brand:anthropic", "opuss"} {
		if _, err = do("offlimits.remove", map[string]any{"entry": entry}); err != nil {
			t.Error(err)
		}
	}
	list("")
	if res, err = do("offlimits.list", nil); err != nil || !strings.Contains(res.Message, "Nothing is off limits") || !strings.Contains(res.Message, "model:opus") {
		t.Errorf("the empty list: %+v %v", res, err)
	}
}

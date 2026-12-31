package agenthook

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/setup"
	"ofam.dev/mabuchii/internal/store"
)

func TestSessionStartAutoPrimeEmitsContextAndRespectsSettings(t *testing.T) {
	ctx := t.Context()
	dbFile := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbFile)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	proj, err := st.Create(ctx, "project", "proj-wave-a", map[string]any{
		"title":       "Wave A Project",
		"description": "Deterministic rules rollout",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	ctxItem, err := st.Create(ctx, "context", "ctx-wave-a", map[string]any{
		"title":     "Important Wave A Context",
		"body":      "Always keep hooks fail-open.",
		"projectId": proj.ID,
	})
	if err != nil {
		t.Fatalf("create context: %v", err)
	}
	if _, err := st.Relate(ctx, ctxItem.Ref(), "in_project", proj.Ref(), nil); err != nil {
		t.Fatalf("relate context: %v", err)
	}
	tk, err := st.Create(ctx, "task", "tk-wave-a", map[string]any{
		"title":     "Auto-inject prime",
		"projectId": proj.ID,
		"status":    "in_progress",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := st.Create(ctx, "pane", "pane-wave-a", map[string]any{
		"title":     "Claude Pane",
		"taskId":    tk.ID,
		"projectId": proj.ID,
	}); err != nil {
		t.Fatalf("create pane: %v", err)
	}

	baseEnv := map[string]string{
		SocketEnv:             SocketOff,
		"MABUCHII_DB":         dbFile,
		"MABUCHII_PANE_ID":    "pane-wave-a",
		"MABUCHII_TASK_ID":    tk.ID,
		"MABUCHII_PROJECT_ID": proj.ID,
	}
	runHook := func(tool, payload string, env map[string]string) string {
		t.Helper()
		var out bytes.Buffer
		RunWithOut([]string{tool}, strings.NewReader(payload), &out, func(k string) string { return env[k] })
		return out.String()
	}

	// 1. Claude / Gemini / Codex SessionStart emits valid hookSpecificOutput JSON with FormatPrime content.
	for _, tc := range []struct {
		tool    string
		payload string
	}{
		{"claude", `{"hook_event_name":"SessionStart","session_id":"s1"}`},
		{"gemini", `{"hook_event_name":"SessionStart","session_id":"s2"}`},
		{"codex", `{"hook_event_name":"SessionStart","session_id":"s3"}`},
		{"omp", `{"hook_event_name":"session_start","session_id":"s4","busy":false}`},
		{"pi", `{"hook_event_name":"session_start","session_id":"s5","busy":false}`},
	} {
		raw := runHook(tc.tool, tc.payload, baseEnv)
		if raw == "" {
			t.Fatalf("%s: expected non-empty SessionStart output", tc.tool)
		}
		var env sessionStartEnvelope
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			t.Fatalf("%s: invalid JSON output %q: %v", tc.tool, raw, err)
		}
		if env.HookSpecificOutput.HookEventName != "SessionStart" {
			t.Errorf("%s: hookEventName = %q, want SessionStart", tc.tool, env.HookSpecificOutput.HookEventName)
		}
		for _, want := range []string{"# mabu prime", "pane-wave-a", "Wave A Project", "Important Wave A Context", "Auto-inject prime"} {
			if !strings.Contains(env.HookSpecificOutput.AdditionalContext, want) {
				t.Errorf("%s: additionalContext missing %q:\n%s", tc.tool, want, env.HookSpecificOutput.AdditionalContext)
			}
		}
	}

	// 2. Non-SessionStart events stay silent on stdout.
	if raw := runHook("claude", `{"hook_event_name":"Stop","last_assistant_message":"done"}`, baseEnv); raw != "" {
		t.Errorf("Stop hook should emit nothing, got %q", raw)
	}

	// 3. Outside a Mabuchii pane emits nothing.
	noPaneEnv := map[string]string{SocketEnv: SocketOff, "MABUCHII_DB": dbFile}
	if raw := runHook("claude", `{"hook_event_name":"SessionStart"}`, noPaneEnv); raw != "" {
		t.Errorf("outside pane should emit nothing, got %q", raw)
	}

	// 4. Opt-out setting hooks.session_start_auto_prime = false emits nothing.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.HooksSessionStartAutoPrimeSetting}, map[string]any{"value": false}); err != nil {
		t.Fatalf("disable auto prime: %v", err)
	}
	if raw := runHook("claude", `{"hook_event_name":"SessionStart"}`, baseEnv); raw != "" {
		t.Errorf("auto_prime=false should emit nothing, got %q", raw)
	}

	// 5. Re-enable and verify hooks.session_start_prime_max_bytes bounds output cleanly with valid UTF-8.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.HooksSessionStartAutoPrimeSetting}, map[string]any{"value": true}); err != nil {
		t.Fatalf("re-enable auto prime: %v", err)
	}
	const capBytes = 320
	if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.HooksSessionStartPrimeMaxBytesSetting}, map[string]any{"value": capBytes}); err != nil {
		t.Fatalf("set max bytes: %v", err)
	}
	raw := runHook("claude", `{"hook_event_name":"SessionStart"}`, baseEnv)
	var truncated sessionStartEnvelope
	if err := json.Unmarshal([]byte(raw), &truncated); err != nil {
		t.Fatalf("decode truncated output: %v (raw=%q)", err, raw)
	}
	got := truncated.HookSpecificOutput.AdditionalContext
	if len(got) > capBytes {
		t.Errorf("additionalContext len = %d, want <= %d", len(got), capBytes)
	}
	if !utf8.ValidString(got) {
		t.Errorf("truncated additionalContext is not valid UTF-8")
	}
	if !strings.Contains(got, "truncated") {
		t.Errorf("expected truncation marker in bounded output: %q", got)
	}

	// 6. Missing/unavailable DB fails open with zero output and no error.
	badDBEnv := map[string]string{
		SocketEnv:          SocketOff,
		"MABUCHII_DB":      filepath.Join(t.TempDir(), "does-not-exist.db"),
		"MABUCHII_PANE_ID": "pane-wave-a",
	}
	if raw := runHook("claude", `{"hook_event_name":"SessionStart"}`, badDBEnv); raw != "" {
		t.Errorf("missing DB should fail open silently, got %q", raw)
	}

	// 7. Verify formatSessionStartPayload matches setup.FormatPrimeFor content when untruncated.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.HooksSessionStartPrimeMaxBytesSetting}, map[string]any{"value": 65536}); err != nil {
		t.Fatalf("raise max bytes: %v", err)
	}
	wantPrime := strings.TrimSpace(setup.FormatPrimeFor(ctx, st, "pane-wave-a", tk.ID, proj.ID))
	fullPayload := formatSessionStartPayload(ctx, st, "pane-wave-a", tk.ID, proj.ID)
	var fullEnv sessionStartEnvelope
	if err := json.Unmarshal(fullPayload, &fullEnv); err != nil {
		t.Fatalf("decode full payload: %v", err)
	}
	if fullEnv.HookSpecificOutput.AdditionalContext != wantPrime {
		t.Errorf("untruncated prime mismatch:\ngot len=%d\nwant len=%d", len(fullEnv.HookSpecificOutput.AdditionalContext), len(wantPrime))
	}

	_ = st.Close()
}

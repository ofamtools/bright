package dispatch_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/providerusage"
	"ofam.dev/mabuchii/internal/store"
)

func newUsageTestEnv(t *testing.T) (*store.Store, *dispatch.Dispatcher) {
	t.Helper()
	t.Setenv("BRIGHT_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	return st, disp
}

func TestUsageStarterSeedsAndWave3CSettings(t *testing.T) {
	ctx := context.Background()
	st, _ := newUsageTestEnv(t)

	// Verify provider_usage & integration nouns seeded.
	puNoun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "provider_usage"})
	if err != nil {
		t.Fatalf("expected noun:provider_usage seeded: %v", err)
	}
	if sc := puNoun.NounSchema(); sc.Icon != "◔" || sc.Color != "cyan" {
		t.Fatalf("unexpected noun:provider_usage icon/color: %q / %q", sc.Icon, sc.Color)
	}

	intNoun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "integration"})
	if err != nil {
		t.Fatalf("expected noun:integration seeded: %v", err)
	}
	if sc := intNoun.NounSchema(); sc.Icon != "⇄" || sc.Color != "violet" {
		t.Fatalf("unexpected noun:integration icon/color: %q / %q", sc.Icon, sc.Color)
	}

	// Verify starter provider_usage rows.
	for _, id := range []string{"usage-google", "usage-anthropic", "usage-openai"} {
		if _, err := st.Get(ctx, domain.Ref{Kind: "provider_usage", ID: id}); err != nil {
			t.Fatalf("starter provider_usage %s missing: %v", id, err)
		}
	}

	// Verify starter integrations are disabled opt-in templates pointing to standard env vars.
	rl, err := st.Get(ctx, domain.Ref{Kind: "integration", ID: "int-runlayer"})
	if err != nil {
		t.Fatalf("starter int-runlayer missing: %v", err)
	}
	if rl.BoolProp("enabled") || rl.StringProp("envVar") != "RUNLAYER_API_KEY" {
		t.Fatalf("unexpected int-runlayer defaults: enabled=%v envVar=%q", rl.BoolProp("enabled"), rl.StringProp("envVar"))
	}

	sl, err := st.Get(ctx, domain.Ref{Kind: "integration", ID: "int-slack"})
	if err != nil {
		t.Fatalf("starter int-slack missing: %v", err)
	}
	if sl.BoolProp("enabled") || sl.StringProp("envVar") != "SLACK_BOT_TOKEN" {
		t.Fatalf("unexpected int-slack defaults: enabled=%v envVar=%q", sl.BoolProp("enabled"), sl.StringProp("envVar"))
	}

	// Verify all 4 Wave 3C settings are seeded with exact defaults.
	wantSettings := map[string]string{
		"usage.providers_enabled":     "google,anthropic,openai",
		"ui.files_page_default_view":  "tree",
		"ui.files_modal_default_view": "commander",
		"ui.prototypes_rich_theme":    "true",
	}
	for sid, want := range wantSettings {
		srec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: sid})
		if err != nil {
			t.Fatalf("Wave 3C setting %s missing: %v", sid, err)
		}
		if got := srec.StringProp("value"); got != want {
			t.Fatalf("setting %s = %q, want %q", sid, got, want)
		}
	}
}

func TestUsageRefreshAndSummary(t *testing.T) {
	st, disp := newUsageTestEnv(t)
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	home := t.TempDir()

	// Seed local fixtures for Google, Anthropic, and OpenAI (OpenAI in warning state at 88%).
	geminiDir := filepath.Join(home, ".gemini", "antigravity-cli")
	claudeDir := filepath.Join(home, ".claude")
	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "24")
	for _, dir := range []string{geminiDir, claudeDir, codexDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".gemini", "google_accounts.json"), []byte(`{"active":"owner@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(geminiDir, "history.jsonl"), []byte(`{"conversationId":"conv-1","timestamp":"2026-12-24T19:00:00Z"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "stats-cache.json"), []byte(`{"totalSessions":5,"totalMessages":80,"modelUsage":{"claude-opus-4-6":{"inputTokens":4000,"outputTokens":1000,"costUSD":0.5}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "rollout-2026-12-24T19-00-00.jsonl"),
		[]byte(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":15000}},"rate_limits":{"limit_id":"codex","plan_type":"prolite","primary":{"used_percent":88.0,"window_minutes":10080,"resets_at":1798377931}}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed Mabuchii store turns across all 3 providers.
	ctx := dispatch.WithUsageCollectOptions(context.Background(), providerusage.ProviderUsageCollectOptions{
		HomeDir:     home,
		Now:         now,
		DisableExec: true,
	})
	for _, tc := range []struct {
		id      string
		harness string
		prompt  string
	}{
		{"turn-g1", "antigravity", "Inspect Google usage"},
		{"turn-c1", "claude", "Inspect Anthropic usage"},
		{"turn-o1", "codex", "Inspect OpenAI usage"},
	} {
		if _, err := st.Create(ctx, "turn", tc.id, map[string]any{
			"harness": tc.harness,
			"prompt":  tc.prompt,
			"status":  "done",
		}); err != nil {
			t.Fatal(err)
		}
	}

	res, err := disp.Execute(ctx, "usage.refresh", nil)
	if err != nil {
		t.Fatalf("usage.refresh failed: %v", err)
	}
	if !strings.Contains(res.Message, "Google") || !strings.Contains(res.Message, "Anthropic") || !strings.Contains(res.Message, "OpenAI") {
		t.Fatalf("unexpected usage.refresh message: %q", res.Message)
	}

	// Verify persisted records in SQLite.
	gRec, err := st.Get(ctx, domain.Ref{Kind: "provider_usage", ID: "usage-google"})
	if err != nil {
		t.Fatal(err)
	}
	if gRec.StringProp("accountLabel") != "owner@example.com" || gRec.StringProp("status") != providerusage.UsageStatusOK {
		t.Fatalf("unexpected usage-google record: %+v", gRec.Props)
	}

	oRec, err := st.Get(ctx, domain.Ref{Kind: "provider_usage", ID: "usage-openai"})
	if err != nil {
		t.Fatal(err)
	}
	if oRec.StringProp("status") != providerusage.UsageStatusWarning || oRec.IntProp("weeklyUsedPct") != 88 {
		t.Fatalf("unexpected usage-openai record: %+v", oRec.Props)
	}

	// Verify usage.summary highlights warnings and puts Google first.
	sumRes, err := disp.Execute(ctx, "usage.summary", nil)
	if err != nil {
		t.Fatalf("usage.summary failed: %v", err)
	}
	if !strings.HasPrefix(sumRes.Message, "WARNING (1)") {
		t.Fatalf("expected WARNING highlight in summary message, got %q", sumRes.Message)
	}
	data, ok := sumRes.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data from usage.summary")
	}
	specs, _ := data["providers"].([]providerusage.ProviderUsageSpec)
	if len(specs) != 3 || specs[0].Provider != providerusage.ProviderGoogle {
		t.Fatalf("expected 3 providers with google first, got %+v", specs)
	}

	// Verify single-provider filter.
	singleRes, err := disp.Execute(ctx, "usage.refresh", map[string]any{"provider": "google"})
	if err != nil {
		t.Fatalf("single-provider usage.refresh failed: %v", err)
	}
	singleData := singleRes.Data.(map[string]any)
	if len(singleData["providers"].([]providerusage.ProviderUsageSpec)) != 1 {
		t.Fatalf("expected 1 refreshed provider, got %+v", singleData["providers"])
	}
}

func TestIntegrationCheckDispatch(t *testing.T) {
	st, disp := newUsageTestEnv(t)
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	secretVal := "rl_secret_token_never_leak_12345"

	ctx := dispatch.WithUsageCollectOptions(context.Background(), providerusage.ProviderUsageCollectOptions{
		Now:         now,
		DisableExec: true,
		EnvLookup: func(key string) (string, bool) {
			if key == "RUNLAYER_API_KEY" {
				return secretVal, true
			}
			return "", false
		},
	})

	// Enable both starter templates via standard store patch.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "integration", ID: "int-runlayer"}, "enabled", true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "integration", ID: "int-slack"}, "enabled", true); err != nil {
		t.Fatal(err)
	}

	res, err := disp.Execute(ctx, "integration.check", nil)
	if err != nil {
		t.Fatalf("integration.check failed: %v", err)
	}

	// Verify raw secret NEVER leaks anywhere in Result JSON or Message.
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), secretVal) {
		t.Fatalf("SECURITY VIOLATION: raw secret value leaked in integration.check response")
	}

	// Verify persisted statuses & lastSyncAt.
	rl, err := st.Get(ctx, domain.Ref{Kind: "integration", ID: "int-runlayer"})
	if err != nil {
		t.Fatal(err)
	}
	if rl.StringProp("status") != providerusage.IntegrationStatusConfigured || rl.StringProp("lastSyncAt") == "" {
		t.Fatalf("expected int-runlayer configured with lastSyncAt, got %+v", rl.Props)
	}

	sl, err := st.Get(ctx, domain.Ref{Kind: "integration", ID: "int-slack"})
	if err != nil {
		t.Fatal(err)
	}
	if sl.StringProp("status") != providerusage.IntegrationStatusDisconnected || sl.StringProp("lastSyncAt") == "" {
		t.Fatalf("expected int-slack disconnected with lastSyncAt, got %+v", sl.Props)
	}

	// Verify filtering by single integration ID.
	oneRes, err := disp.Execute(ctx, "integration.check", map[string]any{"id": "int-runlayer"})
	if err != nil {
		t.Fatalf("single integration.check failed: %v", err)
	}
	oneData := oneRes.Data.(map[string]any)
	if len(oneData["results"].([]providerusage.IntegrationCheckResult)) != 1 {
		t.Fatalf("expected 1 check result, got %+v", oneData["results"])
	}
}

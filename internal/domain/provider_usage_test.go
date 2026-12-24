package domain_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
)

func TestProviderUsageNormalizationAndStatus(t *testing.T) {
	cases := map[string]string{
		"google":      domain.ProviderGoogle,
		"gemini":      domain.ProviderGoogle,
		"antigravity": domain.ProviderGoogle,
		"agy":         domain.ProviderGoogle,
		"gemini-2.5":  domain.ProviderGoogle,
		"anthropic":   domain.ProviderAnthropic,
		"claude":      domain.ProviderAnthropic,
		"claude-opus": domain.ProviderAnthropic,
		"openai":      domain.ProviderOpenAI,
		"codex":       domain.ProviderOpenAI,
		"gpt-5":       domain.ProviderOpenAI,
		"shell":       "",
	}
	for in, want := range cases {
		if got := domain.NormalizeProvider(in); got != want {
			t.Errorf("NormalizeProvider(%q) = %q, want %q", in, got, want)
		}
	}

	gotEnabled := domain.ParseEnabledProviders("openai, google, agy, unknown, anthropic")
	wantEnabled := []string{"openai", "google", "anthropic"}
	if strings.Join(gotEnabled, ",") != strings.Join(wantEnabled, ",") {
		t.Fatalf("ParseEnabledProviders = %v, want %v", gotEnabled, wantEnabled)
	}

	if s := domain.ComputeUsageStatus(0, 0, 0, false, false); s != domain.UsageStatusUnknown {
		t.Fatalf("no quota/activity = %q, want unknown", s)
	}
	if s := domain.ComputeUsageStatus(0, 0, 0, false, true); s != domain.UsageStatusOK {
		t.Fatalf("activity only = %q, want ok", s)
	}
	if s := domain.ComputeUsageStatus(40, 79.9, 10, true, true); s != domain.UsageStatusOK {
		t.Fatalf("below 80%% = %q, want ok", s)
	}
	if s := domain.ComputeUsageStatus(10, 82.5, 20, true, true); s != domain.UsageStatusWarning {
		t.Fatalf("82.5%% = %q, want warning", s)
	}
	if s := domain.ComputeUsageStatus(10, 96.0, 20, true, true); s != domain.UsageStatusExhausted {
		t.Fatalf("96%% = %q, want exhausted", s)
	}
}

func TestProviderUsageGoogleCollector(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	home := t.TempDir()

	// Seed local ~/.gemini and ~/.gemini/antigravity-cli metadata fixtures.
	geminiDir := filepath.Join(home, ".gemini")
	agyCacheDir := filepath.Join(geminiDir, "antigravity-cli", "cache")
	if err := os.MkdirAll(agyCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(geminiDir, "google_accounts.json"), `{"active":"dev@example.com"}`)
	writeFixture(t, filepath.Join(geminiDir, "settings.json"), `{"security":{"auth":{"selectedType":"oauth-personal"}}}`)
	writeFixture(t, filepath.Join(geminiDir, "antigravity-cli", "history.jsonl"),
		`{"conversationId":"c1","display":"hello","timestamp":"2026-12-24T18:00:00Z"}`+"\n"+
			`{"conversationId":"c2","display":"world","timestamp":"2026-12-23T18:00:00Z"}`+"\n")
	writeFixture(t, filepath.Join(agyCacheDir, "conversation_metadata.json"),
		`{"conversations":{"c1":{"last_modified_time":"2026-12-24T19:00:00Z"},"c2":{"last_modified_time":"2026-12-20T19:00:00Z"}}}`)

	mockAgyJSON := `{
		"status": "SUCCESS",
		"usage": {"total_tokens": 1200},
		"command": {
			"name": "usage",
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"buckets": [
							{"id": "gemini-weekly", "window": "weekly", "remaining_fraction": 0.75, "reset_time": "2026-12-26T21:00:00Z"},
							{"id": "gemini-5h", "window": "5h", "remaining_fraction": 0.15, "reset_time": "2026-12-24T22:00:00Z"}
						]
					}
				]
			}
		}
	}`

	act := domain.StoreActivity{
		Provider:        domain.ProviderGoogle,
		TurnCount:       5,
		TodayTurnCount:  3,
		SummaryCount:    2,
		EstimatedTokens: 800,
	}

	execCalled := false
	opts := domain.ProviderUsageCollectOptions{
		HomeDir:     home,
		Now:         now,
		DisableExec: false,
		EnvLookup:   func(string) (string, bool) { return "", false },
		ExecCommand: func(_ context.Context, name string, args ...string) ([]byte, error) {
			execCalled = true
			if name != "agy" {
				t.Fatalf("unexpected command %q", name)
			}
			return []byte(mockAgyJSON), nil
		},
	}

	got := domain.CollectProviderUsage(context.Background(), domain.ProviderGoogle, opts, act)
	if !execCalled {
		t.Fatalf("expected mock agy CLI to be invoked when exec enabled")
	}
	if got.AccountLabel != "dev@example.com" {
		t.Fatalf("accountLabel = %q, want dev@example.com", got.AccountLabel)
	}
	if got.Plan != "oauth-personal" {
		t.Fatalf("plan = %q, want oauth-personal", got.Plan)
	}
	if got.WeeklyUsedPct != 25 {
		t.Fatalf("weeklyUsedPct = %v, want 25", got.WeeklyUsedPct)
	}
	if got.SessionUsedPct != 85 {
		t.Fatalf("sessionUsedPct = %v, want 85", got.SessionUsedPct)
	}
	if got.Status != domain.UsageStatusWarning {
		t.Fatalf("status = %q, want warning (85%% 5h window)", got.Status)
	}
	if got.ResetAt != "2026-12-24T22:00:00Z" {
		t.Fatalf("resetAt = %q, want earliest reset 2026-12-24T22:00:00Z", got.ResetAt)
	}
	if got.TokensUsed != 2000 {
		t.Fatalf("tokensUsed = %d, want 2000 (1200 cli + 800 store)", got.TokensUsed)
	}
	if got.Source != "agy-cli+local-logs+bright-store" {
		t.Fatalf("source = %q, want agy-cli+local-logs+bright-store", got.Source)
	}

	// Verify BRIGHT_NO_EXEC=1 strictly prevents CLI exec while still collecting local files + store.
	execCalled = false
	noExecOpts := opts
	noExecOpts.EnvLookup = func(k string) (string, bool) {
		if k == "BRIGHT_NO_EXEC" {
			return "1", true
		}
		return "", false
	}
	gotNoExec := domain.CollectProviderUsage(context.Background(), domain.ProviderGoogle, noExecOpts, act)
	if execCalled {
		t.Fatalf("BRIGHT_NO_EXEC=1 must never execute external commands")
	}
	if gotNoExec.Source != "local-logs+bright-store" {
		t.Fatalf("no-exec source = %q, want local-logs+bright-store", gotNoExec.Source)
	}
	if gotNoExec.Status != domain.UsageStatusOK {
		t.Fatalf("no-exec status = %q, want ok (local + store activity)", gotNoExec.Status)
	}
}

func TestProviderUsageAnthropicCollector(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(claudeDir, "stats-cache.json"), `{
		"totalSessions": 42,
		"totalMessages": 900,
		"lastComputedDate": "2026-12-24",
		"dailyActivity": [{"date":"2026-12-24","messageCount":30,"sessionCount":2,"toolCallCount":12}],
		"modelUsage": {
			"claude-opus-4-6": {
				"inputTokens": 10000,
				"outputTokens": 5000,
				"cacheReadInputTokens": 20000,
				"cacheCreationInputTokens": 1000,
				"costUSD": 2.3456
			}
		}
	}`)
	writeFixture(t, filepath.Join(claudeDir, "settings.json"), `{"model":"claude-opus-4-6"}`)

	act := domain.StoreActivity{
		Provider:        domain.ProviderAnthropic,
		TurnCount:       4,
		TodayTurnCount:  2,
		EstimatedTokens: 500,
	}
	opts := domain.ProviderUsageCollectOptions{
		HomeDir:     home,
		Now:         now,
		DisableExec: true,
	}

	got := domain.CollectProviderUsage(context.Background(), domain.ProviderAnthropic, opts, act)
	if got.TokensUsed != 36500 {
		t.Fatalf("tokensUsed = %d, want 36500", got.TokensUsed)
	}
	if got.CostUSD != 2.3456 {
		t.Fatalf("costUsd = %v, want 2.3456", got.CostUSD)
	}
	if got.Plan != "claude-opus-4-6" {
		t.Fatalf("plan = %q, want claude-opus-4-6", got.Plan)
	}
	if got.Status != domain.UsageStatusOK {
		t.Fatalf("status = %q, want ok", got.Status)
	}
	if got.Source != "local-logs+bright-store" {
		t.Fatalf("source = %q, want local-logs+bright-store", got.Source)
	}

	// Graceful fallback when ~/.claude does not exist at all.
	emptyHome := t.TempDir()
	fallbackOpts := domain.ProviderUsageCollectOptions{HomeDir: emptyHome, Now: now, DisableExec: true}
	fallback := domain.CollectProviderUsage(context.Background(), domain.ProviderAnthropic, fallbackOpts, act)
	if fallback.Source != "bright-store" || fallback.TokensUsed != 500 || fallback.Status != domain.UsageStatusOK {
		t.Fatalf("unexpected fallback result: %+v", fallback)
	}
}

func TestProviderUsageOpenAICollector(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	home := t.TempDir()
	sessDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "24")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Newer session with null premium rate_limits followed by older session with real codex rate_limits.
	writeFixture(t, filepath.Join(sessDir, "rollout-2026-12-24T19-00-00.jsonl"),
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":12000}},"rate_limits":{"limit_id":"premium","primary":null,"secondary":null}}}`+"\n")
	writeFixture(t, filepath.Join(sessDir, "rollout-2026-12-24T18-00-00.jsonl"),
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":38000}},"rate_limits":{"limit_id":"codex","plan_type":"prolite","primary":{"used_percent":97.0,"window_minutes":10080,"resets_at":1798377931},"secondary":{"used_percent":42.5,"window_minutes":300,"resets_at":1798160000}}}}`+"\n")

	act := domain.StoreActivity{
		Provider:        domain.ProviderOpenAI,
		TurnCount:       2,
		EstimatedTokens: 250,
	}
	opts := domain.ProviderUsageCollectOptions{HomeDir: home, Now: now, DisableExec: true}

	got := domain.CollectProviderUsage(context.Background(), domain.ProviderOpenAI, opts, act)
	if got.Plan != "prolite" {
		t.Fatalf("plan = %q, want prolite", got.Plan)
	}
	if got.WeeklyUsedPct != 97 {
		t.Fatalf("weeklyUsedPct = %v, want 97", got.WeeklyUsedPct)
	}
	if got.SessionUsedPct != 42.5 {
		t.Fatalf("sessionUsedPct = %v, want 42.5", got.SessionUsedPct)
	}
	if got.Status != domain.UsageStatusExhausted {
		t.Fatalf("status = %q, want exhausted (97%%)", got.Status)
	}
	if got.TokensUsed != 50250 {
		t.Fatalf("tokensUsed = %d, want 50250 (12000+38000+250)", got.TokensUsed)
	}
	if got.ResetAt == "" {
		t.Fatalf("expected non-empty RFC3339 resetAt")
	}
	if got.Source != "local-logs+bright-store" {
		t.Fatalf("source = %q, want local-logs+bright-store", got.Source)
	}
}

func TestProviderUsageStoreActivityAggregation(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	turns := []domain.Record{
		{ID: "t1", Kind: "turn", Props: map[string]any{"harness": "antigravity", "prompt": strings.Repeat("a", 400)}, UpdatedAt: now},
		{ID: "t2", Kind: "turn", Props: map[string]any{"harness": "claude", "tokensUsed": 1234}, UpdatedAt: now},
		{ID: "t3", Kind: "turn", Props: map[string]any{"harness": "codex", "prompt": "hi", "response": "hello"}, UpdatedAt: now.Add(-48 * time.Hour)},
		{ID: "t4", Kind: "turn", Props: map[string]any{"harness": "shell", "prompt": "ls"}, UpdatedAt: now},
	}
	summaries := []domain.Record{
		{ID: "s1", Kind: "summary_report", Props: map[string]any{"harness": "gemini", "body": strings.Repeat("b", 200)}, UpdatedAt: now},
	}

	agg := domain.AggregateStoreActivity(turns, summaries, now)
	if agg[domain.ProviderGoogle].TurnCount != 1 || agg[domain.ProviderGoogle].SummaryCount != 1 || agg[domain.ProviderGoogle].TodayTurnCount != 1 {
		t.Fatalf("unexpected google activity: %+v", agg[domain.ProviderGoogle])
	}
	if agg[domain.ProviderAnthropic].ExplicitTokens != 1234 {
		t.Fatalf("unexpected anthropic explicit tokens: %+v", agg[domain.ProviderAnthropic])
	}
	if agg[domain.ProviderOpenAI].TurnCount != 1 || agg[domain.ProviderOpenAI].TodayTurnCount != 0 {
		t.Fatalf("unexpected openai activity: %+v", agg[domain.ProviderOpenAI])
	}
	if _, ok := agg["shell"]; ok {
		t.Fatalf("shell harness must not be tracked as AI provider")
	}
}

func TestIntegrationCheckSecurityAndStates(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	secretVal := "xoxb-super-secret-do-not-leak-999"
	opts := domain.ProviderUsageCollectOptions{
		Now:         now,
		DisableExec: true,
		EnvLookup: func(k string) (string, bool) {
			if k == "SLACK_BOT_TOKEN" {
				return secretVal, true
			}
			return "", false
		},
	}

	// 1. Disabled by default -> status=disabled.
	disabled := domain.CheckIntegration(domain.IntegrationSpec{
		ID: "int-slack", Title: "Slack", Provider: "slack", Enabled: false, AuthKind: "env", EnvVar: "SLACK_BOT_TOKEN",
	}, opts)
	if disabled.Status != domain.IntegrationStatusDisabled {
		t.Fatalf("disabled status = %q, want disabled", disabled.Status)
	}

	// 2. Enabled + env present -> configured, zero secret leak!
	okRes := domain.CheckIntegration(domain.IntegrationSpec{
		ID: "int-slack", Title: "Slack", Provider: "slack", Enabled: true, AuthKind: "env", EnvVar: "SLACK_BOT_TOKEN",
	}, opts)
	if okRes.Status != domain.IntegrationStatusConfigured || !okRes.EnvPresent {
		t.Fatalf("expected configured + envPresent, got %+v", okRes)
	}
	rawJSON, _ := json.Marshal(okRes)
	if strings.Contains(string(rawJSON), secretVal) {
		t.Fatalf("SECURITY VIOLATION: raw secret value leaked into check result JSON")
	}

	// 3. Enabled + env missing -> disconnected.
	miss := domain.CheckIntegration(domain.IntegrationSpec{
		ID: "int-runlayer", Title: "Runlayer", Provider: "runlayer", Enabled: true, AuthKind: "env", EnvVar: "RUNLAYER_API_KEY",
	}, opts)
	if miss.Status != domain.IntegrationStatusDisconnected || miss.EnvPresent {
		t.Fatalf("expected disconnected, got %+v", miss)
	}

	// 4. Raw secret accidentally put into envVar -> error without echoing it!
	pastedSecret := "sk-live-secret-should-never-echo"
	badEnv := domain.CheckIntegration(domain.IntegrationSpec{
		ID: "int-bad", Title: "Bad", Provider: "custom", Enabled: true, AuthKind: "env", EnvVar: pastedSecret,
	}, opts)
	if badEnv.Status != domain.IntegrationStatusError {
		t.Fatalf("expected error for raw secret in envVar, got %+v", badEnv)
	}
	badJSON, _ := json.Marshal(badEnv)
	if strings.Contains(string(badJSON), pastedSecret) {
		t.Fatalf("SECURITY VIOLATION: pasted raw secret echoed in check result")
	}

	// 5. Invalid endpoint URL -> error.
	badURL := domain.CheckIntegration(domain.IntegrationSpec{
		ID: "int-hook", Title: "Hook", Provider: "webhook", Enabled: true, AuthKind: "env", EnvVar: "SLACK_BOT_TOKEN", Endpoint: "not-a-url",
	}, opts)
	if badURL.Status != domain.IntegrationStatusError {
		t.Fatalf("expected error for invalid endpoint URL, got %+v", badURL)
	}

	// 6. MCP integration readiness.
	mcpOK := domain.CheckIntegration(domain.IntegrationSpec{
		ID: "int-rl-mcp", Title: "Runlayer MCP", Provider: "runlayer", Enabled: true, AuthKind: "mcp", ChannelOrScope: "runlayer-mcp",
	}, opts)
	if mcpOK.Status != domain.IntegrationStatusConfigured || !mcpOK.MCPReady {
		t.Fatalf("expected MCP ready, got %+v", mcpOK)
	}
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture %s: %v", path, err)
	}
}

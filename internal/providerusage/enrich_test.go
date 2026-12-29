package providerusage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCollectEnrichedGoogleAnthropicOpenAI(t *testing.T) {
	now := time.Date(2026, 12, 29, 19, 30, 0, 0, time.UTC)
	home := t.TempDir()

	geminiDir := filepath.Join(home, ".gemini", "antigravity-cli", "cache")
	claudeDir := filepath.Join(home, ".claude")
	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "29")
	for _, dir := range []string{geminiDir, claudeDir, codexDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Google fixtures: agy usage --json + history + conversation_metadata.
	agyJSON := `{"status":"SUCCESS","command":{"name":"usage","data":{"plan":"pro","groups":[` +
		`{"name":"Gemini Models","buckets":[` +
		`{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.828,"reset_time":"2027-01-02T21:51:24Z"},` +
		`{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.936,"reset_time":"2026-12-30T00:00:00Z"}` +
		`]},{"name":"Claude and GPT models","buckets":[` +
		`{"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":1.0}` +
		`]}]}}}`
	if err := os.WriteFile(filepath.Join(home, ".gemini", "google_accounts.json"), []byte(`{"active":"dev@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gemini", "antigravity-cli", "history.jsonl"),
		[]byte(`{"conversationId":"c1","timestamp":"2026-12-29T18:00:00Z"}`+"\n"+
			`{"conversationId":"c2","timestamp":"2026-12-28T10:00:00Z"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(geminiDir, "conversation_metadata.json"),
		[]byte(`{"conversations":{"c1":{"last_modified_time":"2026-12-29T18:00:00Z"},"c2":{"last_modified_time":"2026-12-25T10:00:00Z"},"c3":{"last_modified_time":"2026-12-01T10:00:00Z"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Anthropic fixtures.
	if err := os.WriteFile(filepath.Join(claudeDir, "stats-cache.json"),
		[]byte(`{"totalSessions":42,"totalMessages":510,"dailyActivity":[{"date":"2026-12-29","messageCount":25,"sessionCount":3}],"modelUsage":{"claude-opus-4-6":{"inputTokens":9000000,"outputTokens":300000,"costUSD":14.5}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// OpenAI fixtures.
	codexPath := filepath.Join(codexDir, "rollout-2026-12-29T19-00-00.jsonl")
	if err := os.WriteFile(codexPath,
		[]byte(`{"timestamp":"2026-12-29T19:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":2100000}},"rate_limits":{"limit_id":"codex","plan_type":"prolite","primary":{"used_percent":88.0,"window_minutes":10080,"resets_at":"2027-01-03T12:00:00Z"}}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(codexPath, now, now)

	execCalls := 0
	opts := ProviderUsageCollectOptions{
		HomeDir: home,
		Now:     now,
		ExecCommand: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "agy" {
				execCalls++
				return []byte(agyJSON), nil
			}
			return nil, os.ErrNotExist
		},
	}

	// Google: weekly & session reported, daily unreported (-1), buckets human-readable.
	gSpec, gProps := CollectEnriched(context.Background(), ProviderGoogle, opts, StoreActivity{TurnCount: 1388, TodayTurnCount: 360, SummaryCount: 12})
	if execCalls != 1 {
		t.Fatalf("expected agy CLI called once, got %d", execCalls)
	}
	if gSpec.WeeklyUsedPct != 17.2 || gSpec.SessionUsedPct != 6.4 {
		t.Fatalf("unexpected google quota: weekly=%v session=%v", gSpec.WeeklyUsedPct, gSpec.SessionUsedPct)
	}
	if gProps["dailyUsedPct"] != UnreportedPct {
		t.Fatalf("expected google dailyUsedPct=%d, got %v", UnreportedPct, gProps["dailyUsedPct"])
	}
	if gProps["turnsToday"] != 360 || gProps["sessionsCount"] != 3 || gProps["sessions24h"] != 1 || gProps["sessions7d"] != 2 || gProps["promptsToday"] != 1 {
		t.Fatalf("unexpected google enriched metrics: %+v", gProps)
	}
	buckets, _ := gProps["quotaBuckets"].(string)
	if !strings.Contains(buckets, "Gemini Models · Weekly: 17.2% used") || strings.Contains(buckets, "{") {
		t.Fatalf("expected clean human quotaBuckets, got %q", buckets)
	}

	// Anthropic: no local quota % -> all -1; sessions/messages/models populated.
	_, aProps := CollectEnriched(context.Background(), ProviderAnthropic, opts, StoreActivity{TurnCount: 120, TodayTurnCount: 15})
	if aProps["dailyUsedPct"] != UnreportedPct || aProps["weeklyUsedPct"] != UnreportedPct || aProps["sessionUsedPct"] != UnreportedPct {
		t.Fatalf("expected anthropic unreported pcts=-1, got day=%v wk=%v sess=%v", aProps["dailyUsedPct"], aProps["weeklyUsedPct"], aProps["sessionUsedPct"])
	}
	if aProps["sessionsCount"] != 42 || aProps["messagesCount"] != 510 || aProps["promptsToday"] != 25 || aProps["turnsToday"] != 15 {
		t.Fatalf("unexpected anthropic enriched metrics: %+v", aProps)
	}
	if ab, _ := aProps["quotaBuckets"].(string); !strings.Contains(ab, "claude-opus-4-6: 9.3M tok ($14.50)") {
		t.Fatalf("unexpected anthropic model breakdown: %q", ab)
	}

	// OpenAI: weekly 88%, daily & session unreported (-1), sessions scanned populated.
	oSpec, oProps := CollectEnriched(context.Background(), ProviderOpenAI, opts, StoreActivity{TurnCount: 55, TodayTurnCount: 9})
	if oSpec.Status != UsageStatusWarning || oSpec.WeeklyUsedPct != 88 {
		t.Fatalf("unexpected openai spec: %+v", oSpec)
	}
	if oProps["dailyUsedPct"] != UnreportedPct || oProps["sessionUsedPct"] != UnreportedPct {
		t.Fatalf("expected openai unreported daily/session=-1, got day=%v sess=%v", oProps["dailyUsedPct"], oProps["sessionUsedPct"])
	}
	if oProps["sessionsCount"] != 1 || oProps["messagesCount"] != 1 || oProps["promptsToday"] != 1 || oProps["turnsToday"] != 9 {
		t.Fatalf("unexpected openai enriched metrics: %+v", oProps)
	}
	if ob, _ := oProps["quotaBuckets"].(string); !strings.Contains(ob, "Codex · Weekly (7d): 88.0% used") {
		t.Fatalf("unexpected openai quotaBuckets: %q", ob)
	}
}

func TestFormatRefreshMessage(t *testing.T) {
	specs := []ProviderUsageSpec{
		{Provider: ProviderGoogle, Status: UsageStatusOK},
		{Provider: ProviderAnthropic, Status: UsageStatusOK},
		{Provider: ProviderOpenAI, Status: UsageStatusWarning},
	}
	got := FormatRefreshMessage(specs, []string{ProviderOpenAI}, nil)
	want := "Refreshed 3 providers (Google · Anthropic · OpenAI) · 1 warning"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	single := FormatRefreshMessage(specs[:1], nil, nil)
	if single != "Refreshed Google usage" {
		t.Fatalf("single got %q", single)
	}
	if empty := FormatRefreshMessage(nil, nil, nil); empty != "No providers refreshed" {
		t.Fatalf("empty got %q", empty)
	}
}

func TestCollectEnrichedAnthropicUsageCachePopulatesQuotaAndReset(t *testing.T) {
	home := t.TempDir()
	cacheDir := filepath.Join(home, ".claude", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	usageJSON := `{
		"five_hour": {"utilization": 18.0, "resets_at": "2026-12-29T23:00:00+00:00"},
		"seven_day": {"utilization": 47.0, "utilization_precise": 46.2, "resets_at": "2026-12-30T08:00:00+00:00"},
		"limits": [
			{"kind": "weekly_all", "percent": 47, "resets_at": "2026-12-30T08:00:00+00:00"},
			{"kind": "weekly_scoped", "percent": 20, "resets_at": "2026-12-30T08:00:00+00:00", "scope": {"model": {"display_name": "Fable"}}}
		]
	}`
	if err := os.WriteFile(filepath.Join(cacheDir, "usage.json"), []byte(usageJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := ProviderUsageCollectOptions{
		HomeDir: home,
		Now:     time.Date(2026, 12, 29, 22, 0, 0, 0, time.UTC),
	}
	spec, props := CollectEnriched(context.Background(), ProviderAnthropic, opts, StoreActivity{TurnCount: 10, TodayTurnCount: 3})
	if spec.SessionUsedPct != 18 || spec.WeeklyUsedPct != 47 {
		t.Fatalf("expected session=18 weekly=47, got session=%v weekly=%v", spec.SessionUsedPct, spec.WeeklyUsedPct)
	}
	if props["sessionUsedPct"] != float64(18) || props["weeklyUsedPct"] != float64(47) {
		t.Fatalf("unexpected props pct: session=%v weekly=%v", props["sessionUsedPct"], props["weeklyUsedPct"])
	}
	if spec.ResetAt != "2026-12-29T23:00:00Z" {
		t.Fatalf("expected earliest resetAt 2026-12-29T23:00:00Z, got %q", spec.ResetAt)
	}
	buckets, _ := props["quotaBuckets"].(string)
	if !strings.Contains(buckets, "weekly all: 47%") || !strings.Contains(buckets, "weekly/Fable: 20%") {
		t.Fatalf("expected quotaBuckets to include weekly all & Fable limits, got:\n%s", buckets)
	}
}

package providerusage

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
)

const (
	ProviderGoogle    = "google"
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"

	UsageStatusOK        = "ok"
	UsageStatusWarning   = "warning"
	UsageStatusExhausted = "exhausted"
	UsageStatusUnknown   = "unknown"

	IntegrationStatusConfigured   = "configured"
	IntegrationStatusDisconnected = "disconnected"
	IntegrationStatusError        = "error"
	IntegrationStatusDisabled     = "disabled"

	defaultMaxSessionFiles = 12
	defaultMaxBytesPerFile = 512 * 1024
	defaultExecTimeout     = 3 * time.Second
)

// ProviderUsageSpec is the pure value object for a first-class kind="provider_usage" record.
type ProviderUsageSpec struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Provider       string  `json:"provider"`
	AccountLabel   string  `json:"accountLabel,omitempty"`
	Plan           string  `json:"plan,omitempty"`
	Status         string  `json:"status"`
	DailyUsedPct   float64 `json:"dailyUsedPct"`
	WeeklyUsedPct  float64 `json:"weeklyUsedPct"`
	SessionUsedPct float64 `json:"sessionUsedPct"`
	TokensUsed     int64   `json:"tokensUsed"`
	CostUSD        float64 `json:"costUsd"`
	ResetAt        string  `json:"resetAt,omitempty"`
	Source         string  `json:"source,omitempty"`
	CheckedAt      string  `json:"checkedAt,omitempty"`
	Notes          string  `json:"notes,omitempty"`
	TurnCount      int     `json:"turnCount,omitempty"`
	SummaryCount   int     `json:"summaryCount,omitempty"`
}

// IntegrationSpec is the pure value object for a first-class kind="integration" record.
// Raw secrets are never stored here; only env var references are kept.
type IntegrationSpec struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Provider        string `json:"provider"`
	Enabled         bool   `json:"enabled"`
	Endpoint        string `json:"endpoint,omitempty"`
	AuthKind        string `json:"authKind"`
	EnvVar          string `json:"envVar,omitempty"`
	ChannelOrScope  string `json:"channelOrScope,omitempty"`
	SyncIntervalSec int    `json:"syncIntervalSec"`
	LastSyncAt      string `json:"lastSyncAt,omitempty"`
	Status          string `json:"status"`
	Notes           string `json:"notes,omitempty"`
}

// IntegrationCheckResult is the sanitized verification result of CheckIntegration.
// It never includes raw environment variable values or credentials.
type IntegrationCheckResult struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Provider      string `json:"provider"`
	Enabled       bool   `json:"enabled"`
	AuthKind      string `json:"authKind"`
	EnvVar        string `json:"envVar,omitempty"`
	EnvPresent    bool   `json:"envPresent"`
	EndpointValid bool   `json:"endpointValid"`
	MCPReady      bool   `json:"mcpReady"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	CheckedAt     string `json:"checkedAt"`
}

// StoreActivity summarizes Bright's own SQLite turn and summary_report records per provider.
type StoreActivity struct {
	Provider        string    `json:"provider"`
	TurnCount       int       `json:"turnCount"`
	TodayTurnCount  int       `json:"todayTurnCount"`
	SummaryCount    int       `json:"summaryCount"`
	ExplicitTokens  int64     `json:"explicitTokens"`
	EstimatedTokens int64     `json:"estimatedTokens"`
	LastActivityAt  time.Time `json:"lastActivityAt,omitempty"`
}

// ProviderUsageCollectOptions configures local read-only collection with injectable
// paths, clock, command runner, and env lookup for deterministic testing.
type ProviderUsageCollectOptions struct {
	HomeDir         string
	Now             time.Time
	DisableExec     bool
	ExecCommand     func(ctx context.Context, name string, args ...string) ([]byte, error)
	EnvLookup       func(key string) (string, bool)
	MaxSessionFiles int
	MaxBytesPerFile int64
}

// KnownProviders returns the canonical provider order (Google prioritized first).
func KnownProviders() []string {
	return []string{ProviderGoogle, ProviderAnthropic, ProviderOpenAI}
}

// NormalizeProvider maps harness/model/provider aliases into canonical provider keys.
func NormalizeProvider(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case s == "", s == "shell", s == "zsh", s == "bash", s == "local":
		return ""
	case s == "google", s == "gemini", s == "gemini-cli", s == "antigravity", s == "agy",
		strings.HasPrefix(s, "gemini"), strings.HasPrefix(s, "agy"), strings.HasPrefix(s, "google"):
		return ProviderGoogle
	case s == "anthropic", s == "claude", s == "claude-code",
		strings.HasPrefix(s, "claude"), strings.HasPrefix(s, "anthropic"):
		return ProviderAnthropic
	case s == "openai", s == "codex", s == "gpt",
		strings.HasPrefix(s, "codex"), strings.HasPrefix(s, "openai"), strings.HasPrefix(s, "gpt-"), strings.HasPrefix(s, "o1"), strings.HasPrefix(s, "o3"), strings.HasPrefix(s, "o4"):
		return ProviderOpenAI
	default:
		return s
	}
}

// IsKnownProvider reports whether raw maps to one of the three built-in AI providers.
func IsKnownProvider(raw string) bool {
	switch NormalizeProvider(raw) {
	case ProviderGoogle, ProviderAnthropic, ProviderOpenAI:
		return true
	default:
		return false
	}
}

// ProviderRecordID returns the canonical provider_usage record ID for a provider.
func ProviderRecordID(provider string) string {
	norm := NormalizeProvider(provider)
	if norm == "" {
		norm = strings.ToLower(strings.TrimSpace(provider))
	}
	return "usage-" + norm
}

// ProviderDisplayTitle returns the default human display title for a provider.
func ProviderDisplayTitle(provider string) string {
	switch NormalizeProvider(provider) {
	case ProviderGoogle:
		return "Google · Gemini / Antigravity"
	case ProviderAnthropic:
		return "Anthropic · Claude"
	case ProviderOpenAI:
		return "OpenAI · Codex"
	default:
		p := strings.TrimSpace(provider)
		if p == "" {
			return "Provider Usage"
		}
		return strings.ToUpper(p[:1]) + p[1:]
	}
}

// ParseEnabledProviders parses a comma-separated provider list (e.g. from usage.providers_enabled).
func ParseEnabledProviders(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return KnownProviders()
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	}) {
		norm := NormalizeProvider(part)
		if norm == "" || seen[norm] {
			continue
		}
		if !IsKnownProvider(norm) {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	if len(out) == 0 {
		return KnownProviders()
	}
	return out
}

// ComputeUsageStatus maps usage percentages and observed activity into a canonical status.
func ComputeUsageStatus(dailyPct, weeklyPct, sessionPct float64, hasQuota, hasActivity bool) string {
	if hasQuota {
		maxPct := math.Max(dailyPct, math.Max(weeklyPct, sessionPct))
		switch {
		case maxPct >= 95:
			return UsageStatusExhausted
		case maxPct >= 80:
			return UsageStatusWarning
		default:
			return UsageStatusOK
		}
	}
	if hasActivity {
		return UsageStatusOK
	}
	return UsageStatusUnknown
}

// ParseProviderUsage parses a kind="provider_usage" Record into a ProviderUsageSpec.
func ParseProviderUsage(rec domain.Record) ProviderUsageSpec {
	prov := NormalizeProvider(rec.StringProp("provider"))
	if prov == "" {
		prov = strings.TrimPrefix(strings.ToLower(rec.ID), "usage-")
	}
	title := strings.TrimSpace(rec.StringProp("title"))
	if title == "" {
		title = ProviderDisplayTitle(prov)
	}
	status := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
	if status == "" {
		status = UsageStatusUnknown
	}
	return ProviderUsageSpec{
		ID:             rec.ID,
		Title:          title,
		Provider:       prov,
		AccountLabel:   strings.TrimSpace(rec.StringProp("accountLabel")),
		Plan:           strings.TrimSpace(rec.StringProp("plan")),
		Status:         status,
		DailyUsedPct:   floatProp(rec, "dailyUsedPct"),
		WeeklyUsedPct:  floatProp(rec, "weeklyUsedPct"),
		SessionUsedPct: floatProp(rec, "sessionUsedPct"),
		TokensUsed:     int64Prop(rec, "tokensUsed"),
		CostUSD:        floatProp(rec, "costUsd"),
		ResetAt:        strings.TrimSpace(rec.StringProp("resetAt")),
		Source:         strings.TrimSpace(rec.StringProp("source")),
		CheckedAt:      strings.TrimSpace(rec.StringProp("checkedAt")),
		Notes:          strings.TrimSpace(rec.StringProp("notes")),
		TurnCount:      rec.IntProp("turnCount"),
		SummaryCount:   rec.IntProp("summaryCount"),
	}
}

// ToProps converts ProviderUsageSpec into store record properties.
func (s ProviderUsageSpec) ToProps() map[string]any {
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = ProviderDisplayTitle(s.Provider)
	}
	status := strings.TrimSpace(s.Status)
	if status == "" {
		status = UsageStatusUnknown
	}
	return map[string]any{
		"title":          title,
		"provider":       NormalizeProvider(s.Provider),
		"accountLabel":   strings.TrimSpace(s.AccountLabel),
		"plan":           strings.TrimSpace(s.Plan),
		"status":         status,
		"dailyUsedPct":   round1(clampPct(s.DailyUsedPct)),
		"weeklyUsedPct":  round1(clampPct(s.WeeklyUsedPct)),
		"sessionUsedPct": round1(clampPct(s.SessionUsedPct)),
		"tokensUsed":     s.TokensUsed,
		"costUsd":        round4(math.Max(0, s.CostUSD)),
		"resetAt":        strings.TrimSpace(s.ResetAt),
		"source":         strings.TrimSpace(s.Source),
		"checkedAt":      strings.TrimSpace(s.CheckedAt),
		"notes":          strings.TrimSpace(s.Notes),
		"turnCount":      s.TurnCount,
		"summaryCount":   s.SummaryCount,
	}
}

// ParseIntegration parses a kind="integration" Record into an IntegrationSpec.
func ParseIntegration(rec domain.Record) IntegrationSpec {
	prov := strings.ToLower(strings.TrimSpace(rec.StringProp("provider")))
	if prov == "" {
		prov = "custom"
	}
	authKind := strings.ToLower(strings.TrimSpace(rec.StringProp("authKind")))
	if authKind == "" {
		authKind = "env"
	}
	status := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
	if status == "" {
		status = IntegrationStatusDisabled
	}
	enabled := false
	if raw, ok := rec.Props["enabled"]; ok && raw != nil {
		enabled = domain.Truthy(raw)
	}
	syncInterval := rec.IntProp("syncIntervalSec")
	if syncInterval <= 0 {
		syncInterval = 300
	}
	title := strings.TrimSpace(rec.StringProp("title"))
	if title == "" {
		title = rec.ID
	}
	return IntegrationSpec{
		ID:              rec.ID,
		Title:           title,
		Provider:        prov,
		Enabled:         enabled,
		Endpoint:        strings.TrimSpace(rec.StringProp("endpoint")),
		AuthKind:        authKind,
		EnvVar:          strings.TrimSpace(rec.StringProp("envVar")),
		ChannelOrScope:  strings.TrimSpace(rec.StringProp("channelOrScope")),
		SyncIntervalSec: syncInterval,
		LastSyncAt:      strings.TrimSpace(rec.StringProp("lastSyncAt")),
		Status:          status,
		Notes:           strings.TrimSpace(rec.StringProp("notes")),
	}
}

// ToProps converts IntegrationSpec into store record properties.
func (s IntegrationSpec) ToProps() map[string]any {
	return map[string]any{
		"title":           strings.TrimSpace(s.Title),
		"provider":        strings.ToLower(strings.TrimSpace(s.Provider)),
		"enabled":         s.Enabled,
		"endpoint":        strings.TrimSpace(s.Endpoint),
		"authKind":        strings.ToLower(strings.TrimSpace(s.AuthKind)),
		"envVar":          strings.TrimSpace(s.EnvVar),
		"channelOrScope":  strings.TrimSpace(s.ChannelOrScope),
		"syncIntervalSec": s.SyncIntervalSec,
		"lastSyncAt":      strings.TrimSpace(s.LastSyncAt),
		"status":          strings.ToLower(strings.TrimSpace(s.Status)),
		"notes":           strings.TrimSpace(s.Notes),
	}
}

// SortProviderUsages sorts records in canonical priority order: Google first, then Anthropic, OpenAI, then others.
func SortProviderUsages(specs []ProviderUsageSpec) {
	rank := func(p string) int {
		switch NormalizeProvider(p) {
		case ProviderGoogle:
			return 0
		case ProviderAnthropic:
			return 1
		case ProviderOpenAI:
			return 2
		default:
			return 3
		}
	}
	slices.SortFunc(specs, func(a, b ProviderUsageSpec) int {
		return cmp.Or(
			cmp.Compare(rank(a.Provider), rank(b.Provider)),
			cmp.Compare(a.Provider, b.Provider),
			cmp.Compare(a.ID, b.ID),
		)
	})
}

// AggregateStoreActivity aggregates Bright's own SQLite turn and summary_report records by provider.
func AggregateStoreActivity(turns, summaries []domain.Record, now time.Time) map[string]StoreActivity {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	todayUTC := now.UTC().Format("2006-01-02")
	out := make(map[string]StoreActivity, 3)

	ensureAct := func(prov string) StoreActivity {
		a, ok := out[prov]
		if !ok {
			a = StoreActivity{Provider: prov}
		}
		return a
	}

	for _, t := range turns {
		prov := NormalizeProvider(cmp.Or(t.StringProp("harness"), t.StringProp("model"), t.StringProp("provider")))
		if !IsKnownProvider(prov) {
			continue
		}
		a := ensureAct(prov)
		a.TurnCount++
		ts := cmp.Or(t.UpdatedAt, t.CreatedAt)
		if !ts.IsZero() {
			if ts.UTC().Format("2006-01-02") == todayUTC {
				a.TodayTurnCount++
			}
			if ts.After(a.LastActivityAt) {
				a.LastActivityAt = ts
			}
		}
		if explicit := firstPositiveInt64(t, "tokensUsed", "totalTokens"); explicit > 0 {
			a.ExplicitTokens += explicit
		} else {
			chars := len(t.StringProp("prompt")) + len(t.StringProp("response")) + len(t.StringProp("summary"))
			if chars > 0 {
				a.EstimatedTokens += int64(max(1, chars/4))
			}
		}
		out[prov] = a
	}

	for _, s := range summaries {
		prov := NormalizeProvider(cmp.Or(s.StringProp("harness"), s.StringProp("model"), s.StringProp("provider")))
		if !IsKnownProvider(prov) {
			continue
		}
		a := ensureAct(prov)
		a.SummaryCount++
		ts := cmp.Or(s.UpdatedAt, s.CreatedAt)
		if !ts.IsZero() && ts.After(a.LastActivityAt) {
			a.LastActivityAt = ts
		}
		if explicit := firstPositiveInt64(s, "tokensUsed", "totalTokens"); explicit > 0 {
			a.ExplicitTokens += explicit
		} else {
			chars := len(s.StringProp("body")) + len(s.StringProp("summary")) + len(s.StringProp("outline"))
			if chars > 0 {
				a.EstimatedTokens += int64(max(1, chars/4))
			}
		}
		out[prov] = a
	}

	return out
}

// FormatUsageSummaryLine produces a compact scannable single-line breakdown for one provider.
func FormatUsageSummaryLine(spec ProviderUsageSpec) string {
	name := cmp.Or(strings.ToUpper(spec.Provider[:min(1, len(spec.Provider))])+spec.Provider[min(1, len(spec.Provider)):], spec.ID)
	switch NormalizeProvider(spec.Provider) {
	case ProviderGoogle:
		name = "Google"
	case ProviderAnthropic:
		name = "Anthropic"
	case ProviderOpenAI:
		name = "OpenAI"
	}
	var parts []string
	if spec.WeeklyUsedPct > 0 {
		parts = append(parts, fmt.Sprintf("%g%% wk", round1(spec.WeeklyUsedPct)))
	}
	if spec.DailyUsedPct > 0 {
		parts = append(parts, fmt.Sprintf("%g%% day", round1(spec.DailyUsedPct)))
	}
	if spec.SessionUsedPct > 0 {
		parts = append(parts, fmt.Sprintf("%g%% 5h", round1(spec.SessionUsedPct)))
	}
	if spec.TokensUsed > 0 {
		parts = append(parts, formatCompactTokens(spec.TokensUsed)+" tok")
	}
	if spec.CostUSD > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f", spec.CostUSD))
	}
	if spec.TurnCount > 0 {
		parts = append(parts, fmt.Sprintf("%d turns", spec.TurnCount))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%s [%s]", name, cmp.Or(spec.Status, UsageStatusUnknown))
	}
	return fmt.Sprintf("%s [%s] (%s)", name, cmp.Or(spec.Status, UsageStatusUnknown), strings.Join(parts, ", "))
}

func formatCompactTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	default:
		return strconv.FormatInt(n, 10)
	}
}

func clampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func floatProp(rec domain.Record, name string) float64 {
	v, ok := rec.Prop(name)
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return t
	case float32:
		return float64(t)
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f
	default:
		return 0
	}
}

func int64Prop(rec domain.Record, name string) int64 {
	v, ok := rec.Prop(name)
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n
	default:
		return 0
	}
}

func firstPositiveInt64(rec domain.Record, keys ...string) int64 {
	for _, k := range keys {
		if n := int64Prop(rec, k); n > 0 {
			return n
		}
	}
	return 0
}

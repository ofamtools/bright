package domain

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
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
func ParseProviderUsage(rec Record) ProviderUsageSpec {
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
func ParseIntegration(rec Record) IntegrationSpec {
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
		enabled = Truthy(raw)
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
func AggregateStoreActivity(turns, summaries []Record, now time.Time) map[string]StoreActivity {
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

// CollectProviderUsage runs the read-only local collector for one provider and merges Bright store activity.
func CollectProviderUsage(ctx context.Context, provider string, opts ProviderUsageCollectOptions, activity StoreActivity) ProviderUsageSpec {
	opts = normalizeCollectOptions(opts)
	norm := NormalizeProvider(provider)
	switch norm {
	case ProviderGoogle:
		return collectGoogleUsage(ctx, opts, activity)
	case ProviderAnthropic:
		return collectAnthropicUsage(opts, activity)
	case ProviderOpenAI:
		return collectOpenAIUsage(opts, activity)
	default:
		return collectActivityOnlyUsage(provider, opts, activity)
	}
}

func normalizeCollectOptions(opts ProviderUsageCollectOptions) ProviderUsageCollectOptions {
	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	} else {
		opts.Now = opts.Now.UTC()
	}
	if opts.HomeDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			opts.HomeDir = h
		}
	}
	if opts.MaxSessionFiles <= 0 {
		opts.MaxSessionFiles = defaultMaxSessionFiles
	}
	if opts.MaxBytesPerFile <= 0 {
		opts.MaxBytesPerFile = defaultMaxBytesPerFile
	}
	if opts.EnvLookup == nil {
		opts.EnvLookup = os.LookupEnv
	}
	if v, ok := opts.EnvLookup("BRIGHT_NO_EXEC"); ok && Truthy(v) {
		opts.DisableExec = true
	}
	return opts
}

func collectActivityOnlyUsage(provider string, opts ProviderUsageCollectOptions, act StoreActivity) ProviderUsageSpec {
	tokens := act.ExplicitTokens + act.EstimatedTokens
	hasAct := act.TurnCount > 0 || act.SummaryCount > 0
	source := "none"
	if hasAct {
		source = "bright-store"
	}
	return ProviderUsageSpec{
		ID:           ProviderRecordID(provider),
		Title:        ProviderDisplayTitle(provider),
		Provider:     NormalizeProvider(provider),
		Status:       ComputeUsageStatus(0, 0, 0, false, hasAct),
		TokensUsed:   tokens,
		Source:       source,
		CheckedAt:    opts.Now.Format(time.RFC3339),
		TurnCount:    act.TurnCount,
		SummaryCount: act.SummaryCount,
		Notes:        formatStoreActivityNote(act),
	}
}

// --- Google / Gemini / Antigravity Collector (priority) ---

type agyUsageOutput struct {
	Status string `json:"status"`
	Usage  struct {
		InputTokens     int64 `json:"input_tokens"`
		OutputTokens    int64 `json:"output_tokens"`
		ThinkingTokens  int64 `json:"thinking_tokens"`
		CacheReadTokens int64 `json:"cache_read_tokens"`
		TotalTokens     int64 `json:"total_tokens"`
	} `json:"usage"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Plan   string `json:"plan"`
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					Name              string   `json:"name"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					UsedPercent       *float64 `json:"used_percent"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func collectGoogleUsage(ctx context.Context, opts ProviderUsageCollectOptions, act StoreActivity) ProviderUsageSpec {
	spec := ProviderUsageSpec{
		ID:           ProviderRecordID(ProviderGoogle),
		Title:        ProviderDisplayTitle(ProviderGoogle),
		Provider:     ProviderGoogle,
		CheckedAt:    opts.Now.Format(time.RFC3339),
		TurnCount:    act.TurnCount,
		SummaryCount: act.SummaryCount,
	}

	var sources []string
	var notes []string
	hasQuota := false
	hasLocalActivity := false

	// 1. Optional local `agy usage --json` CLI (skipped when DisableExec / BRIGHT_NO_EXEC=1).
	if raw, ok := runLocalCLI(ctx, opts, "agy", "usage", "--json"); ok {
		var parsed agyUsageOutput
		if err := json.Unmarshal(raw, &parsed); err == nil && len(parsed.Command.Data.Groups) > 0 {
			sources = append(sources, "agy-cli")
			if p := strings.TrimSpace(parsed.Command.Data.Plan); p != "" {
				spec.Plan = p
			}
			if parsed.Usage.TotalTokens > 0 {
				spec.TokensUsed += parsed.Usage.TotalTokens
			}
			// Prefer Gemini Models group, fall back to first group.
			chosenIdx := 0
			for i, g := range parsed.Command.Data.Groups {
				if strings.Contains(strings.ToLower(g.Name), "gemini") {
					chosenIdx = i
					break
				}
			}
			group := parsed.Command.Data.Groups[chosenIdx]
			var earliestReset time.Time
			var earliestResetStr string
			for _, b := range group.Buckets {
				var used float64
				hasVal := false
				if b.UsedPercent != nil {
					used = clampPct(*b.UsedPercent)
					hasVal = true
				} else if b.RemainingFraction != nil {
					used = clampPct((1.0 - *b.RemainingFraction) * 100.0)
					hasVal = true
				}
				if !hasVal {
					continue
				}
				hasQuota = true
				w := strings.ToLower(strings.TrimSpace(b.Window))
				idLow := strings.ToLower(b.ID)
				switch {
				case w == "weekly" || strings.Contains(idLow, "week"):
					spec.WeeklyUsedPct = round1(used)
				case w == "daily" || w == "24h" || strings.Contains(idLow, "day"):
					spec.DailyUsedPct = round1(used)
				default:
					// 5h / session window
					spec.SessionUsedPct = round1(used)
				}
				if rt := strings.TrimSpace(b.ResetTime); rt != "" {
					if ts, err := time.Parse(time.RFC3339, rt); err == nil {
						if earliestReset.IsZero() || ts.Before(earliestReset) {
							earliestReset = ts
							earliestResetStr = ts.UTC().Format(time.RFC3339)
						}
					} else if earliestResetStr == "" {
						earliestResetStr = rt
					}
				}
			}
			if earliestResetStr != "" {
				spec.ResetAt = earliestResetStr
			}
		}
	}

	// 2. Local ~/.gemini & ~/.gemini/antigravity-cli read-only metadata files.
	if opts.HomeDir != "" {
		geminiDir := filepath.Join(opts.HomeDir, ".gemini")
		localFound := false

		// google_accounts.json -> active account label (no tokens).
		if raw, err := readFileCapped(filepath.Join(geminiDir, "google_accounts.json"), 64*1024); err == nil {
			var acc struct {
				Active string `json:"active"`
			}
			if json.Unmarshal(raw, &acc) == nil && strings.TrimSpace(acc.Active) != "" {
				spec.AccountLabel = strings.TrimSpace(acc.Active)
				localFound = true
			}
		}

		// settings.json -> optional auth type hint (never credentials).
		if raw, err := readFileCapped(filepath.Join(geminiDir, "settings.json"), 128*1024); err == nil {
			var cfg struct {
				SelectedAuthType string `json:"selectedAuthType"`
				Security         struct {
					Auth struct {
						SelectedType string `json:"selectedType"`
					} `json:"auth"`
				} `json:"security"`
			}
			if json.Unmarshal(raw, &cfg) == nil {
				authType := cmp.Or(strings.TrimSpace(cfg.Security.Auth.SelectedType), strings.TrimSpace(cfg.SelectedAuthType))
				if authType != "" && spec.Plan == "" {
					spec.Plan = authType
				}
				if authType != "" {
					localFound = true
				}
			}
		}

		// antigravity-cli/history.jsonl -> prompt counts today & recent unique conversations.
		histPath := filepath.Join(geminiDir, "antigravity-cli", "history.jsonl")
		if raw, err := readFileCapped(histPath, opts.MaxBytesPerFile); err == nil && len(raw) > 0 {
			todayCount, recentCount, convCount := parseTimestampedHistoryJSONL(raw, opts.Now, "conversationId")
			if recentCount > 0 {
				localFound = true
				hasLocalActivity = true
				notes = append(notes, fmt.Sprintf("agy history: %d today, %d recent prompts (%d conversations)", todayCount, recentCount, convCount))
			}
		}

		// antigravity-cli/cache/conversation_metadata.json -> total & 24h/7d conversation counts.
		metaPath := filepath.Join(geminiDir, "antigravity-cli", "cache", "conversation_metadata.json")
		if raw, err := readFileCapped(metaPath, 2*1024*1024); err == nil && len(raw) > 0 {
			var meta struct {
				Conversations map[string]struct {
					LastModifiedTime any `json:"last_modified_time"`
				} `json:"conversations"`
			}
			if json.Unmarshal(raw, &meta) == nil && len(meta.Conversations) > 0 {
				localFound = true
				hasLocalActivity = true
				dayCount := 0
				weekCount := 0
				for _, c := range meta.Conversations {
					if ts, ok := parseFlexibleTime(c.LastModifiedTime); ok {
						age := opts.Now.Sub(ts)
						if age <= 24*time.Hour {
							dayCount++
						}
						if age <= 7*24*time.Hour {
							weekCount++
						}
					}
				}
				notes = append(notes, fmt.Sprintf("agy conversations: %d total (%d 24h, %d 7d)", len(meta.Conversations), dayCount, weekCount))
			}
		}

		if localFound {
			sources = append(sources, "local-logs")
		}
	}

	// 3. Merge Bright SQLite activity.
	storeTokens := act.ExplicitTokens + act.EstimatedTokens
	if storeTokens > 0 {
		spec.TokensUsed += storeTokens
	}
	hasStoreAct := act.TurnCount > 0 || act.SummaryCount > 0
	if hasStoreAct {
		sources = append(sources, "bright-store")
		notes = append(notes, formatStoreActivityNote(act))
	}

	spec.Source = joinSources(sources)
	spec.Status = ComputeUsageStatus(spec.DailyUsedPct, spec.WeeklyUsedPct, spec.SessionUsedPct, hasQuota, hasLocalActivity || hasStoreAct)
	spec.Notes = strings.Join(notes, "; ")
	return spec
}

// --- Anthropic / Claude Collector ---

type claudeStatsCache struct {
	TotalSessions    int    `json:"totalSessions"`
	TotalMessages    int    `json:"totalMessages"`
	LastComputedDate string `json:"lastComputedDate"`
	DailyActivity    []struct {
		Date          string `json:"date"`
		MessageCount  int    `json:"messageCount"`
		SessionCount  int    `json:"sessionCount"`
		ToolCallCount int    `json:"toolCallCount"`
	} `json:"dailyActivity"`
	DailyModelTokens []struct {
		Date          string           `json:"date"`
		TokensByModel map[string]int64 `json:"tokensByModel"`
	} `json:"dailyModelTokens"`
	ModelUsage map[string]struct {
		InputTokens              int64   `json:"inputTokens"`
		OutputTokens             int64   `json:"outputTokens"`
		CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
		CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
		CostUSD                  float64 `json:"costUSD"`
	} `json:"modelUsage"`
}

func collectAnthropicUsage(opts ProviderUsageCollectOptions, act StoreActivity) ProviderUsageSpec {
	spec := ProviderUsageSpec{
		ID:           ProviderRecordID(ProviderAnthropic),
		Title:        ProviderDisplayTitle(ProviderAnthropic),
		Provider:     ProviderAnthropic,
		CheckedAt:    opts.Now.Format(time.RFC3339),
		TurnCount:    act.TurnCount,
		SummaryCount: act.SummaryCount,
	}

	var sources []string
	var notes []string
	hasLocalActivity := false

	if opts.HomeDir != "" {
		claudeDir := filepath.Join(opts.HomeDir, ".claude")
		localFound := false

		// 1. ~/.claude/stats-cache.json (never reads .credentials.json!)
		if raw, err := readFileCapped(filepath.Join(claudeDir, "stats-cache.json"), 2*1024*1024); err == nil && len(raw) > 0 {
			var stats claudeStatsCache
			if json.Unmarshal(raw, &stats) == nil {
				var totalTok int64
				var totalCost float64
				for _, mu := range stats.ModelUsage {
					totalTok += mu.InputTokens + mu.OutputTokens + mu.CacheReadInputTokens + mu.CacheCreationInputTokens
					totalCost += mu.CostUSD
				}
				if totalTok > 0 {
					spec.TokensUsed += totalTok
				}
				if totalCost > 0 {
					spec.CostUSD = round4(totalCost)
				}
				if stats.TotalSessions > 0 || stats.TotalMessages > 0 || totalTok > 0 {
					localFound = true
					hasLocalActivity = true
					note := fmt.Sprintf("claude stats: %d sessions, %d messages", stats.TotalSessions, stats.TotalMessages)
					if stats.LastComputedDate != "" {
						note += " (through " + stats.LastComputedDate + ")"
					}
					notes = append(notes, note)
				}
				todayStr := opts.Now.Format("2006-01-02")
				for _, d := range stats.DailyActivity {
					if d.Date == todayStr {
						notes = append(notes, fmt.Sprintf("today: %d msgs, %d tool calls", d.MessageCount, d.ToolCallCount))
						break
					}
				}
			}
		}

		// 2. ~/.claude/history.jsonl (capped tail read for fresh prompt activity)
		if raw, err := readFileCapped(filepath.Join(claudeDir, "history.jsonl"), opts.MaxBytesPerFile); err == nil && len(raw) > 0 {
			todayCount, recentCount, _ := parseTimestampedHistoryJSONL(raw, opts.Now, "sessionId")
			if recentCount > 0 {
				localFound = true
				hasLocalActivity = true
				notes = append(notes, fmt.Sprintf("claude history: %d today, %d recent prompts", todayCount, recentCount))
			}
		}

		// 3. ~/.claude/settings.json -> model hint only
		if raw, err := readFileCapped(filepath.Join(claudeDir, "settings.json"), 128*1024); err == nil {
			var cfg struct {
				Model string `json:"model"`
			}
			if json.Unmarshal(raw, &cfg) == nil && strings.TrimSpace(cfg.Model) != "" {
				spec.Plan = strings.TrimSpace(cfg.Model)
				localFound = true
			}
		}

		if localFound {
			sources = append(sources, "local-logs")
		}
	}

	// Merge Bright SQLite activity.
	storeTokens := act.ExplicitTokens + act.EstimatedTokens
	if storeTokens > 0 {
		spec.TokensUsed += storeTokens
	}
	hasStoreAct := act.TurnCount > 0 || act.SummaryCount > 0
	if hasStoreAct {
		sources = append(sources, "bright-store")
		notes = append(notes, formatStoreActivityNote(act))
	}

	spec.Source = joinSources(sources)
	spec.Status = ComputeUsageStatus(spec.DailyUsedPct, spec.WeeklyUsedPct, spec.SessionUsedPct, false, hasLocalActivity || hasStoreAct)
	spec.Notes = strings.Join(notes, "; ")
	return spec
}

// --- OpenAI / Codex Collector ---

type codexRateWindow struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int     `json:"window_minutes"`
	ResetsAt      any     `json:"resets_at"`
}

type codexEventLine struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type string `json:"type"`
		Info *struct {
			TotalTokenUsage *struct {
				InputTokens           int64 `json:"input_tokens"`
				CachedInputTokens     int64 `json:"cached_input_tokens"`
				OutputTokens          int64 `json:"output_tokens"`
				ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
				TotalTokens           int64 `json:"total_tokens"`
			} `json:"total_token_usage"`
		} `json:"info"`
		RateLimits *struct {
			LimitID   string           `json:"limit_id"`
			PlanType  string           `json:"plan_type"`
			Primary   *codexRateWindow `json:"primary"`
			Secondary *codexRateWindow `json:"secondary"`
		} `json:"rate_limits"`
	} `json:"payload"`
}

func collectOpenAIUsage(opts ProviderUsageCollectOptions, act StoreActivity) ProviderUsageSpec {
	spec := ProviderUsageSpec{
		ID:           ProviderRecordID(ProviderOpenAI),
		Title:        ProviderDisplayTitle(ProviderOpenAI),
		Provider:     ProviderOpenAI,
		CheckedAt:    opts.Now.Format(time.RFC3339),
		TurnCount:    act.TurnCount,
		SummaryCount: act.SummaryCount,
	}

	var sources []string
	var notes []string
	hasQuota := false
	hasLocalActivity := false

	if opts.HomeDir != "" {
		sessionsDir := filepath.Join(opts.HomeDir, ".codex", "sessions")
		files := findRecentJSONLFiles(sessionsDir, opts.MaxSessionFiles)
		var scannedTokens int64
		scannedFiles := 0
		var earliestReset time.Time
		var earliestResetStr string

		for _, path := range files {
			raw, err := readFileCapped(path, opts.MaxBytesPerFile)
			if err != nil || len(raw) == 0 {
				continue
			}
			scannedFiles++
			var fileMaxTokens int64
			var filePrimary, fileSecondary *codexRateWindow
			var filePlan string

			scanner := bufio.NewScanner(bytes.NewReader(raw))
			scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for scanner.Scan() {
				line := scanner.Bytes()
				if !bytes.Contains(line, []byte(`"token_count"`)) {
					continue
				}
				var ev codexEventLine
				if json.Unmarshal(line, &ev) != nil || ev.Payload.Type != "token_count" {
					continue
				}
				if ev.Payload.Info != nil && ev.Payload.Info.TotalTokenUsage != nil {
					if tok := ev.Payload.Info.TotalTokenUsage.TotalTokens; tok > fileMaxTokens {
						fileMaxTokens = tok
					}
				}
				if rl := ev.Payload.RateLimits; rl != nil {
					if rl.Primary != nil || rl.Secondary != nil {
						filePrimary = rl.Primary
						fileSecondary = rl.Secondary
						if strings.TrimSpace(rl.PlanType) != "" {
							filePlan = strings.TrimSpace(rl.PlanType)
						}
					}
				}
			}

			if fileMaxTokens > 0 {
				scannedTokens += fileMaxTokens
				hasLocalActivity = true
			}
			// Because files are ordered newest-first, lock onto the freshest rate-limit snapshot found.
			if !hasQuota && (filePrimary != nil || fileSecondary != nil) {
				hasQuota = true
				hasLocalActivity = true
				if filePlan != "" {
					spec.Plan = filePlan
				}
				for _, w := range []*codexRateWindow{filePrimary, fileSecondary} {
					if w == nil {
						continue
					}
					pct := round1(clampPct(w.UsedPercent))
					switch {
					case w.WindowMinutes >= 7200:
						spec.WeeklyUsedPct = pct
					case w.WindowMinutes >= 1200:
						spec.DailyUsedPct = pct
					case w.WindowMinutes > 0:
						spec.SessionUsedPct = pct
					default:
						spec.DailyUsedPct = pct
					}
					if ts, ok := parseFlexibleTime(w.ResetsAt); ok {
						if earliestReset.IsZero() || ts.Before(earliestReset) {
							earliestReset = ts
							earliestResetStr = ts.UTC().Format(time.RFC3339)
						}
					}
				}
			}
		}

		if earliestResetStr != "" {
			spec.ResetAt = earliestResetStr
		}
		if scannedTokens > 0 {
			spec.TokensUsed += scannedTokens
		}
		if scannedFiles > 0 && (hasQuota || scannedTokens > 0) {
			sources = append(sources, "local-logs")
			notes = append(notes, fmt.Sprintf("codex sessions: %d scanned (%s tok)", scannedFiles, formatCompactTokens(scannedTokens)))
		}
	}

	// Merge Bright SQLite activity.
	storeTokens := act.ExplicitTokens + act.EstimatedTokens
	if storeTokens > 0 {
		spec.TokensUsed += storeTokens
	}
	hasStoreAct := act.TurnCount > 0 || act.SummaryCount > 0
	if hasStoreAct {
		sources = append(sources, "bright-store")
		notes = append(notes, formatStoreActivityNote(act))
	}

	spec.Source = joinSources(sources)
	spec.Status = ComputeUsageStatus(spec.DailyUsedPct, spec.WeeklyUsedPct, spec.SessionUsedPct, hasQuota, hasLocalActivity || hasStoreAct)
	spec.Notes = strings.Join(notes, "; ")
	return spec
}

// --- External Integrations Verification (Read-Only, Zero Secret Leaks) ---

// CheckIntegration validates one integration record against local environment and config.
// It NEVER reads, stores, or returns secret values — only env var presence booleans.
func CheckIntegration(spec IntegrationSpec, opts ProviderUsageCollectOptions) IntegrationCheckResult {
	opts = normalizeCollectOptions(opts)
	checkedAt := opts.Now.Format(time.RFC3339)
	res := IntegrationCheckResult{
		ID:        spec.ID,
		Title:     cmp.Or(spec.Title, spec.ID),
		Provider:  cmp.Or(spec.Provider, "custom"),
		Enabled:   spec.Enabled,
		AuthKind:  cmp.Or(spec.AuthKind, "env"),
		EnvVar:    spec.EnvVar,
		CheckedAt: checkedAt,
	}

	if !spec.Enabled {
		res.Status = IntegrationStatusDisabled
		res.Message = "Disabled (opt-in; set enabled=true to activate)"
		return res
	}

	// Guard against accidentally pasting a raw secret into envVar instead of a variable name.
	if spec.EnvVar != "" && !isValidEnvVarName(spec.EnvVar) {
		res.EnvVar = "<invalid-env-var-name>"
		res.Status = IntegrationStatusError
		res.Message = "envVar must be an environment variable name (e.g. SLACK_BOT_TOKEN), never a raw secret"
		return res
	}

	// Validate endpoint syntax if provided.
	if spec.Endpoint != "" {
		if validEndpoint(spec.Endpoint, spec.AuthKind == "mcp") {
			res.EndpointValid = true
		} else {
			res.Status = IntegrationStatusError
			res.Message = "Invalid endpoint URL (expected http:// or https:// with host)"
			return res
		}
	}

	// Check env var presence without ever retaining or printing its value.
	if spec.EnvVar != "" {
		if val, ok := opts.EnvLookup(spec.EnvVar); ok && strings.TrimSpace(val) != "" {
			res.EnvPresent = true
		}
	}

	switch res.AuthKind {
	case "env", "token":
		if spec.EnvVar == "" {
			res.Status = IntegrationStatusError
			res.Message = fmt.Sprintf("authKind=%s requires envVar name", res.AuthKind)
			return res
		}
		if res.Provider == "webhook" && !res.EndpointValid {
			res.Status = IntegrationStatusError
			res.Message = "webhook integration requires a valid http(s) endpoint"
			return res
		}
		if res.EnvPresent {
			res.Status = IntegrationStatusConfigured
			res.Message = fmt.Sprintf("Ready (%s is set)", spec.EnvVar)
		} else {
			res.Status = IntegrationStatusDisconnected
			res.Message = fmt.Sprintf("Missing env var %s", spec.EnvVar)
		}
		return res

	case "mcp":
		res.MCPReady = res.EndpointValid || spec.ChannelOrScope != "" || res.EnvPresent
		if res.MCPReady {
			res.Status = IntegrationStatusConfigured
			res.Message = "MCP integration configured"
		} else {
			res.Status = IntegrationStatusDisconnected
			res.Message = "Set endpoint, channelOrScope (MCP server name), or envVar to connect"
		}
		return res

	case "oauth":
		if res.EnvPresent || res.EndpointValid || spec.ChannelOrScope != "" {
			res.Status = IntegrationStatusConfigured
			res.Message = "OAuth integration configured"
		} else {
			res.Status = IntegrationStatusDisconnected
			res.Message = "OAuth not yet connected (configure envVar, endpoint, or channelOrScope)"
		}
		return res

	default:
		res.Status = IntegrationStatusError
		res.Message = fmt.Sprintf("Unsupported authKind %q", res.AuthKind)
		return res
	}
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

// --- Internal Read-Only Helpers ---

func runLocalCLI(ctx context.Context, opts ProviderUsageCollectOptions, name string, args ...string) ([]byte, bool) {
	if opts.DisableExec {
		return nil, false
	}
	if opts.ExecCommand != nil {
		b, err := opts.ExecCommand(ctx, name, args...)
		return b, err == nil && len(b) > 0
	}
	if _, err := exec.LookPath(name); err != nil {
		return nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, defaultExecTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil, false
	}
	return out, true
}

func readFileCapped(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return nil, os.ErrNotExist
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytesPerFile
	}
	if info.Size() <= maxBytes {
		return io.ReadAll(io.LimitReader(f, maxBytes))
	}
	if _, err := f.Seek(info.Size()-maxBytes, io.SeekStart); err != nil {
		return nil, err
	}
	buf, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, err
	}
	// Drop partial leading line after tail seek so JSONL parsing stays clean.
	if nl := bytes.IndexByte(buf, '\n'); nl >= 0 && nl+1 < len(buf) {
		buf = buf[nl+1:]
	}
	return buf, nil
}

func findRecentJSONLFiles(root string, maxFiles int) []string {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}
	var all []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			all = append(all, path)
		}
		return nil
	})
	// YYYY/MM/DD/rollout-YYYY-MM-DD... sorts lexicographically oldest->newest; reverse for newest first.
	sort.Strings(all)
	slices.Reverse(all)
	if maxFiles > 0 && len(all) > maxFiles {
		all = all[:maxFiles]
	}
	return all
}

func parseTimestampedHistoryJSONL(raw []byte, now time.Time, idField string) (todayCount, totalCount, uniqueIDs int) {
	todayUTC := now.UTC().Format("2006-01-02")
	ids := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var obj map[string]any
		if json.Unmarshal(line, &obj) != nil {
			continue
		}
		totalCount++
		if ts, ok := parseFlexibleTime(obj["timestamp"]); ok {
			if ts.UTC().Format("2006-01-02") == todayUTC {
				todayCount++
			}
		}
		if idField != "" {
			if s, ok := obj[idField].(string); ok && strings.TrimSpace(s) != "" {
				ids[s] = true
			}
		}
	}
	return todayCount, totalCount, len(ids)
}

func parseFlexibleTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return time.Time{}, false
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
			if parsed, err := time.Parse(layout, s); err == nil {
				return parsed.UTC(), true
			}
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return epochToTime(n)
		}
	case float64:
		if t <= 0 {
			return time.Time{}, false
		}
		return epochToTime(int64(t))
	case int64:
		return epochToTime(t)
	case int:
		return epochToTime(int64(t))
	}
	return time.Time{}, false
}

func epochToTime(n int64) (time.Time, bool) {
	if n <= 0 {
		return time.Time{}, false
	}
	if n > 1e12 {
		return time.UnixMilli(n).UTC(), true
	}
	return time.Unix(n, 0).UTC(), true
}

func isValidEnvVarName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i, r := range name {
		if i == 0 && !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')) {
			return false
		}
		if !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func validEndpoint(raw string, allowMCP bool) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "http" || scheme == "https" {
		return strings.TrimSpace(u.Host) != ""
	}
	if allowMCP && (scheme == "mcp" || scheme == "stdio") {
		return strings.TrimSpace(u.Host) != "" || strings.TrimSpace(u.Path) != ""
	}
	return false
}

func formatStoreActivityNote(act StoreActivity) string {
	var parts []string
	if act.TurnCount > 0 {
		if act.TodayTurnCount > 0 {
			parts = append(parts, fmt.Sprintf("%d turns (%d today)", act.TurnCount, act.TodayTurnCount))
		} else {
			parts = append(parts, fmt.Sprintf("%d turns", act.TurnCount))
		}
	}
	if act.SummaryCount > 0 {
		parts = append(parts, fmt.Sprintf("%d summaries", act.SummaryCount))
	}
	if len(parts) == 0 {
		return ""
	}
	return "bright store: " + strings.Join(parts, ", ")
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

func joinSources(sources []string) string {
	if len(sources) == 0 {
		return "none"
	}
	return strings.Join(sources, "+")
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

func floatProp(rec Record, name string) float64 {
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

func int64Prop(rec Record, name string) int64 {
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

func firstPositiveInt64(rec Record, keys ...string) int64 {
	for _, k := range keys {
		if n := int64Prop(rec, k); n > 0 {
			return n
		}
	}
	return 0
}

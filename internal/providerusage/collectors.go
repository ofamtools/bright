package providerusage

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
)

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
	if v, ok := opts.EnvLookup("BRIGHT_NO_EXEC"); ok && domain.Truthy(v) {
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

		if raw, err := readFileCapped(filepath.Join(geminiDir, "google_accounts.json"), 64*1024); err == nil {
			var acc struct {
				Active string `json:"active"`
			}
			if json.Unmarshal(raw, &acc) == nil && strings.TrimSpace(acc.Active) != "" {
				spec.AccountLabel = strings.TrimSpace(acc.Active)
				localFound = true
			}
		}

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

		histPath := filepath.Join(geminiDir, "antigravity-cli", "history.jsonl")
		if raw, err := readFileCapped(histPath, opts.MaxBytesPerFile); err == nil && len(raw) > 0 {
			todayCount, recentCount, convCount := parseTimestampedHistoryJSONL(raw, opts.Now, "conversationId")
			if recentCount > 0 {
				localFound = true
				hasLocalActivity = true
				notes = append(notes, fmt.Sprintf("agy history: %d today, %d recent prompts (%d conversations)", todayCount, recentCount, convCount))
			}
		}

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

		if raw, err := readFileCapped(filepath.Join(claudeDir, "history.jsonl"), opts.MaxBytesPerFile); err == nil && len(raw) > 0 {
			todayCount, recentCount, _ := parseTimestampedHistoryJSONL(raw, opts.Now, "sessionId")
			if recentCount > 0 {
				localFound = true
				hasLocalActivity = true
				notes = append(notes, fmt.Sprintf("claude history: %d today, %d recent prompts", todayCount, recentCount))
			}
		}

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

func joinSources(sources []string) string {
	if len(sources) == 0 {
		return "none"
	}
	return strings.Join(sources, "+")
}

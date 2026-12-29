package providerusage

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// UnreportedPct marks a quota window that a provider does not report locally,
	// distinguishing "unavailable" from a genuine 0% utilization reading.
	UnreportedPct = -1

	enrichMaxSessionFiles = 12
	enrichMaxBytesPerFile = 512 * 1024
)

type enrichedMetrics struct {
	hasDaily, hasWeekly, hasSession bool
	turnsToday                      int
	sessionsCount                   int
	sessions24h                     int
	sessions7d                      int
	messagesCount                   int
	promptsToday                    int
	quotaBuckets                    []string
}

// CollectEnriched runs local read-only collection once for provider, merges Bright store
// activity, and returns both the canonical ProviderUsageSpec and the full typed property
// map persisted on provider_usage records.
func CollectEnriched(ctx context.Context, provider string, opts ProviderUsageCollectOptions, activity StoreActivity) (ProviderUsageSpec, map[string]any) {
	opts = normalizeOptions(opts)
	norm := NormalizeProvider(provider)

	var agyRaw []byte
	var agyOK bool
	collectOpts := opts
	if norm == ProviderGoogle && opts.ExecCommand != nil {
		origExec := opts.ExecCommand
		collectOpts.ExecCommand = func(c context.Context, name string, args ...string) ([]byte, error) {
			b, err := origExec(c, name, args...)
			if name == "agy" && err == nil && len(b) > 0 {
				agyRaw = b
				agyOK = true
			}
			return b, err
		}
	}

	spec := CollectProviderUsage(ctx, norm, collectOpts, activity)
	extra := enrichedMetrics{turnsToday: activity.TodayTurnCount}

	switch norm {
	case ProviderGoogle:
		enrichGoogle(spec, agyRaw, agyOK, opts, &extra)
	case ProviderAnthropic:
		enrichAnthropic(opts, &spec, &extra)
	case ProviderOpenAI:
		enrichOpenAI(opts, &extra)
	}

	props := spec.ToProps()
	if !extra.hasDaily {
		props["dailyUsedPct"] = UnreportedPct
		spec.DailyUsedPct = UnreportedPct
	}
	if !extra.hasWeekly {
		props["weeklyUsedPct"] = UnreportedPct
		spec.WeeklyUsedPct = UnreportedPct
	}
	if !extra.hasSession {
		props["sessionUsedPct"] = UnreportedPct
		spec.SessionUsedPct = UnreportedPct
	}
	props["turnsToday"] = extra.turnsToday
	props["sessionsCount"] = extra.sessionsCount
	props["sessions24h"] = extra.sessions24h
	props["sessions7d"] = extra.sessions7d
	props["messagesCount"] = extra.messagesCount
	props["promptsToday"] = extra.promptsToday
	props["quotaBuckets"] = strings.Join(extra.quotaBuckets, "\n")
	return spec, props
}

// FormatRefreshMessage builds a short, unclipped status-bar summary for usage.refresh.
func FormatRefreshMessage(specs []ProviderUsageSpec, warnings, exhausted []string) string {
	if len(specs) == 0 {
		return "No providers refreshed"
	}
	names := make([]string, 0, len(specs))
	for _, sp := range specs {
		names = append(names, shortProviderName(sp.Provider, sp.ID))
	}
	var base string
	if len(names) == 1 {
		base = fmt.Sprintf("Refreshed %s usage", names[0])
	} else {
		base = fmt.Sprintf("Refreshed %d providers (%s)", len(names), strings.Join(names, " · "))
	}
	switch {
	case len(exhausted) > 0:
		return fmt.Sprintf("%s · %d exhausted", base, len(exhausted))
	case len(warnings) > 0:
		return fmt.Sprintf("%s · %d warning", base, len(warnings))
	default:
		return base
	}
}

func shortProviderName(provider, fallbackID string) string {
	switch NormalizeProvider(provider) {
	case ProviderGoogle:
		return "Google"
	case ProviderAnthropic:
		return "Anthropic"
	case ProviderOpenAI:
		return "OpenAI"
	default:
		p := strings.TrimSpace(provider)
		if p == "" {
			return fallbackID
		}
		return strings.ToUpper(p[:1]) + p[1:]
	}
}

func normalizeOptions(opts ProviderUsageCollectOptions) ProviderUsageCollectOptions {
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
		opts.MaxSessionFiles = enrichMaxSessionFiles
	}
	if opts.MaxBytesPerFile <= 0 {
		opts.MaxBytesPerFile = enrichMaxBytesPerFile
	}
	if opts.EnvLookup == nil {
		opts.EnvLookup = os.LookupEnv
	}
	if v, ok := opts.EnvLookup("BRIGHT_NO_EXEC"); ok {
		low := strings.ToLower(strings.TrimSpace(v))
		if low == "1" || low == "true" || low == "yes" || low == "on" {
			opts.DisableExec = true
		}
	}
	return opts
}

func enrichGoogle(spec ProviderUsageSpec, agyRaw []byte, agyOK bool, opts ProviderUsageCollectOptions, extra *enrichedMetrics) {
	if agyOK {
		var parsed struct {
			Command struct {
				Data struct {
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
		if json.Unmarshal(agyRaw, &parsed) == nil && len(parsed.Command.Data.Groups) > 0 {
			chosenIdx := 0
			for i, g := range parsed.Command.Data.Groups {
				if strings.Contains(strings.ToLower(g.Name), "gemini") {
					chosenIdx = i
					break
				}
			}
			for gi, g := range parsed.Command.Data.Groups {
				gName := cmp.Or(strings.TrimSpace(g.Name), "Quota")
				for _, b := range g.Buckets {
					used, ok := bucketUsedPct(b.UsedPercent, b.RemainingFraction)
					if !ok {
						continue
					}
					w := strings.ToLower(strings.TrimSpace(b.Window))
					idLow := strings.ToLower(b.ID)
					if gi == chosenIdx {
						switch {
						case w == "weekly" || strings.Contains(idLow, "week"):
							extra.hasWeekly = true
						case w == "daily" || w == "24h" || strings.Contains(idLow, "day"):
							extra.hasDaily = true
						default:
							extra.hasSession = true
						}
					}
					winLabel := formatWindowLabel(w, b.Name)
					rem := math.Max(0, 100-used)
					line := fmt.Sprintf("%s · %s: %.1f%% used (%.1f%% left", gName, winLabel, used, rem)
					if cd := formatCountdown(b.ResetTime, opts.Now); cd != "" {
						line += ", resets " + cd
					}
					extra.quotaBuckets = append(extra.quotaBuckets, line+")")
				}
			}
		}
	} else if strings.Contains(spec.Source, "agy-cli") {
		extra.hasWeekly = true
		extra.hasSession = true
		if spec.DailyUsedPct > 0 {
			extra.hasDaily = true
		}
		cd := formatCountdown(spec.ResetAt, opts.Now)
		wLine := fmt.Sprintf("Gemini Models · Weekly: %.1f%% used (%.1f%% left)", spec.WeeklyUsedPct, math.Max(0, 100-spec.WeeklyUsedPct))
		sLine := fmt.Sprintf("Gemini Models · 5-Hour: %.1f%% used (%.1f%% left", spec.SessionUsedPct, math.Max(0, 100-spec.SessionUsedPct))
		if cd != "" {
			sLine += ", resets " + cd
		}
		extra.quotaBuckets = append(extra.quotaBuckets, wLine, sLine+")")
		if extra.hasDaily {
			extra.quotaBuckets = append(extra.quotaBuckets, fmt.Sprintf("Gemini Models · Daily: %.1f%% used (%.1f%% left)", spec.DailyUsedPct, math.Max(0, 100-spec.DailyUsedPct)))
		}
	}

	if opts.HomeDir == "" {
		return
	}
	geminiDir := filepath.Join(opts.HomeDir, ".gemini")
	if raw, err := readCapped(filepath.Join(geminiDir, "antigravity-cli", "history.jsonl"), opts.MaxBytesPerFile); err == nil && len(raw) > 0 {
		today, total, convs := scanHistoryJSONL(raw, opts.Now, "conversationId")
		extra.promptsToday = today
		extra.messagesCount = total
		extra.sessionsCount = convs
	}
	if raw, err := readCapped(filepath.Join(geminiDir, "antigravity-cli", "cache", "conversation_metadata.json"), 2*1024*1024); err == nil && len(raw) > 0 {
		var meta struct {
			Conversations map[string]struct {
				LastModifiedTime any `json:"last_modified_time"`
			} `json:"conversations"`
		}
		if json.Unmarshal(raw, &meta) == nil && len(meta.Conversations) > 0 {
			extra.sessionsCount = len(meta.Conversations)
			for _, c := range meta.Conversations {
				if ts, ok := parseAnyTime(c.LastModifiedTime); ok {
					age := opts.Now.Sub(ts)
					if age <= 24*time.Hour {
						extra.sessions24h++
					}
					if age <= 7*24*time.Hour {
						extra.sessions7d++
					}
				}
			}
		}
	}
}

func enrichAnthropic(opts ProviderUsageCollectOptions, spec *ProviderUsageSpec, extra *enrichedMetrics) {
	if opts.HomeDir == "" {
		return
	}
	claudeDir := filepath.Join(opts.HomeDir, ".claude")
	var quotaLines []string
	if raw, err := readCapped(filepath.Join(claudeDir, "cache", "usage.json"), 512*1024); err == nil && len(raw) > 0 {
		type usageWin struct {
			Utilization        *float64 `json:"utilization"`
			UtilizationPrecise *float64 `json:"utilization_precise"`
			ResetsAt           string   `json:"resets_at"`
		}
		var cache struct {
			FiveHour *usageWin `json:"five_hour"`
			SevenDay *usageWin `json:"seven_day"`
			Limits   []struct {
				Kind           string   `json:"kind"`
				Percent        *float64 `json:"percent"`
				PercentPrecise *float64 `json:"percent_precise"`
				ResetsAt       string   `json:"resets_at"`
				ScopeKey       string   `json:"scope_key"`
				Scope          *struct {
					Model *struct {
						DisplayName string `json:"display_name"`
					} `json:"model"`
					Surface string `json:"surface"`
				} `json:"scope"`
			} `json:"limits"`
		}
		if json.Unmarshal(raw, &cache) == nil {
			pickPct := func(p, fallback *float64) (float64, bool) {
				if fallback != nil {
					return math.Round(*fallback*10) / 10, true
				}
				if p != nil {
					return math.Round(*p*10) / 10, true
				}
				return 0, false
			}
			var earliestReset time.Time
			considerReset := func(ts string) {
				if parsed, ok := parseAnyTime(ts); ok && (earliestReset.IsZero() || parsed.Before(earliestReset)) {
					earliestReset = parsed
				}
			}
			gotQuota := false
			if cache.FiveHour != nil {
				if pct, ok := pickPct(cache.FiveHour.UtilizationPrecise, cache.FiveHour.Utilization); ok {
					spec.SessionUsedPct = pct
					extra.hasSession = true
					gotQuota = true
				}
				considerReset(cache.FiveHour.ResetsAt)
			}
			if cache.SevenDay != nil {
				if pct, ok := pickPct(cache.SevenDay.UtilizationPrecise, cache.SevenDay.Utilization); ok {
					spec.WeeklyUsedPct = pct
					extra.hasWeekly = true
					gotQuota = true
				}
				considerReset(cache.SevenDay.ResetsAt)
			}
			for _, lim := range cache.Limits {
				pct, ok := pickPct(lim.PercentPrecise, lim.Percent)
				if !ok {
					continue
				}
				considerReset(lim.ResetsAt)
				switch lim.Kind {
				case "five_hour":
					if !extra.hasSession {
						spec.SessionUsedPct = pct
						extra.hasSession = true
						gotQuota = true
					}
					quotaLines = append(quotaLines, fmt.Sprintf("session 5h: %.0f%%", pct))
				case "weekly_all":
					if !extra.hasWeekly {
						spec.WeeklyUsedPct = pct
						extra.hasWeekly = true
						gotQuota = true
					}
					quotaLines = append(quotaLines, fmt.Sprintf("weekly all: %.0f%%", pct))
				default:
					lbl := lim.Kind
					if lim.Scope != nil && lim.Scope.Model != nil && strings.TrimSpace(lim.Scope.Model.DisplayName) != "" {
						lbl = "weekly/" + strings.TrimSpace(lim.Scope.Model.DisplayName)
					} else if lim.Scope != nil && strings.TrimSpace(lim.Scope.Surface) != "" {
						lbl = "weekly/" + strings.TrimSpace(lim.Scope.Surface)
					} else if strings.TrimSpace(lim.ScopeKey) != "" {
						lbl = "weekly/" + strings.TrimSpace(lim.ScopeKey)
					}
					quotaLines = append(quotaLines, fmt.Sprintf("%s: %.0f%%", lbl, pct))
				}
			}
			if !earliestReset.IsZero() && spec.ResetAt == "" {
				spec.ResetAt = earliestReset.UTC().Format(time.RFC3339)
			}
			if gotQuota {
				if !strings.Contains(spec.Source, "usage-cache") {
					if spec.Source == "" {
						spec.Source = "claude-usage-cache"
					} else {
						spec.Source = "claude-usage-cache+" + spec.Source
					}
				}
				spec.Status = ComputeUsageStatus(spec.DailyUsedPct, spec.WeeklyUsedPct, spec.SessionUsedPct, true, spec.TokensUsed > 0 || spec.TurnCount > 0 || extra.messagesCount > 0)
			}
		}
	}
	if len(quotaLines) > 0 {
		extra.quotaBuckets = append(quotaLines, extra.quotaBuckets...)
	}
	if raw, err := readCapped(filepath.Join(claudeDir, "stats-cache.json"), 2*1024*1024); err == nil && len(raw) > 0 {
		var stats struct {
			TotalSessions int `json:"totalSessions"`
			TotalMessages int `json:"totalMessages"`
			DailyActivity []struct {
				Date         string `json:"date"`
				MessageCount int    `json:"messageCount"`
				SessionCount int    `json:"sessionCount"`
			} `json:"dailyActivity"`
			ModelUsage map[string]struct {
				InputTokens              int64   `json:"inputTokens"`
				OutputTokens             int64   `json:"outputTokens"`
				CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
				CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
				CostUSD                  float64 `json:"costUSD"`
			} `json:"modelUsage"`
		}
		if json.Unmarshal(raw, &stats) == nil {
			extra.sessionsCount = stats.TotalSessions
			extra.messagesCount = stats.TotalMessages
			todayStr := opts.Now.Format("2006-01-02")
			cutoff7d := opts.Now.Add(-7 * 24 * time.Hour).Format("2006-01-02")
			for _, d := range stats.DailyActivity {
				if d.Date == todayStr {
					extra.sessions24h = d.SessionCount
					extra.promptsToday = d.MessageCount
				}
				if d.Date >= cutoff7d && d.Date <= todayStr {
					extra.sessions7d += d.SessionCount
				}
			}
			type modelRow struct {
				name string
				tok  int64
				cost float64
			}
			rows := make([]modelRow, 0, len(stats.ModelUsage))
			for name, mu := range stats.ModelUsage {
				tok := mu.InputTokens + mu.OutputTokens + mu.CacheReadInputTokens + mu.CacheCreationInputTokens
				if tok > 0 || mu.CostUSD > 0 {
					rows = append(rows, modelRow{name: name, tok: tok, cost: mu.CostUSD})
				}
			}
			slices.SortFunc(rows, func(a, b modelRow) int {
				return cmp.Or(cmp.Compare(b.tok, a.tok), cmp.Compare(a.name, b.name))
			})
			for _, r := range rows {
				line := fmt.Sprintf("%s: %s tok", r.name, compactTokens(r.tok))
				if r.cost > 0 {
					line += fmt.Sprintf(" ($%.2f)", r.cost)
				}
				extra.quotaBuckets = append(extra.quotaBuckets, line)
			}
		}
	}
	if raw, err := readCapped(filepath.Join(claudeDir, "history.jsonl"), opts.MaxBytesPerFile); err == nil && len(raw) > 0 {
		today, total, sessions := scanHistoryJSONL(raw, opts.Now, "sessionId")
		if extra.promptsToday == 0 {
			extra.promptsToday = today
		}
		if extra.messagesCount == 0 {
			extra.messagesCount = total
		}
		if extra.sessionsCount == 0 {
			extra.sessionsCount = sessions
		}
	}
}

func enrichOpenAI(opts ProviderUsageCollectOptions, extra *enrichedMetrics) {
	if opts.HomeDir == "" {
		return
	}
	files := listRecentJSONL(filepath.Join(opts.HomeDir, ".codex", "sessions"), opts.MaxSessionFiles)
	todayStr := opts.Now.Format("2006-01-02")
	capturedQuota := false

	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		raw, err := readCapped(path, opts.MaxBytesPerFile)
		if err != nil || len(raw) == 0 {
			continue
		}
		extra.sessionsCount++
		age := opts.Now.Sub(info.ModTime().UTC())
		if age <= 24*time.Hour {
			extra.sessions24h++
		}
		if age <= 7*24*time.Hour {
			extra.sessions7d++
		}

		type rateWin struct {
			UsedPercent   float64 `json:"used_percent"`
			WindowMinutes int     `json:"window_minutes"`
			ResetsAt      any     `json:"resets_at"`
		}
		var filePrimary, fileSecondary *rateWin
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Bytes()
			if !bytes.Contains(line, []byte(`"token_count"`)) {
				continue
			}
			var ev struct {
				Timestamp string `json:"timestamp"`
				Payload   struct {
					Type       string `json:"type"`
					RateLimits *struct {
						Primary   *rateWin `json:"primary"`
						Secondary *rateWin `json:"secondary"`
					} `json:"rate_limits"`
				} `json:"payload"`
			}
			if json.Unmarshal(line, &ev) != nil || ev.Payload.Type != "token_count" {
				continue
			}
			extra.messagesCount++
			if ts, ok := parseAnyTime(ev.Timestamp); ok && ts.Format("2006-01-02") == todayStr {
				extra.promptsToday++
			}
			if rl := ev.Payload.RateLimits; rl != nil && (rl.Primary != nil || rl.Secondary != nil) {
				filePrimary, fileSecondary = rl.Primary, rl.Secondary
			}
		}
		if !capturedQuota && (filePrimary != nil || fileSecondary != nil) {
			capturedQuota = true
			for _, w := range []*rateWin{filePrimary, fileSecondary} {
				if w == nil {
					continue
				}
				pct := math.Round(math.Max(0, math.Min(100, w.UsedPercent))*10) / 10
				var label string
				switch {
				case w.WindowMinutes >= 7200:
					extra.hasWeekly, label = true, "Weekly (7d)"
				case w.WindowMinutes >= 1200:
					extra.hasDaily, label = true, "Daily (24h)"
				case w.WindowMinutes > 0:
					extra.hasSession, label = true, fmt.Sprintf("Session (%dh)", max(1, w.WindowMinutes/60))
				default:
					extra.hasDaily, label = true, "Daily"
				}
				line := fmt.Sprintf("Codex · %s: %.1f%% used (%.1f%% left", label, pct, math.Max(0, 100-pct))
				if ts, ok := parseAnyTime(w.ResetsAt); ok {
					if cd := formatCountdown(ts.Format(time.RFC3339), opts.Now); cd != "" {
						line += ", resets " + cd
					}
				}
				extra.quotaBuckets = append(extra.quotaBuckets, line+")")
			}
		}
	}
}

func bucketUsedPct(usedPtr, remPtr *float64) (float64, bool) {
	var v float64
	switch {
	case usedPtr != nil:
		v = *usedPtr
	case remPtr != nil:
		v = (1.0 - *remPtr) * 100.0
	default:
		return 0, false
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return math.Round(math.Max(0, math.Min(100, v))*10) / 10, true
}

func formatWindowLabel(window, name string) string {
	switch window {
	case "weekly":
		return "Weekly"
	case "5h":
		return "5-Hour"
	case "daily", "24h":
		return "Daily"
	default:
		if s := strings.TrimSpace(name); s != "" {
			return s
		}
		return cmp.Or(window, "Session")
	}
}

func formatCountdown(resetAt string, now time.Time) string {
	ts, ok := parseAnyTime(resetAt)
	if !ok {
		return ""
	}
	d := ts.Sub(now)
	if d <= 0 {
		return "now"
	}
	days := int(d / (24 * time.Hour))
	hours := int((d % (24 * time.Hour)) / time.Hour)
	mins := int((d % time.Hour) / time.Minute)
	switch {
	case days > 0:
		return fmt.Sprintf("in %dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("in %dh %dm", hours, mins)
	default:
		return fmt.Sprintf("in %dm", max(1, mins))
	}
}

func compactTokens(n int64) string {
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

func readCapped(path string, maxBytes int64) ([]byte, error) {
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
		maxBytes = enrichMaxBytesPerFile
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

func listRecentJSONL(root string, maxFiles int) []string {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}
	var all []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr == nil && !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			all = append(all, p)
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

func scanHistoryJSONL(raw []byte, now time.Time, idField string) (todayCount, totalCount, uniqueIDs int) {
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
		if ts, ok := parseAnyTime(obj["timestamp"]); ok && ts.Format("2006-01-02") == todayUTC {
			todayCount++
		}
		if idField != "" {
			if s, ok := obj[idField].(string); ok && strings.TrimSpace(s) != "" {
				ids[s] = true
			}
		}
	}
	return todayCount, totalCount, len(ids)
}

func parseAnyTime(v any) (time.Time, bool) {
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
			return unixToTime(n)
		}
	case float64:
		if t > 0 {
			return unixToTime(int64(t))
		}
	case int64:
		return unixToTime(t)
	case int:
		return unixToTime(int64(t))
	}
	return time.Time{}, false
}

func unixToTime(n int64) (time.Time, bool) {
	if n <= 0 {
		return time.Time{}, false
	}
	if n > 1e12 {
		return time.UnixMilli(n).UTC(), true
	}
	return time.Unix(n, 0).UTC(), true
}

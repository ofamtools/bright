package domain

import (
	"cmp"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	// UsageDashboardPageSetting shows the Provider Usage web dashboard page in navigation,
	// page picker, and page pins.
	UsageDashboardPageSetting = "ui.usage_dashboard_page"

	// UsageRefreshIntervalSetting configures how often the background daemon refreshes
	// cached provider_usage records in minutes (0 disables background auto-refresh).
	UsageRefreshIntervalSetting = "usage.refresh_interval_minutes"
)

// UsageCard is the pure value object rendered by the Provider Usage dashboard and inspector.
type UsageCard struct {
	Rec          Record
	ID, Title    string
	Provider     string
	Account      string
	Plan, Status string
	Source       string
	ResetAt      string
	CheckedAt    string
	Notes        string
	Buckets      string
	SessionPct   float64
	WeeklyPct    float64
	DailyPct     float64
	Tokens       int64
	Cost         float64
	Turns        int
	TurnsToday   int
	Summaries    int
	Sessions     int
	Sessions24h  int
	Sessions7d   int
	Messages     int
	PromptsToday int
}

// UsageKPIs summarizes all tracked provider_usage records for the dashboard metric strip.
type UsageKPIs struct {
	Total        int
	OKCount      int
	WarnCount    int
	ExhaustCount int
	UnknownCount int
	TotalTokens  int64
	TotalTurns   int
	TurnsToday   int
	TotalSumms   int
	LastChecked  time.Time
}

// ParseUsageCard projects a provider_usage record into a display-ready UsageCard.
func ParseUsageCard(rec Record) UsageCard {
	prov := strings.ToLower(strings.TrimSpace(rec.StringProp("provider")))
	if prov == "" {
		prov = strings.TrimPrefix(strings.ToLower(rec.ID), "usage-")
	}
	status := cmp.Or(strings.ToLower(strings.TrimSpace(rec.StringProp("status"))), "unknown")
	src := strings.TrimSpace(rec.StringProp("source"))
	uninit := src == "" || src == "uninitialized"
	readPct := func(key string) float64 {
		raw, ok := rec.Prop(key)
		if !ok || raw == nil {
			return -1
		}
		v := usageFloat(raw, -1)
		if v < 0 || (uninit && v == 0) {
			return -1
		}
		return v
	}
	return UsageCard{
		Rec: rec, ID: rec.ID,
		Title:    cmp.Or(strings.TrimSpace(rec.Title()), UsageProviderLabel(prov)),
		Provider: prov, Account: strings.TrimSpace(rec.StringProp("accountLabel")),
		Plan: strings.TrimSpace(rec.StringProp("plan")), Status: status, Source: src,
		ResetAt:    strings.TrimSpace(rec.StringProp("resetAt")),
		CheckedAt:  strings.TrimSpace(rec.StringProp("checkedAt")),
		Notes:      strings.TrimSpace(rec.StringProp("notes")),
		Buckets:    strings.TrimSpace(rec.StringProp("quotaBuckets")),
		SessionPct: readPct("sessionUsedPct"), WeeklyPct: readPct("weeklyUsedPct"), DailyPct: readPct("dailyUsedPct"),
		Tokens: usageInt64(rec.Props["tokensUsed"]), Cost: usageFloat(rec.Props["costUsd"], 0),
		Turns: rec.IntProp("turnCount"), TurnsToday: rec.IntProp("turnsToday"), Summaries: rec.IntProp("summaryCount"),
		Sessions: rec.IntProp("sessionsCount"), Sessions24h: rec.IntProp("sessions24h"), Sessions7d: rec.IntProp("sessions7d"),
		Messages: rec.IntProp("messagesCount"), PromptsToday: rec.IntProp("promptsToday"),
	}
}

// ComputeUsageKPIs aggregates totals, status counts, and latest sync timestamp across cards.
func ComputeUsageKPIs(cards []UsageCard) UsageKPIs {
	k := UsageKPIs{Total: len(cards)}
	for _, c := range cards {
		k.TotalTokens += max(0, c.Tokens)
		k.TotalTurns += max(0, c.Turns)
		k.TurnsToday += max(0, c.TurnsToday)
		k.TotalSumms += max(0, c.Summaries)
		switch c.Status {
		case "ok":
			k.OKCount++
		case "warning":
			k.WarnCount++
		case "exhausted":
			k.ExhaustCount++
		default:
			k.UnknownCount++
		}
		if ts, ok := ParseUsageTime(c.CheckedAt); ok && ts.After(k.LastChecked) {
			k.LastChecked = ts
		}
	}
	return k
}

// UsageProviderRank returns the canonical display order (Google, Anthropic, OpenAI, others).
func UsageProviderRank(p string) int {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "google":
		return 0
	case "anthropic":
		return 1
	case "openai":
		return 2
	default:
		return 3
	}
}

// UsageProviderLabel returns a readable default title for a provider key.
func UsageProviderLabel(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "google":
		return "Google · Gemini / Antigravity"
	case "anthropic":
		return "Anthropic · Claude"
	case "openai":
		return "OpenAI · Codex"
	default:
		if p == "" {
			return "Provider"
		}
		return strings.ToUpper(p[:1]) + p[1:]
	}
}

// MaxQuotaPct returns the highest reported quota percentage on c, or -1 if none reported.
func (c UsageCard) MaxQuotaPct() float64 {
	return math.Max(c.SessionPct, math.Max(c.WeeklyPct, c.DailyPct))
}

func FormatUsageTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	default:
		return strconv.FormatInt(max(0, n), 10)
	}
}

func FormatUsageCommas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func FormatUsagePct(v float64) string {
	if v < 0 {
		return "—"
	}
	if math.Abs(v-math.Round(v)) < 0.05 {
		return fmt.Sprintf("%.0f%%", math.Round(v))
	}
	return fmt.Sprintf("%.1f%%", v)
}

func FormatUsageCost(v float64) string {
	if v <= 0 {
		return "—"
	}
	return fmt.Sprintf("$%.2f", v)
}

func FormatUsageReset(resetAt string, now time.Time) string {
	ts, ok := ParseUsageTime(resetAt)
	if !ok {
		return "—"
	}
	d := ts.Sub(now)
	if d <= 0 {
		return "now"
	}
	days, hours, mins := int(d/(24*time.Hour)), int((d%(24*time.Hour))/time.Hour), int((d%time.Hour)/time.Minute)
	switch {
	case days > 0:
		return fmt.Sprintf("in %dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("in %dh %dm", hours, mins)
	default:
		return fmt.Sprintf("in %dm", max(1, mins))
	}
}

func FormatUsageAge(tsStr string, now time.Time) string {
	ts, ok := ParseUsageTime(tsStr)
	if !ok {
		return "never"
	}
	return FormatUsageAgeTime(ts, now)
}

func FormatUsageAgeTime(ts, now time.Time) string {
	if ts.IsZero() {
		return "never"
	}
	d := max(0, now.Sub(ts))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	}
}

func FormatUsageAbsTime(tsStr string) string {
	ts, ok := ParseUsageTime(tsStr)
	if !ok {
		return "—"
	}
	return ts.Local().Format("2006-01-02 15:04")
}

func ParseUsageTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func usageFloat(v any, fallback float64) float64 {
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
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f
		}
	}
	return fallback
}

func usageInt64(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return n
		}
	}
	return 0
}

// UsageInspectorRow is a pure display row for the Provider Usage inspector panel.
type UsageInspectorRow struct {
	Section bool
	Bar     bool
	Label   string
	Value   string
	Tone    string
	Pct     float64
}

// BuildUsageInspectorRows projects a UsageCard into structured, zero-truncation inspector rows.
func BuildUsageInspectorRows(it UsageCard, now time.Time) []UsageInspectorRow {
	var rows []UsageInspectorRow
	addKV := func(k, v, tone string) {
		rows = append(rows, UsageInspectorRow{Label: k, Value: cmp.Or(v, "—"), Tone: tone})
	}
	addSec := func(t string) { rows = append(rows, UsageInspectorRow{Section: true, Label: t, Tone: "cyan"}) }

	addKV("Provider", cmp.Or(it.Provider, "custom"), "text")
	addKV("Plan", it.Plan, "violet")
	addKV("Account", it.Account, "text")

	addSec("QUOTA & LIMITS")
	for _, b := range [3]struct {
		lbl string
		pct float64
	}{{"Session 5h", it.SessionPct}, {"Weekly  7d", it.WeeklyPct}, {"Daily  24h", it.DailyPct}} {
		right := "— (not reported)"
		if b.pct >= 0 {
			right = FormatUsagePct(b.pct) + " used"
		}
		rows = append(rows, UsageInspectorRow{Bar: true, Label: b.lbl, Value: right, Pct: b.pct})
	}
	resetDisp := "—"
	if it.ResetAt != "" {
		resetDisp = fmt.Sprintf("%s (%s)", FormatUsageAbsTime(it.ResetAt), FormatUsageReset(it.ResetAt, now))
	}
	addKV("Next Reset", resetDisp, "dim")
	for _, raw := range strings.Split(it.Buckets, "\n") {
		if raw = strings.TrimSpace(raw); raw != "" {
			rows = append(rows, UsageInspectorRow{Value: "• " + raw, Tone: "text"})
		}
	}

	addSec("TOKENS & ACTIVITY")
	addKV("Tokens", fmt.Sprintf("%s (%s exact)", FormatUsageTokens(it.Tokens), FormatUsageCommas(it.Tokens)), "cyan")
	addKV("Cost USD", FormatUsageCost(it.Cost), "amber")
	addKV("Mabuchii Turns", fmt.Sprintf("%s total · %s today · %d summaries", FormatUsageCommas(int64(it.Turns)), FormatUsageCommas(int64(it.TurnsToday)), it.Summaries), "text")
	if it.Sessions > 0 || it.Sessions24h > 0 || it.Sessions7d > 0 {
		addKV("Sessions", fmt.Sprintf("%s total · %d (24h) · %d (7d)", FormatUsageCommas(int64(it.Sessions)), it.Sessions24h, it.Sessions7d), "text")
	}
	if it.Messages > 0 || it.PromptsToday > 0 {
		addKV("Prompts/Msgs", fmt.Sprintf("%s total · %s today", FormatUsageCommas(int64(it.Messages)), FormatUsageCommas(int64(it.PromptsToday))), "text")
	}

	addSec("SOURCE & SYNC")
	addKV("Source", cmp.Or(it.Source, "uninitialized"), "dim")
	checkedDisp := "never"
	if it.CheckedAt != "" {
		checkedDisp = fmt.Sprintf("%s (%s)", FormatUsageAbsTime(it.CheckedAt), FormatUsageAge(it.CheckedAt, now))
	}
	addKV("Last Checked", checkedDisp, "dim")
	if it.Notes != "" {
		rows = append(rows, UsageInspectorRow{Value: "Notes:", Tone: "muted"})
		for _, part := range strings.Split(it.Notes, "; ") {
			if part = strings.TrimSpace(part); part != "" {
				rows = append(rows, UsageInspectorRow{Value: "• " + part, Tone: "dim"})
			}
		}
	}
	return rows
}

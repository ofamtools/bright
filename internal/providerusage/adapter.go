// Package providerusage adapts Mabuchii domain.Record values onto ofam.dev/o-agentkit/providerusage.
package providerusage

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	opu "ofam.dev/o-agentkit/providerusage"
)

const (
	ProviderGoogle                = opu.ProviderGoogle
	ProviderAnthropic             = opu.ProviderAnthropic
	ProviderOpenAI                = opu.ProviderOpenAI
	UsageStatusOK                 = opu.UsageStatusOK
	UsageStatusWarning            = opu.UsageStatusWarning
	UsageStatusExhausted          = opu.UsageStatusExhausted
	UsageStatusUnknown            = opu.UsageStatusUnknown
	IntegrationStatusConfigured   = opu.IntegrationStatusConfigured
	IntegrationStatusDisconnected = opu.IntegrationStatusDisconnected
	IntegrationStatusError        = opu.IntegrationStatusError
	IntegrationStatusDisabled     = opu.IntegrationStatusDisabled
	UnreportedPct                 = opu.UnreportedPct
)

type (
	ProviderUsageSpec           = opu.ProviderUsageSpec
	IntegrationSpec             = opu.IntegrationSpec
	IntegrationCheckResult      = opu.IntegrationCheckResult
	StoreActivity               = opu.StoreActivity
	ProviderUsageCollectOptions = opu.ProviderUsageCollectOptions
)

func KnownProviders() []string                          { return opu.KnownProviders() }
func IsKnownProvider(raw string) bool                   { return opu.IsKnownProvider(raw) }
func NormalizeProvider(raw string) string               { return opu.NormalizeProvider(raw) }
func ParseEnabledProviders(raw string) []string         { return opu.ParseEnabledProviders(raw) }
func ProviderDisplayTitle(provider string) string       { return opu.ProviderDisplayTitle(provider) }
func ProviderRecordID(provider string) string           { return opu.ProviderRecordID(provider) }
func SortProviderUsages(specs []ProviderUsageSpec)      { opu.SortProviderUsages(specs) }
func FormatUsageSummaryLine(s ProviderUsageSpec) string { return opu.FormatUsageSummaryLine(s) }
func ComputeUsageStatus(dailyPct, weeklyPct, sessionPct float64, hasQuota, hasActivity bool) string {
	return opu.ComputeUsageStatus(dailyPct, weeklyPct, sessionPct, hasQuota, hasActivity)
}
func CollectProviderUsage(ctx context.Context, provider string, opts ProviderUsageCollectOptions, activity StoreActivity) ProviderUsageSpec {
	return opu.CollectProviderUsage(ctx, provider, opts, activity)
}
func CollectEnriched(ctx context.Context, provider string, opts ProviderUsageCollectOptions, activity StoreActivity) (ProviderUsageSpec, map[string]any) {
	return opu.CollectEnriched(ctx, provider, opts, activity)
}
func FormatRefreshMessage(specs []ProviderUsageSpec, warnings, exhausted []string) string {
	return opu.FormatRefreshMessage(specs, warnings, exhausted)
}
func CheckIntegration(spec IntegrationSpec, opts ProviderUsageCollectOptions) IntegrationCheckResult {
	return opu.CheckIntegration(spec, opts)
}

func toActivityRecord(r domain.Record) opu.ActivityRecord {
	return opu.ActivityRecord{
		ID: r.ID, Kind: r.Kind, Title: r.Title(), Body: r.StringProp("body"),
		Props: r.Props, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func ParseProviderUsage(rec domain.Record) ProviderUsageSpec {
	return opu.ParseProviderUsage(toActivityRecord(rec))
}
func ParseIntegration(rec domain.Record) IntegrationSpec {
	return opu.ParseIntegration(toActivityRecord(rec))
}
func AggregateStoreActivity(turns, summaries []domain.Record, now time.Time) map[string]StoreActivity {
	ot := make([]opu.ActivityRecord, len(turns))
	for i, r := range turns {
		ot[i] = toActivityRecord(r)
	}
	os := make([]opu.ActivityRecord, len(summaries))
	for i, r := range summaries {
		os[i] = toActivityRecord(r)
	}
	return opu.AggregateStoreActivity(ot, os, now)
}

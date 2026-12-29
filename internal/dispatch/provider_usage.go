package dispatch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/providerusage"
)

type usageCollectOptsKey struct{}

// WithUsageCollectOptions attaches injectable local collector options (HomeDir, Now,
// DisableExec, ExecCommand, EnvLookup) to ctx for deterministic testing.
func WithUsageCollectOptions(ctx context.Context, opts providerusage.ProviderUsageCollectOptions) context.Context {
	return context.WithValue(ctx, usageCollectOptsKey{}, opts)
}

func usageCollectOptionsFromContext(ctx context.Context, homeOverride string) providerusage.ProviderUsageCollectOptions {
	var opts providerusage.ProviderUsageCollectOptions
	if ctx != nil {
		if injected, ok := ctx.Value(usageCollectOptsKey{}).(providerusage.ProviderUsageCollectOptions); ok {
			opts = injected
		}
	}
	if strings.TrimSpace(homeOverride) != "" {
		opts.HomeDir = strings.TrimSpace(homeOverride)
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	}
	return opts
}

func (d *Dispatcher) dispatchProviderUsageAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "usage.refresh":
		return d.handleUsageRefresh(ctx, args)
	case "usage.summary":
		return d.handleUsageSummary(ctx, args)
	case "integration.check":
		return d.handleIntegrationCheck(ctx, args)
	default:
		return Result{}, fmt.Errorf("unknown provider usage action %q", actionID)
	}
}

func (d *Dispatcher) enabledUsageProviders(ctx context.Context) []string {
	if d.store == nil {
		return providerusage.KnownProviders()
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "usage.providers_enabled"})
	if err != nil {
		return providerusage.KnownProviders()
	}
	return providerusage.ParseEnabledProviders(rec.StringProp("value"))
}

func (d *Dispatcher) handleUsageRefresh(ctx context.Context, args map[string]any) (Result, error) {
	opts := usageCollectOptionsFromContext(ctx, strArg(args, "homeDir"))
	providerArg := strings.TrimSpace(strArg(args, "provider"))
	var targets []string
	if providerArg != "" {
		norm := providerusage.NormalizeProvider(providerArg)
		if !providerusage.IsKnownProvider(norm) {
			return Result{}, fmt.Errorf("unsupported provider %q (expected google, anthropic, or openai)", providerArg)
		}
		targets = []string{norm}
	} else {
		targets = d.enabledUsageProviders(ctx)
	}

	turns, _ := d.store.List(ctx, domain.Query{Kind: "turn", Limit: 5000})
	summaries, _ := d.store.List(ctx, domain.Query{Kind: "summary_report", Limit: 2000})
	activities := providerusage.AggregateStoreActivity(turns, summaries, opts.Now)

	specs := make([]providerusage.ProviderUsageSpec, 0, len(targets))
	records := make([]domain.Record, 0, len(targets))
	var warnings []string
	var exhausted []string

	for _, prov := range targets {
		collected, props := providerusage.CollectEnriched(ctx, prov, opts, activities[prov])
		recID := providerusage.ProviderRecordID(prov)

		// Preserve existing user-edited accountLabel/plan/title if collector returned empty.
		if existing, err := d.store.Get(ctx, domain.Ref{Kind: "provider_usage", ID: recID}); err == nil {
			if collected.AccountLabel == "" {
				if acc := strings.TrimSpace(existing.StringProp("accountLabel")); acc != "" {
					collected.AccountLabel = acc
					props["accountLabel"] = acc
				}
			}
			if collected.Plan == "" {
				if pl := strings.TrimSpace(existing.StringProp("plan")); pl != "" {
					collected.Plan = pl
					props["plan"] = pl
				}
			}
			if existingTitle := strings.TrimSpace(existing.StringProp("title")); existingTitle != "" {
				collected.Title = existingTitle
				props["title"] = existingTitle
			}
		}

		saved, err := d.store.Upsert(ctx, "provider_usage", recID, props)
		if err != nil {
			return Result{}, err
		}
		specs = append(specs, collected)
		records = append(records, saved)
		switch collected.Status {
		case providerusage.UsageStatusWarning:
			warnings = append(warnings, collected.Provider)
		case providerusage.UsageStatusExhausted:
			exhausted = append(exhausted, collected.Provider)
		}
	}

	providerusage.SortProviderUsages(specs)
	lines := make([]string, 0, len(specs))
	for _, sp := range specs {
		lines = append(lines, providerusage.FormatUsageSummaryLine(sp))
	}
	msg := providerusage.FormatRefreshMessage(specs, warnings, exhausted)
	return Result{
		ActionID: "usage.refresh",
		Message:  msg,
		Done: map[string]any{
			"providers":   specs,
			"records":     records,
			"warnings":    warnings,
			"exhausted":   exhausted,
			"summaryText": strings.Join(lines, "\n"),
			"checkedAt":   opts.Now.UTC().Format(time.RFC3339),
		},
	}, nil
}

func (d *Dispatcher) handleUsageSummary(ctx context.Context, args map[string]any) (Result, error) {
	if boolArg(args, "refresh", false) {
		if _, err := d.handleUsageRefresh(ctx, args); err != nil {
			return Result{}, err
		}
	}

	filterProv := ""
	if raw := strings.TrimSpace(strArg(args, "provider")); raw != "" {
		norm := providerusage.NormalizeProvider(raw)
		if !providerusage.IsKnownProvider(norm) {
			return Result{}, fmt.Errorf("unsupported provider %q (expected google, anthropic, or openai)", raw)
		}
		filterProv = norm
	}

	recs, err := d.store.List(ctx, domain.Query{Kind: "provider_usage"})
	if err != nil {
		return Result{}, err
	}

	var specs []providerusage.ProviderUsageSpec
	var warnings []providerusage.ProviderUsageSpec
	var exhausted []providerusage.ProviderUsageSpec
	var totalTokens int64
	var totalCost float64

	for _, rec := range recs {
		sp := providerusage.ParseProviderUsage(rec)
		if filterProv != "" && providerusage.NormalizeProvider(sp.Provider) != filterProv {
			continue
		}
		specs = append(specs, sp)
		totalTokens += sp.TokensUsed
		totalCost += sp.CostUSD
		switch sp.Status {
		case providerusage.UsageStatusWarning:
			warnings = append(warnings, sp)
		case providerusage.UsageStatusExhausted:
			exhausted = append(exhausted, sp)
		}
	}

	providerusage.SortProviderUsages(specs)
	providerusage.SortProviderUsages(warnings)
	providerusage.SortProviderUsages(exhausted)

	lines := make([]string, 0, len(specs))
	for _, sp := range specs {
		lines = append(lines, providerusage.FormatUsageSummaryLine(sp))
	}

	msg := strings.Join(lines, " · ")
	if msg == "" {
		msg = "No provider_usage records found"
	} else if len(exhausted) > 0 {
		msg = fmt.Sprintf("EXHAUSTED (%d) · %s", len(exhausted), msg)
	} else if len(warnings) > 0 {
		msg = fmt.Sprintf("WARNING (%d) · %s", len(warnings), msg)
	}

	return Result{
		ActionID: "usage.summary",
		Message:  msg,
		Data: map[string]any{
			"providers":   specs,
			"warnings":    warnings,
			"exhausted":   exhausted,
			"totalTokens": totalTokens,
			"totalCost":   totalCost,
			"summaryText": strings.Join(lines, "\n"),
		},
	}, nil
}

func (d *Dispatcher) handleIntegrationCheck(ctx context.Context, args map[string]any) (Result, error) {
	opts := usageCollectOptionsFromContext(ctx, "")
	idArg := strings.TrimSpace(strArg(args, "id"))
	provArg := strings.ToLower(strings.TrimSpace(strArg(args, "provider")))

	var targets []domain.Record
	if idArg != "" {
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "integration", ID: idArg})
		if err != nil {
			return Result{}, err
		}
		targets = []domain.Record{rec}
	} else {
		recs, err := d.store.List(ctx, domain.Query{Kind: "integration"})
		if err != nil {
			return Result{}, err
		}
		for _, rec := range recs {
			if provArg != "" && strings.ToLower(strings.TrimSpace(rec.StringProp("provider"))) != provArg {
				continue
			}
			targets = append(targets, rec)
		}
	}

	results := make([]providerusage.IntegrationCheckResult, 0, len(targets))
	configured, disconnected, errored, disabled := 0, 0, 0, 0

	for _, rec := range targets {
		spec := providerusage.ParseIntegration(rec)
		chk := providerusage.CheckIntegration(spec, opts)

		if _, err := d.store.Patch(ctx, rec.Ref(), map[string]any{
			"status":     chk.Status,
			"lastSyncAt": chk.CheckedAt,
		}); err != nil {
			return Result{}, err
		}

		results = append(results, chk)
		switch chk.Status {
		case providerusage.IntegrationStatusConfigured:
			configured++
		case providerusage.IntegrationStatusDisconnected:
			disconnected++
		case providerusage.IntegrationStatusError:
			errored++
		default:
			disabled++
		}
	}

	msg := fmt.Sprintf("Checked %d integration(s): %d configured, %d disconnected, %d error, %d disabled",
		len(results), configured, disconnected, errored, disabled)

	return Result{
		ActionID: "integration.check",
		Message:  msg,
		Data: map[string]any{
			"results":      results,
			"configured":   configured,
			"disconnected": disconnected,
			"errors":       errored,
			"disabled":     disabled,
			"checkedAt":    opts.Now.UTC().Format(time.RFC3339),
		},
	}, nil
}

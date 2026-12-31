package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/housekeeping"
)

func (d *Dispatcher) dispatchHousekeeping(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "housekeeping.scan":
		report, err := housekeeping.Scan(ctx, d.store, d.mux)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  formatHousekeepingScanMessage(report),
			Data:     report,
		}, nil

	case "housekeeping.fix":
		opts := housekeeping.FixOptions{
			Checks:   parseHousekeepingChecks(args["checks"]),
			All:      boolArg(args, "all", false),
			SafeOnly: boolArg(args, "safeOnly", false),
			DryRun:   boolArg(args, "dryRun", false),
		}
		res, err := housekeeping.Fix(ctx, d.store, d.mux, opts)
		if err != nil {
			return Result{}, err
		}
		msg := fmt.Sprintf("Housekeeping cleaned %d item(s) across %d check(s)", res.TotalFixed, res.ChecksRun)
		if res.DryRun {
			msg = fmt.Sprintf("Housekeeping dry run: would clean %d item(s) across %d check(s)", res.TotalFixed, res.ChecksRun)
		}
		return Result{
			ActionID: actionID,
			Message:  msg,
			Done:     res,
			Data:     res,
		}, nil

	default:
		return Result{}, fmt.Errorf("unknown housekeeping action %q", actionID)
	}
}

func formatHousekeepingScanMessage(report housekeeping.Report) string {
	if report.TotalItems == 0 || len(report.Findings) == 0 {
		return "Housekeeping: store is clean (0 inconsistencies)"
	}
	parts := make([]string, 0, len(report.Findings))
	for _, f := range report.Findings {
		parts = append(parts, fmt.Sprintf("%s (%d)", f.Title, f.Count))
	}
	return fmt.Sprintf("Housekeeping found %d inconsistency item(s) across %d category(s): %s",
		report.TotalItems, len(report.Findings), strings.Join(parts, "; "))
}

func parseHousekeepingChecks(raw any) []string {
	if raw == nil {
		return nil
	}
	var out []string
	add := func(s string) {
		for _, tok := range strings.Split(s, ",") {
			if t := strings.TrimSpace(tok); t != "" {
				out = append(out, t)
			}
		}
	}
	switch v := raw.(type) {
	case []string:
		for _, item := range v {
			add(item)
		}
	case []any:
		for _, item := range v {
			if item != nil {
				add(domain.FormatValue(item))
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			var arr []string
			if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
				for _, item := range arr {
					add(item)
				}
				return out
			}
		}
		add(trimmed)
	default:
		add(domain.FormatValue(v))
	}
	return out
}

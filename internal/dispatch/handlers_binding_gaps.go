package dispatch

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

func (d *Dispatcher) dispatchBindingGaps(ctx context.Context, _ string, _ map[string]any) (Result, error) {
	var saved []domain.Record
	if d.store != nil {
		var err error
		saved, err = d.store.List(ctx, domain.Query{Kind: "binding"})
		if err != nil {
			return Result{}, err
		}
	}
	res := keymap.NewResolver(d.catalog, saved)
	report := keymap.AnalyzeGaps(res.AllBindings())

	var sb strings.Builder
	fmt.Fprintf(&sb, "Open normal-mode keys (the gap): lower=[%s] upper=[%s] symbols=[%s] ctrl=[%s] fn=[%s]",
		strings.Join(report.OpenLower, " "),
		strings.Join(report.OpenUpper, " "),
		strings.Join(report.OpenSymbols, " "),
		strings.Join(report.OpenCtrl, " "),
		strings.Join(report.OpenFunction, " "),
	)
	if len(report.MinorOnlyLower) > 0 || len(report.MinorOnlyUpper) > 0 {
		fmt.Fprintf(&sb, " · minor-only: lower=[%s] upper=[%s]",
			strings.Join(report.MinorOnlyLower, " "),
			strings.Join(report.MinorOnlyUpper, " "),
		)
	}
	if len(report.MinorEncroachments) > 0 {
		fmt.Fprintf(&sb, " · minor encroachments=%d", len(report.MinorEncroachments))
	}
	if len(report.PrefixOcclusions) > 0 {
		fmt.Fprintf(&sb, " · prefix occlusions=%d", len(report.PrefixOcclusions))
	}
	return Result{
		ActionID: "binding.gaps",
		Message:  sb.String(),
		Data:     report,
	}, nil
}

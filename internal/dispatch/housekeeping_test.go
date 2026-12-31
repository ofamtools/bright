package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/housekeeping"
	"ofam.dev/mabuchii/internal/store"
)

func TestDispatchHousekeepingScanAndFix(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	d := New(st, catalog.NewDefault(), nil, nil)

	// Clean store reports 0 inconsistencies.
	cleanRes, err := d.Execute(ctx, "housekeeping.scan", nil)
	if err != nil {
		t.Fatalf("housekeeping.scan on clean store: %v", err)
	}
	if !strings.Contains(cleanRes.Message, "0 inconsistencies") {
		t.Errorf("clean scan message = %q, want '0 inconsistencies'", cleanRes.Message)
	}

	// Seed an ended pane with an unread turn, an auto page, and a requested page.
	if _, err := st.Create(ctx, "pane", "p-done", map[string]any{"title": "Finished Worker", "archived": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "t-1", map[string]any{"title": "Old output", "paneId": "p-done", "unread": true, "status": "done"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "page.create", map[string]any{
		"title":  "v0.3.410 went out with minor issues",
		"slug":   "release-report-v0-3-410",
		"paneId": "p-done",
		"origin": "auto",
		"body":   "Automated report",
	}); err != nil {
		t.Fatalf("page.create auto: %v", err)
	}
	if _, err := d.Execute(ctx, "page.create", map[string]any{
		"title":  "Owner Audit Plan",
		"slug":   "owner-audit-plan",
		"paneId": "p-done",
		"origin": "requested",
		"body":   "Owner requested report",
	}); err != nil {
		t.Fatalf("page.create requested: %v", err)
	}

	// Scan is read-only and returns structured housekeeping.Report.
	scanRes, err := d.Execute(ctx, "housekeeping.scan", nil)
	if err != nil {
		t.Fatalf("housekeeping.scan: %v", err)
	}
	report, ok := scanRes.Data.(housekeeping.Report)
	if !ok {
		t.Fatalf("scan Data type = %T, want housekeeping.Report", scanRes.Data)
	}
	if report.TotalItems != 3 || report.CountOf(housekeeping.CheckUnreadEndedPaneTurns) != 1 ||
		report.CountOf(housekeeping.CheckAutoEndedPanePages) != 1 ||
		report.CountOf(housekeeping.CheckUnreadRequestedEndedPanePages) != 1 {
		t.Fatalf("unexpected scan report: %+v", report)
	}

	// Fix via CSV checks cleans only selected categories.
	fixRes, err := d.Execute(ctx, "housekeeping.fix", map[string]any{
		"checks": housekeeping.CheckUnreadEndedPaneTurns + "," + housekeeping.CheckAutoEndedPanePages,
	})
	if err != nil {
		t.Fatalf("housekeeping.fix: %v", err)
	}
	out, ok := fixRes.Data.(housekeeping.FixResult)
	if !ok || out.TotalFixed != 2 || out.ChecksRun != 2 {
		t.Fatalf("unexpected fix result: %#v", fixRes.Data)
	}

	// Verify auto page was archived while requested page remained active & unread.
	autoPage, err := st.Get(ctx, domain.Ref{Kind: "page", ID: "release-report-v0-3-410"})
	if err != nil || !autoPage.BoolProp("archived") || autoPage.BoolProp("unread") {
		t.Errorf("auto page not archived+read: rec=%+v err=%v", autoPage, err)
	}
	reqPage, err := st.Get(ctx, domain.Ref{Kind: "page", ID: "owner-audit-plan"})
	if err != nil || reqPage.BoolProp("archived") || !reqPage.BoolProp("unread") {
		t.Errorf("requested page should remain active+unread: rec=%+v err=%v", reqPage, err)
	}
}

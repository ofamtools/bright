package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSideTabRecordResolvesBuiltinPageRecordsAndAbout(t *testing.T) {
	u := newSideTabsUI(t, 180, 42)
	u.a.ui.inspectorOpen = true
	u.a.switchPage(pageDashboard)
	u.screen()

	// 1. Focus left rail on built-in "tasks" without a persisted page:tasks record.
	// Inspector must show the rail row's built-in page metadata & minor mode, never stale stage About.
	u.press("g", "\\")
	u.a.sideTabs.GoTo("tasks")
	if _, ok := u.a.sideTabRecord(); ok {
		t.Fatal("expected no persisted record for tasks before creating page:tasks")
	}
	sf := u.a.sideTabsFacts()
	if sf["tabsKind"] != "builtin" || sf["tabsTarget"] != "tasks" || sf["tabsMinorMode"] != "minor.page.tasks" {
		t.Fatalf("unexpected sideTabsFacts for tasks: %+v", sf)
	}
	about := u.a.focusedAbout()
	if about == nil || !strings.Contains(about.Title, "Tasks") {
		t.Fatalf("focusedAbout on tasks rail row = %+v, want Tasks about", about)
	}
	hasMinorModeFact := false
	for _, kv := range about.Facts {
		if kv[0] == "Mode" && strings.Contains(kv[1], "minor.page.tasks") {
			hasMinorModeFact = true
		}
	}
	if !hasMinorModeFact {
		t.Fatalf("expected Mode fact with minor.page.tasks in %+v", about.Facts)
	}
	scr := u.screen()
	if strings.Contains(scr, "This row has no record") {
		t.Fatalf("Inspector should render built-in page About instead of empty placeholder:\n%s", scr)
	}

	// 2. When first-class `page` records exist matching built-in page ID or slug,
	// sideTabRecord resolves them directly and Inspector renders the real `page` record.
	u.add("page", "dashboard", map[string]any{
		"title":   "Dashboard Home Spec",
		"summary": "Live dashboard layout spec",
	})
	u.add("page", "panes-guide", map[string]any{
		"title":   "Panes Page Spec",
		"slug":    "by_pane",
		"summary": "Built-in Panes metadata",
	})
	u.a.refreshCacheIfNeeded()

	u.a.sideTabs.GoTo("dashboard")
	rec, ok := u.a.sideTabRecord()
	if !ok || rec.Kind != "page" || rec.ID != "dashboard" {
		t.Fatalf("sideTabRecord(dashboard) = (%s, %v), want page:dashboard", rec.Ref(), ok)
	}
	scr = u.screen()
	for _, want := range []string{"list of pages › page", "Dashboard Home Spec", "minor.page.dashboard"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("Inspector for dashboard page record missing %q:\n%s", want, scr)
		}
	}

	u.a.sideTabs.GoTo("by_pane")
	rec, ok = u.a.sideTabRecord()
	if !ok || rec.Kind != "page" || rec.ID != "panes-guide" {
		t.Fatalf("sideTabRecord(by_pane) = (%s, %v), want page:panes-guide by slug", rec.Ref(), ok)
	}
	scr = u.screen()
	for _, want := range []string{"list of pages › page", "Panes Page Spec", "minor.page.by_pane"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("Inspector for by_pane slug page record missing %q:\n%s", want, scr)
		}
	}
}

func TestSyntheticRecordInspectionAndEditSafety(t *testing.T) {
	u := newSideTabsUI(t, 180, 42)
	u.a.ui.inspectorOpen = true

	// 1. Unpersisted live mux pane: transparent `live` label in Inspector + safe edit materialization.
	u.mux.add("p-ephemeral", "Ephemeral Worker", "", "running")
	u.a.ui.inspectorPinned = true
	u.a.ui.inspectorPinRef = domain.Ref{Kind: "pane", ID: "p-ephemeral"}

	rec, ok, pinned := u.a.inspectorRecord()
	if !ok || !pinned || rec.Kind != "pane" || rec.ID != "p-ephemeral" {
		t.Fatalf("inspectorRecord(live pane) = (%s, %v, %v)", rec.Ref(), ok, pinned)
	}
	if synth := u.a.syntheticRecordKind(rec); synth != "live" {
		t.Fatalf("syntheticRecordKind(live pane) = %q, want live", synth)
	}
	_ = u.a.dotsForRecord(rec)
	scr := u.screen()
	for _, want := range []string{"Ephemeral Worker", "pane · live · running"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("Inspector for live pane missing %q:\n%s", want, scr)
		}
	}
	if _, _, err := u.a.setProperty(rec.Ref(), "title", "Persisted Worker"); err != nil {
		t.Fatalf("setProperty on unpersisted live pane failed: %v", err)
	}
	savedPane := u.get("pane", "p-ephemeral")
	if savedPane.StringProp("title") != "Persisted Worker" {
		t.Fatalf("persisted pane title = %q, want Persisted Worker", savedPane.StringProp("title"))
	}
	u.a.refreshCacheIfNeeded()
	if synth := u.a.syntheticRecordKind(savedPane); synth != "" {
		t.Fatalf("syntheticRecordKind after persist = %q, want empty", synth)
	}

	// 2. Untracked virtual FS file: transparent `virtual` label in Inspector + safe edit materialization.
	tmpFile := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(tmpFile, []byte("# Hello\n"), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	info, err := os.Stat(tmpFile)
	if err != nil {
		t.Fatalf("stat temp file: %v", err)
	}
	vrec := domain.BuildFSRecord(tmpFile, false, info, nil)
	u.a.rememberVirtualFS(vrec)
	u.a.ui.inspectorPinRef = vrec.Ref()

	rec, ok, pinned = u.a.inspectorRecord()
	if !ok || !pinned || rec.Ref() != vrec.Ref() {
		t.Fatalf("inspectorRecord(virtual file) = (%s, %v, %v)", rec.Ref(), ok, pinned)
	}
	if synth := u.a.syntheticRecordKind(rec); synth != "virtual" {
		t.Fatalf("syntheticRecordKind(virtual file) = %q, want virtual", synth)
	}
	scr = u.screen()
	if !strings.Contains(scr, "file · virtual") {
		t.Fatalf("Inspector for virtual file missing 'file · virtual':\n%s", scr)
	}
	if _, _, err := u.a.setProperty(vrec.Ref(), "starred", true); err != nil {
		t.Fatalf("setProperty on virtual file failed: %v", err)
	}
	if !u.get("file", vrec.ID).BoolProp("starred") {
		t.Fatalf("expected virtual file to materialize with starred=true")
	}

	// 3. uiState.schemaFor falls back cleanly to built-in NounSchema before cache hydration.
	freshUI := &uiState{}
	sc := freshUI.schemaFor("task")
	if sc.Kind != "task" || sc.Icon == "" || len(sc.Properties) == 0 {
		t.Fatalf("unhydrated uiState.schemaFor(task) = %+v, want built-in defaults", sc)
	}
}

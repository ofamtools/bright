package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/show"
)

func createTestShowView(t *testing.T, a *App, id, noun, marker string) {
	t.Helper()
	mustCreate(t, a.store, "view", id, map[string]any{
		"title": id,
		"noun":  noun,
		"shape": "show",
		"layout": map[string]any{
			"show": "stack",
			"parts": []any{
				map[string]any{"show": "text", "text": marker + " · {title}"},
				map[string]any{"use": "record.details"},
			},
		},
	})
}

func TestShowSchemaPrecedenceCustomNounAndOptOut(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	// Define a user-created noun purely in data (zero Go per-noun switch) with showView + per-view override.
	mustCreate(t, st, "noun", "incident", map[string]any{
		"title":       "Incidents",
		"plural":      "Incidents",
		"icon":        "!",
		"color":       "rose",
		"labelProp":   "title",
		"showView":    "incident.show",
		"views":       map[string]any{"show:data": "incident.data_view"},
		"description": "Custom user-defined incident records.",
		"properties": []any{
			map[string]any{"name": "title", "type": "string"},
			map[string]any{"name": "severity", "type": "string"},
		},
	})
	createTestShowView(t, a, "incident.show", "incident", "NOUN-DEFAULT-VIEW")
	createTestShowView(t, a, "incident.data_view", "incident", "DATA-OVERRIDE-VIEW")
	createTestShowView(t, a, "incident.page_view", "incident", "CUSTOM-PAGE-VIEW")
	createTestShowView(t, a, "incident.explicit_view", "incident", "EXPLICIT-OVERRIDE-VIEW")

	mustCreate(t, st, "incident", "inc-1", map[string]any{
		"title":    "Checkout 500",
		"severity": "sev1",
	})
	mustCreate(t, st, "page", "ops-board", map[string]any{
		"title":     "Ops Board",
		"pageKind":  "markdown",
		"body":      "# Ops",
		"showViews": map[string]any{"incident": "incident.page_view"},
	})
	a.refreshCacheIfNeeded()

	ref := domain.Ref{Kind: "incident", ID: "inc-1"}

	// 1. Opening from Tasks uses noun schema's `showView` default, keeping all properties visible.
	a.openHostedPage(pageTasks, nil)
	a.openRecordShow(ref)
	wants(t, frame(a), []string{"NOUN-DEFAULT-VIEW · Checkout 500", "PROPERTIES", "severity", "sev1"})
	if f, ok := a.factsOf(pageShow); !ok || f.Extra["view"] != "incident.show" || f.Extra["viewSource"] != "noun" {
		t.Fatalf("tasks -> show facts = %+v", f.Extra)
	}

	// 2. Opening from Data applies the per-origin view override (`views["show:data"]`).
	a.openHostedPage(pageData, nil)
	a.openRecordShow(ref)
	wants(t, frame(a), []string{"DATA-OVERRIDE-VIEW · Checkout 500", "PROPERTIES", "severity", "sev1"}, "NOUN-DEFAULT-VIEW")
	if f, ok := a.factsOf(pageShow); !ok || f.Extra["view"] != "incident.data_view" || f.Extra["viewSource"] != "view_override" {
		t.Fatalf("data -> show facts = %+v", f.Extra)
	}

	// 3. Opening from a Custom Page with `showViews` applies the active custom page override.
	a.openCustomPage("ops-board")
	a.openRecordShow(ref)
	wants(t, frame(a), []string{"CUSTOM-PAGE-VIEW · Checkout 500", "PROPERTIES", "severity", "sev1"}, "NOUN-DEFAULT-VIEW")
	if f, ok := a.factsOf(pageShow); !ok || f.Extra["view"] != "incident.page_view" || f.Extra["viewSource"] != "override" {
		t.Fatalf("custom_page -> show facts = %+v", f.Extra)
	}

	// 4. Explicit caller override (`openRecordShowWithView`) beats even custom page override.
	a.openCustomPage("ops-board")
	a.openRecordShowWithView(ref, "incident.explicit_view")
	wants(t, frame(a), []string{"EXPLICIT-OVERRIDE-VIEW · Checkout 500", "PROPERTIES", "severity", "sev1"}, "CUSTOM-PAGE-VIEW")
	if f, ok := a.factsOf(pageShow); !ok || f.Extra["view"] != "incident.explicit_view" || f.Extra["viewSource"] != "override" {
		t.Fatalf("explicit override -> show facts = %+v", f.Extra)
	}

	// 5. Opt-out setting `ui.noun_default_show_view = false` falls back to universal generic record.show.
	if _, err := st.Upsert(ctx, "setting", show.SettingNounDefaultShowView, map[string]any{
		"title":     "Use Per-Noun Default Show View",
		"value":     false,
		"valueType": "bool",
		"category":  "layout",
	}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	if vid, src := a.lib.resolveRecordShowView(ref, "data", ""); vid != "record.show" || src != "fallback" {
		t.Fatalf("resolveRecordShowView opt-out = (%q, %q), want (record.show, fallback)", vid, src)
	}
	a.openHostedPage(pageTasks, nil)
	a.openRecordShow(ref)
	wants(t, frame(a), []string{"Checkout 500", "PROPERTIES", "severity", "sev1"}, "NOUN-DEFAULT-VIEW", "DATA-OVERRIDE-VIEW")
	if f, ok := a.factsOf(pageShow); !ok || f.Extra["view"] != "record.show" || f.Extra["viewSource"] != "fallback" {
		t.Fatalf("opt-out -> show facts = %+v, want record.show fallback", f.Extra)
	}

	// Re-enabling `ui.noun_default_show_view = true` restores noun default Show view immediately.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: show.SettingNounDefaultShowView}, "value", true); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	wants(t, frame(a), []string{"NOUN-DEFAULT-VIEW · Checkout 500", "PROPERTIES", "severity", "sev1"})

	// 6. Missing showView safely falls back to generic record.show with explanation and all properties visible.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "noun", ID: "incident"}, "showView", "incident.missing"); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.openHostedPage(pageTasks, nil)
	a.openRecordShow(ref)
	wants(t, frame(a), []string{`there is no view "incident.missing"`, "showing record.show", "PROPERTIES", "severity", "sev1"})

	// 7. Generic fallback for a noun with no showView or views["show"].
	mustCreate(t, st, "document", "doc-plain", map[string]any{"title": "Plain Doc", "body": "Hello"})
	a.refreshCacheIfNeeded()
	a.openHostedPage(pageTasks, nil)
	a.openRecordShow(domain.Ref{Kind: "document", ID: "doc-plain"})
	wants(t, frame(a), []string{"Plain Doc", "PROPERTIES"})
	if f, ok := a.factsOf(pageShow); !ok || f.Extra["view"] != "record.show" || f.Extra["viewSource"] != "fallback" {
		t.Fatalf("plain doc -> show facts = %+v, want record.show fallback", f.Extra)
	}
}

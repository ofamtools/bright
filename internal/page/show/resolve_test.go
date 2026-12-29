package show

import (
	"iter"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/view"
)

type schemaWorld struct {
	*world
	schemas     []domain.NounSchema
	views       []domain.Record
	nounDefault bool
}

func (w *schemaWorld) Schemas() []domain.NounSchema { return w.schemas }
func (w *schemaWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == "view" {
		return slices.Values(w.views)
	}
	return slices.Values([]domain.Record(nil))
}
func (w *schemaWorld) Flag(setting string, fallback bool) bool {
	if setting == SettingNounDefaultShowView {
		return w.nounDefault
	}
	return w.world.Flag(setting, fallback)
}

func makeShowViewRecord(id, noun, banner string) domain.Record {
	return domain.Record{
		Kind: "view",
		ID:   id,
		Props: map[string]any{
			"title": id,
			"noun":  noun,
			"shape": "show",
			"layout": map[string]any{
				"show": "stack",
				"parts": []any{
					map[string]any{"show": "text", "text": banner + " {title}"},
					map[string]any{"use": "record.details"},
				},
			},
		},
	}
}

func TestResolveViewPrecedence(t *testing.T) {
	sc := domain.NounSchema{
		Kind: "incident",
		Views: map[string]string{
			"show":           "incident.legacy",
			"show:data":      "incident.data",
			"show:data:tree": "incident.data_tree",
			"show:focus":     "incident.focus",
		},
	}

	tests := []struct {
		name            string
		kind            string
		schema          domain.NounSchema
		nounShowView    string
		origins         []string
		explicit        string
		originOverrides map[string]string
		enabled         bool
		wantView        string
		wantSource      string
	}{
		{
			name:            "explicit override beats everything",
			kind:            "incident",
			schema:          sc,
			nounShowView:    "incident.show",
			origins:         []string{"data:tree", "data"},
			explicit:        "incident.explicit",
			originOverrides: map[string]string{"incident": "incident.page", "*": "record.show"},
			enabled:         true,
			wantView:        "incident.explicit",
			wantSource:      sourceOverride,
		},
		{
			name:            "origin override map kind beats wildcard and noun overrides",
			kind:            "incident",
			schema:          sc,
			nounShowView:    "incident.show",
			origins:         []string{"page:ops", "custom_page"},
			originOverrides: map[string]string{"incident": "incident.page", "*": "record.show"},
			enabled:         true,
			wantView:        "incident.page",
			wantSource:      sourceOverride,
		},
		{
			name:            "origin override map wildcard applies to other nouns",
			kind:            "widget",
			schema:          domain.NounSchema{Kind: "widget", Views: map[string]string{"show": "widget.show"}},
			origins:         []string{"page:ops"},
			originOverrides: map[string]string{"incident": "incident.page", "*": "record.show"},
			enabled:         true,
			wantView:        "record.show",
			wantSource:      sourceOverride,
		},
		{
			name:         "specific origin override on noun beats general origin and noun default",
			kind:         "incident",
			schema:       sc,
			nounShowView: "incident.show",
			origins:      []string{"data:tree", "data"},
			enabled:      true,
			wantView:     "incident.data_tree",
			wantSource:   sourceViewOverride,
		},
		{
			name:         "general origin override on noun beats noun default",
			kind:         "incident",
			schema:       sc,
			nounShowView: "incident.show",
			origins:      []string{"data:table", "data"},
			enabled:      true,
			wantView:     "incident.data",
			wantSource:   sourceViewOverride,
		},
		{
			name:         "noun showView property beats legacy views[show]",
			kind:         "incident",
			schema:       sc,
			nounShowView: "incident.show",
			origins:      []string{"tasks"},
			enabled:      true,
			wantView:     "incident.show",
			wantSource:   sourceNoun,
		},
		{
			name:       "noun views[show] used when showView unset",
			kind:       "incident",
			schema:     sc,
			origins:    []string{"tasks"},
			enabled:    true,
			wantView:   "incident.legacy",
			wantSource: sourceNoun,
		},
		{
			name:       "fallback to generic record.show when noun defines none",
			kind:       "note",
			schema:     domain.NounSchema{Kind: "note"},
			origins:    []string{"tasks"},
			enabled:    true,
			wantView:   view.Generic,
			wantSource: sourceFallback,
		},
		{
			name:         "opt-out setting skips noun defaults and noun origin overrides",
			kind:         "incident",
			schema:       sc,
			nounShowView: "incident.show",
			origins:      []string{"data:tree", "data"},
			enabled:      false,
			wantView:     view.Generic,
			wantSource:   sourceFallback,
		},
		{
			name:         "opt-out setting still honors explicit active-view override",
			kind:         "incident",
			schema:       sc,
			nounShowView: "incident.show",
			origins:      []string{"data"},
			explicit:     "incident.explicit",
			enabled:      false,
			wantView:     "incident.explicit",
			wantSource:   sourceOverride,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotView, gotSource := ResolveView(tc.kind, tc.schema, tc.nounShowView, tc.origins, tc.explicit, tc.originOverrides, tc.enabled)
			if gotView != tc.wantView || gotSource != tc.wantSource {
				t.Fatalf("ResolveView = (%q, %q), want (%q, %q)", gotView, gotSource, tc.wantView, tc.wantSource)
			}
		})
	}
}

func TestShowPagePerOriginOverrideOptOutAndDrillStack(t *testing.T) {
	inc := domain.Record{Kind: "incident", ID: "inc-1", Props: map[string]any{"title": "DB Latency"}}
	doc := domain.Record{Kind: "document", ID: "doc-1", Props: map[string]any{"title": "Runbook"}}

	w := &schemaWorld{
		world: &world{
			epoch:  1,
			twoHop: true,
			graphs: map[domain.Ref]page.Graph{
				inc.Ref(): {
					Root:   inc,
					Direct: []page.Neighbor{{Record: doc, Direction: "out", Edge: "references"}},
				},
				doc.Ref(): {Root: doc},
			},
			labels: map[domain.Ref]string{inc.Ref(): "DB Latency", doc.Ref(): "Runbook"},
		},
		nounDefault: true,
		schemas: []domain.NounSchema{
			{
				Kind:   "incident",
				Plural: "Incidents",
				Views: map[string]string{
					"show":      "incident.show",
					"show:data": "incident.data",
				},
			},
			{Kind: "document", Plural: "Documents"},
		},
		views: []domain.Record{
			makeShowViewRecord("incident.show", "incident", "INCIDENT-DEFAULT"),
			makeShowViewRecord("incident.data", "incident", "INCIDENT-DATA"),
			makeShowViewRecord("incident.explicit", "incident", "INCIDENT-EXPLICIT"),
		},
	}

	p := Spec().New()

	// Opening from tasks uses noun schema default.
	p.Do(page.OpenRecord{Ref: inc.Ref(), From: "tasks"}, w)
	f := p.Facts(w)
	if f.Extra["view"] != "incident.show" || f.Extra["viewSource"] != sourceNoun {
		t.Fatalf("from tasks: extra = %+v, want view=incident.show viewSource=noun", f.Extra)
	}

	// Opening from data uses per-origin view override.
	p.Do(page.OpenRecord{Ref: inc.Ref(), From: "data"}, w)
	f = p.Facts(w)
	if f.Extra["view"] != "incident.data" || f.Extra["viewSource"] != sourceViewOverride || f.Extra["originView"] != "data" {
		t.Fatalf("from data: extra = %+v, want view=incident.data viewSource=view_override", f.Extra)
	}

	// Toggling ui.noun_default_show_view off dynamically falls back to record.show.
	w.nounDefault = false
	f = p.Facts(w)
	if f.Extra["view"] != view.Generic || f.Extra["viewSource"] != sourceFallback {
		t.Fatalf("opt-out: extra = %+v, want view=record.show viewSource=fallback", f.Extra)
	}
	w.nounDefault = true

	// Explicit override applies to current record, does not leak on drill-down, and restores on pop.
	p.Do(SetViewOverride("incident.explicit"), w)
	f = p.Facts(w)
	if f.Extra["view"] != "incident.explicit" || f.Extra["viewSource"] != sourceOverride {
		t.Fatalf("explicit override: extra = %+v", f.Extra)
	}
	p.Do(page.OpenRecord{Ref: doc.Ref()}, w)
	f = p.Facts(w)
	if f.Extra["view"] != view.Generic || f.Extra["viewSource"] != sourceFallback {
		t.Fatalf("drilled doc: extra = %+v, want fallback record.show", f.Extra)
	}
	p.Do(Pop(), w)
	f = p.Facts(w)
	if f.Extra["view"] != "incident.explicit" || f.Extra["viewSource"] != sourceOverride {
		t.Fatalf("after pop: extra = %+v, want restored incident.explicit", f.Extra)
	}

	// PickOriginView emits view.use targeting shape show:<origin>.
	eff := p.Do(PickOriginView(), w)
	if len(eff) != 1 {
		t.Fatalf("PickOriginView effects = %#v, want Pick", eff)
	}
	pick, ok := eff[0].(page.Pick)
	if !ok || pick.Arg != "use_origin_view" {
		t.Fatalf("PickOriginView = %#v, want Arg=use_origin_view", eff[0])
	}
	runEff := p.Do(page.Command{Name: "use_origin_view", Arg: "incident.show"}, w)
	if len(runEff) != 1 {
		t.Fatalf("use_origin_view effects = %#v", runEff)
	}
	run, ok := runEff[0].(page.Run)
	if !ok || run.Action != "view.use" || run.Args["shape"] != "show:data" || run.Args["view"] != "incident.show" {
		t.Fatalf("use_origin_view run = %#v, want view.use shape=show:data", runEff[0])
	}
}

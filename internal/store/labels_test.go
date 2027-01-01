package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// Contract for task-71471b0e (AC-1, AC-2 and the resolver half of AC-6).
//
// New API is reached through interface assertions so that a missing method is a
// readable assertion failure and never stops this package's other tests compiling.

type refResolver interface {
	ResolveRef(ctx context.Context, kind, query string) (domain.Record, error)
}

type fuzzySearcher interface {
	SearchFuzzy(ctx context.Context, kind, query string, limit int) ([]domain.Record, error)
}

type labelSchema interface {
	EffectiveLabelProp() string
	HasLabelProp() bool
}

type labeled interface {
	Label(labelProp string) string
}

func openSeeded(t *testing.T, demo bool) *store.Store {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	if demo {
		if err := store.SeedDemo(ctx, st); err != nil {
			t.Fatalf("seed demo: %v", err)
		}
	}
	return st
}

func mustCreate(t *testing.T, st *store.Store, kind, id string, props map[string]any) domain.Record {
	t.Helper()
	rec, err := st.Create(context.Background(), kind, id, props)
	if err != nil {
		t.Fatalf("create %s:%s: %v", kind, id, err)
	}
	return rec
}

func resolver(t *testing.T, st *store.Store) refResolver {
	t.Helper()
	r, ok := any(st).(refResolver)
	if !ok {
		t.Fatal("store.Store must implement ResolveRef(ctx, kind, query) (domain.Record, error)")
	}
	return r
}

func schemaLabel(t *testing.T, ns domain.NounSchema) labelSchema {
	t.Helper()
	ls, ok := any(ns).(labelSchema)
	if !ok {
		t.Fatal("domain.NounSchema must implement EffectiveLabelProp() string and HasLabelProp() bool")
	}
	return ls
}

// declaredLabelProp reads NounSchema.LabelProp through its JSON contract.
func declaredLabelProp(t *testing.T, ns domain.NounSchema) string {
	t.Helper()
	raw, err := json.Marshal(ns)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var out struct {
		LabelProp string `json:"labelProp"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	return out.LabelProp
}

// isAmbiguous reports whether err wraps store.ErrAmbiguous ("ambiguous reference").
func isAmbiguous(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if err.Error() == "ambiguous reference" {
			return true
		}
	}
	return false
}

func TestEveryNounSchemaDeclaresHumanLabel(t *testing.T) {
	st := openSeeded(t, false)
	schemas, err := st.NounSchemas(context.Background())
	if err != nil {
		t.Fatalf("schemas: %v", err)
	}
	want := map[string]string{
		"task": "title", "pane": "title", "turn": "title", "pipeline": "title", "run": "title",
		"step": "name", "document": "title", "snippet": "title", "question": "title",
		"profile": "title", "schedule": "title", "pomodoro": "title", "pr": "title",
		"slack_message": "title", "video": "title", "link": "title", "harness": "title",
		"mode": "title", "binding": "label", "theme": "title", "setting": "title", "noun": "title",
	}
	seen := map[string]bool{}
	for _, ns := range schemas {
		seen[ns.Kind] = true
		t.Run(ns.Kind, func(t *testing.T) {
			got := declaredLabelProp(t, ns)
			if got == "" {
				t.Fatal("schema declares no labelProp")
			}
			if w := want[ns.Kind]; w != "" && got != w {
				t.Errorf("labelProp = %q, want %q", got, w)
			}
			ls := schemaLabel(t, ns)
			if ls.EffectiveLabelProp() != got || !ls.HasLabelProp() {
				t.Errorf("label property %q is not a declared string property (effective=%q)", got, ls.EffectiveLabelProp())
			}
			if ns.Kind != "step" && (len(ns.Columns) == 0 || ns.Columns[0] != got) {
				t.Errorf("label must be the lead column, got columns %v", ns.Columns)
			}
		})
	}
	for kind := range want {
		if !seen[kind] {
			t.Errorf("built-in noun %q is missing", kind)
		}
	}
}

func TestEffectiveLabelPropPrecedence(t *testing.T) {
	str := func(names ...string) []domain.PropertySpec {
		var out []domain.PropertySpec
		for _, n := range names {
			out = append(out, domain.PropertySpec{Name: n, Type: domain.PropString})
		}
		return out
	}
	explicit := domain.NounSchema{Properties: str("title", "headline")}
	if err := json.Unmarshal([]byte(`{"labelProp":" headline "}`), &explicit); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		schema  domain.NounSchema
		want    string
		wantHas bool
	}{
		{"explicit wins and is trimmed", explicit, "headline", true},
		{"first declared candidate wins", domain.NounSchema{Properties: str("status", "name", "title")}, "name", true},
		{"defaults to title", domain.NounSchema{Properties: str("status")}, "title", false},
		{"non-text label is not a label", domain.NounSchema{Properties: []domain.PropertySpec{{Name: "title", Type: domain.PropInt}}}, "title", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ls := schemaLabel(t, tc.schema)
			if got := ls.EffectiveLabelProp(); got != tc.want {
				t.Errorf("EffectiveLabelProp = %q, want %q", got, tc.want)
			}
			if got := ls.HasLabelProp(); got != tc.wantHas {
				t.Errorf("HasLabelProp = %v, want %v", got, tc.wantHas)
			}
		})
	}
}

func TestEveryRecordExposesHumanLabel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := openSeeded(t, true)

	mustCreate(t, st, "pipeline", "pipe-smoke", map[string]any{
		"title": "Shell Smoke",
		"steps": []map[string]any{{"id": "s1", "name": "Say ok", "kind": "shell", "command": "echo ok"}},
	})
	run, err := pipeline.NewEngine(st, nil, nil).RunForTask(ctx, "pipe-smoke", "task-08")
	if err != nil {
		t.Fatalf("run pipeline: %v", err)
	}
	if got, want := run.StringProp("title"), "Shell Smoke · Tasks drawer outliner editing (o/O/Enter/Backspace)"; got != want {
		t.Errorf("live run title = %q, want %q", got, want)
	}

	schemas, _ := st.NounSchemas(ctx)
	for _, ns := range schemas {
		recs, err := st.List(ctx, domain.Query{Kind: ns.Kind})
		if err != nil {
			t.Fatalf("list %s: %v", ns.Kind, err)
		}
		prop := schemaLabel(t, ns).EffectiveLabelProp()
		for _, rec := range recs {
			stored := rec.StringProp(prop)
			if strings.TrimSpace(stored) == "" || stored == rec.ID {
				t.Errorf("%s stores no human label in %q (got %q)", rec.Ref(), prop, stored)
				continue
			}
			l, ok := any(rec).(labeled)
			if !ok {
				t.Fatal("domain.Record must implement Label(labelProp string) string")
			}
			if got := l.Label(prop); got != stored {
				t.Errorf("%s Label(%q) = %q, want %q", rec.Ref(), prop, got, stored)
			}
		}
	}
}

func TestCreateGuaranteesHumanLabel(t *testing.T) {
	st := openSeeded(t, false)
	long := strings.Repeat("word ", 40)
	cases := []struct {
		name, kind, id, prop string
		props                map[string]any
		want                 string
	}{
		{"turn uses first prompt line", "turn", "", "title", map[string]any{"prompt": "Refactor auth middleware\ndetails"}, "Refactor auth middleware"},
		{"run uses its task title", "run", "", "title", map[string]any{"taskTitle": "Ship the parser", "summary": "Running"}, "Ship the parser"},
		{"noun uses its plural", "noun", "incident", "title", map[string]any{"plural": "Incidents"}, "Incidents"},
		{"noun without plural is capitalized", "noun", "rollout", "title", nil, "Rollout"},
		{"step fills name, not title", "step", "", "name", map[string]any{"command": "go vet ./..."}, "go vet ./..."},
		{"binding falls back to action and key", "binding", "", "label", map[string]any{"action": "ui.quit", "key": "Z"}, "ui.quit (Z)"},
		{"unknown kind still uses title", "gadget", "", "title", map[string]any{"summary": "Blue gadget"}, "Blue gadget"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mustCreate(t, st, tc.kind, tc.id, tc.props).StringProp(tc.prop); got != tc.want {
				t.Errorf("%s = %q, want %q", tc.prop, got, tc.want)
			}
		})
	}

	t.Run("long prompt is truncated", func(t *testing.T) {
		got := mustCreate(t, st, "turn", "", map[string]any{"prompt": long}).StringProp("title")
		// 72 runes plus an optional ellipsis.
		if n := len([]rune(got)); n == 0 || n > 73 {
			t.Errorf("derived title has %d runes, want 1..73: %q", n, got)
		}
	})
	t.Run("nothing to derive from is never blank", func(t *testing.T) {
		rec := mustCreate(t, st, "gadget", "g-7", nil)
		if got := rec.StringProp("title"); got == "" || got == rec.ID {
			t.Errorf("fallback title = %q, want a humanized label", got)
		}
	})
	t.Run("explicit blank title is preserved", func(t *testing.T) {
		rec := mustCreate(t, st, "task", "", map[string]any{"title": "", "notes": "x"})
		if v, ok := rec.Props["title"]; !ok || v != "" {
			t.Errorf("blank outliner title was rewritten to %#v", v)
		}
	})
}

func TestTitleIsASingleScannableLine(t *testing.T) {
	rec := domain.Record{ID: "turn-9", Kind: "turn", Props: map[string]any{"prompt": "\n  First line\nSecond line"}}
	if got := rec.Title(); got != "First line" {
		t.Errorf("Title = %q, want %q", got, "First line")
	}
	rec.Props["prompt"] = strings.Repeat("é", 200)
	got := []rune(rec.Title())
	if len(got) > 97 || got[len(got)-1] != '…' {
		t.Errorf("long title must be cut to 96 runes plus an ellipsis, got %d runes", len(got))
	}
}

func TestFuzzyLabelSearchAcrossNouns(t *testing.T) {
	ctx := context.Background()
	st := openSeeded(t, true)
	cases := []struct{ kind, query, wantID string }{
		{"task", "otlnr", "task-08"},
		{"task", "OUTLINER", "task-08"},
		{"pr", "emcsbind", "pr-145"},
		{"harness", "opncdx", "codex"},
		{"theme", "mdnght", "midnight"},
	}
	for _, tc := range cases {
		t.Run("List/"+tc.kind+"/"+tc.query, func(t *testing.T) {
			recs, err := st.List(ctx, domain.Query{Kind: tc.kind, Search: tc.query})
			if err != nil || len(recs) == 0 || recs[0].ID != tc.wantID {
				t.Fatalf("best match = %v (err=%v), want %s first", ids(recs), err, tc.wantID)
			}
		})
		t.Run("SearchFuzzy/"+tc.kind+"/"+tc.query, func(t *testing.T) {
			s, ok := any(st).(fuzzySearcher)
			if !ok {
				t.Fatal("store.Store must implement SearchFuzzy(ctx, kind, query, limit)")
			}
			recs, err := s.SearchFuzzy(ctx, tc.kind, tc.query, 1)
			if err != nil || len(recs) != 1 || recs[0].ID != tc.wantID {
				t.Fatalf("got %v (err=%v), want exactly [%s]", ids(recs), err, tc.wantID)
			}
		})
	}
	if recs, err := st.List(ctx, domain.Query{Kind: "task", Search: "zzqqxx"}); err != nil || len(recs) != 0 {
		t.Errorf("nonsense query matched %v (err=%v)", ids(recs), err)
	}
}

func TestSearchRanksLabelsAboveOtherFields(t *testing.T) {
	st := openSeeded(t, false)
	mustCreate(t, st, "task", "t-prefix", map[string]any{"title": "Parser rewrite"})
	mustCreate(t, st, "task", "t-word", map[string]any{"title": "Rewrite the parser"})
	mustCreate(t, st, "task", "t-inside", map[string]any{"title": "Fix subparser"})
	mustCreate(t, st, "task", "t-notes", map[string]any{"title": "Unrelated", "notes": "mentions parser"})
	recs, err := st.List(context.Background(), domain.Query{Kind: "task", Search: "parser"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(ids(recs), " "), "t-prefix t-word t-inside t-notes"; got != want {
		t.Errorf("ranking = %q, want %q", got, want)
	}
}

func TestResolveRefByIDOrHumanLabel(t *testing.T) {
	ctx := context.Background()
	st := openSeeded(t, true)
	r := resolver(t, st)
	mustCreate(t, st, "task", "alpha", map[string]any{"title": "Something else"})
	mustCreate(t, st, "task", "t-label-alpha", map[string]any{"title": "alpha"})
	mustCreate(t, st, "task", "t-exact", map[string]any{"title": "Polish"})
	mustCreate(t, st, "task", "t-longer", map[string]any{"title": "Polish docs"})

	cases := []struct{ name, kind, query, wantID string }{
		{"exact id", "task", "task-08", "task-08"},
		{"kind-qualified id", "task", "task:task-08", "task-08"},
		{"exact id beats an equal label", "task", "alpha", "alpha"},
		{"exact label ignores case", "task", "7-STEP deterministic TDD pipeline rollout", "task-05"},
		{"exact label beats a longer prefix match", "task", "polish", "t-exact"},
		{"label prefix", "task", "Ship Mabuchii", "task-01"},
		{"label word", "task", "Outliner", "task-08"},
		{"surrounding space is ignored", "task", "  Outliner ", "task-08"},
		{"noun by plural", "noun", "Pull Requests", "pr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := r.ResolveRef(ctx, tc.kind, tc.query)
			if err != nil || rec.ID != tc.wantID {
				t.Fatalf("ResolveRef(%s, %q) = %q, %v; want %q", tc.kind, tc.query, rec.ID, err, tc.wantID)
			}
		})
	}
}

func TestResolveRefReportsMissesAndAmbiguity(t *testing.T) {
	ctx := context.Background()
	st := openSeeded(t, false)
	r := resolver(t, st)
	mustCreate(t, st, "task", "t-a", map[string]any{"title": "Ship Alpha"})
	mustCreate(t, st, "task", "t-b", map[string]any{"title": "Ship Beta"})
	mustCreate(t, st, "task", "t-d1", map[string]any{"title": "Twin"})
	mustCreate(t, st, "task", "t-d2", map[string]any{"title": "Twin"})

	for _, q := range []struct{ kind, query string }{{"task", "zzqqxx"}, {"task", "  "}, {"", "Ship Alpha"}, {"gadget", "any"}} {
		if _, err := r.ResolveRef(ctx, q.kind, q.query); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("ResolveRef(%q, %q) err = %v, want ErrNotFound", q.kind, q.query, err)
		}
	}
	for query, want := range map[string][]string{
		"Ship": {"Ship Alpha", "t-a", "Ship Beta", "t-b"},
		"twin": {"Twin", "t-d1", "t-d2"},
	} {
		_, err := r.ResolveRef(ctx, "task", query)
		if !isAmbiguous(err) {
			t.Errorf("ResolveRef(task, %q) err = %v, want it to wrap ErrAmbiguous", query, err)
			continue
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("ambiguity error %q does not list candidate %q", err, w)
			}
		}
	}
}

func ids(recs []domain.Record) []string {
	out := make([]string, len(recs))
	for i, r := range recs {
		out[i] = r.ID
	}
	return out
}

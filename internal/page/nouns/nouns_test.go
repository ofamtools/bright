package nouns

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

type fakeSnap struct {
	page.Snapshot
	schemas []domain.NounSchema
	records map[domain.Ref]domain.Record
	byKind  map[string][]domain.Record
	counts  map[string]int
	actions []page.Action
	pages   []page.PageTarget
	epoch   int64
}

func newFakeSnap() *fakeSnap {
	return &fakeSnap{
		records: map[domain.Ref]domain.Record{},
		byKind:  map[string][]domain.Record{},
		counts:  map[string]int{},
		epoch:   1,
	}
}

func (f *fakeSnap) addNoun(sc domain.NounSchema, opensOn string, count int) {
	f.schemas = append(f.schemas, sc)
	rec := domain.Record{
		Kind: "noun", ID: sc.Kind,
		Props: map[string]any{
			"title": sc.Plural, "plural": sc.Plural, "icon": sc.Icon,
			"color": sc.Color, "minorMode": sc.MinorMode, domain.NounOpensOnKey: opensOn,
		},
	}
	f.records[rec.Ref()] = rec
	f.counts[sc.Kind] = count
}

func (f *fakeSnap) addRecord(rec domain.Record) {
	f.records[rec.Ref()] = rec
	f.byKind[rec.Kind] = append(f.byKind[rec.Kind], rec)
}

func (f *fakeSnap) Schemas() []domain.NounSchema { return f.schemas }
func (f *fakeSnap) Count(kind string) int        { return f.counts[kind] }
func (f *fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	r, ok := f.records[ref]
	return r, ok
}
func (f *fakeSnap) Records(kind string) iter.Seq[domain.Record] { return slices.Values(f.byKind[kind]) }
func (f *fakeSnap) Latest(kind string, _ int) []domain.Record   { return f.byKind[kind] }
func (f *fakeSnap) Actions() []page.Action                      { return f.actions }
func (f *fakeSnap) PageTargets() []page.PageTarget              { return f.pages }
func (f *fakeSnap) Now() time.Time                              { return time.Date(2026, 12, 25, 21, 0, 0, 0, time.UTC) }
func (f *fakeSnap) Epoch() int64                                { return f.epoch }
func (f *fakeSnap) Version() int64                              { return f.epoch }

func renderPage(p page.Page, s page.Snapshot, w, h int) string {
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	var lines []string
	for y := 0; y < h; y++ {
		var sb strings.Builder
		for x := 0; x < w; x++ {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		lines = append(lines, strings.TrimRight(sb.String(), " "))
	}
	return strings.Join(lines, "\n")
}

func sampleSnap() *fakeSnap {
	s := newFakeSnap()
	s.pages = []page.PageTarget{
		{ID: "tasks", Label: "Tasks", Icon: "☑", Color: "emerald", Kinds: []string{"task", "lane"}},
		{ID: "repos", Label: "Repos", Icon: "⎇", Color: "cyan", Kinds: []string{"repo", "worktree"}},
		{ID: "config", Label: "Config", Icon: "⚙", Color: "blue", Kinds: []string{"setting", "binding", "mode"}},
	}
	s.addNoun(domain.NounSchema{Kind: "repo", Plural: "Git Repos", Icon: "⎇", Color: "cyan", MinorMode: "minor.repo"}, "repos", 4)
	s.addNoun(domain.NounSchema{Kind: "note", Plural: "Notes", Icon: "✎", Color: "amber"}, "show", 12)

	s.addRecord(domain.Record{Kind: "mode", ID: "minor.repo", Props: map[string]any{"title": "Git Repo Mode", "targetKind": "repo", "enabled": true}})
	s.addRecord(domain.Record{Kind: "task", ID: "task-root", Props: map[string]any{"title": domain.TailorRootTitle, domain.TailorRootProp: true}})
	s.addRecord(domain.Record{Kind: "task", ID: "task-tailor-repo", Props: map[string]any{"title": "Tailor Git Repos", "parentId": "task-root", domain.TailorNounKindProp: "repo", "status": "done"}})
	s.addRecord(domain.Record{Kind: "task", ID: "task-wish-1", Props: map[string]any{"title": "Rebase onto main", "parentId": "task-tailor-repo", domain.TailorNounKindProp: "repo", "status": "todo", "tags": []any{"task", domain.MissingActionTag}}})

	s.actions = []page.Action{
		{ID: "repo.fetch", Noun: "repo", Verb: "fetch", Title: "Fetch remotes", Mode: "minor.repo"},
		{ID: "repo.status", Noun: "repo", Verb: "status", Title: "Refresh repo status", Mode: "minor.repo"},
		{ID: "repo.open_dir", Noun: "repo", Verb: "open_dir", Title: "Open repo folder", Mode: "normal"},
	}
	s.addRecord(domain.Record{Kind: "binding", ID: "b1", Props: map[string]any{"key": "f", "mode": "minor.repo", "action": "repo.fetch", "label": "fetch", "enabled": true}})
	s.addRecord(domain.Record{Kind: "binding", ID: "b2", Props: map[string]any{"key": "ctrl+e", "mode": "insert", "action": "ui.readline", "label": "line end", "enabled": true}})
	s.addRecord(domain.Record{Kind: "binding", ID: "b3", Props: map[string]any{"key": "j", "mode": "picker", "action": "ui.motion", "label": "down", "enabled": true}})
	return s
}

func TestNounsPageLayoutSortModesAndInPlaceEdits(t *testing.T) {
	s := sampleSnap()
	p := Spec().New().(*Page)
	out := renderPage(p, s, 120, 36)

	for _, want := range []string{"HAS HOME PAGE", "FALLS BACK TO SHOW", "Git Repos", "Notes", "LOOK & HOME", "SHOWS UP ON", "ACTIONS & BINDINGS", "MISSING ACTIONS", "Rebase onto main", "open even when done"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in rendered Nouns page:\n%s", want, out)
		}
	}

	// Default sort is with keys first: bound repo.fetch comes before unbound repo.status.
	acts := p.shownActions()
	if len(acts) < 2 || acts[0].actionID != "repo.fetch" || !acts[0].hasBinding {
		t.Fatalf("expected bound action first under default sort, got %+v", acts)
	}

	// Toggle sort -> without keys first puts unbound actions before bound ones.
	p.Do(page.Command{Name: "toggle_sort"}, s)
	acts = p.shownActions()
	if acts[0].hasBinding {
		t.Fatalf("expected unbound action first under without_keys sort, got %+v", acts)
	}

	// Cycle through every mode view: all -> normal -> insert -> filter -> own.
	seenModes := []string{p.modeFilter}
	for range 4 {
		p.Do(page.Command{Name: "cycle_mode"}, s)
		seenModes = append(seenModes, p.modeFilter)
	}
	wantModes := []string{modeAll, modeNormal, modeInsert, modeFilter, modeOwn}
	if !slices.Equal(seenModes, wantModes) {
		t.Fatalf("mode cycle = %v, want %v", seenModes, wantModes)
	}

	// Filter to insert shows shared insert binding; filter to filter shows picker/filter binding.
	p.modeFilter = modeInsert
	if got := p.shownActions(); len(got) == 0 || got[0].key != "ctrl+e" {
		t.Fatalf("insert view expected ctrl+e binding, got %+v", got)
	}
	p.modeFilter = modeFilter
	if got := p.shownActions(); len(got) == 0 || got[0].key != "j" {
		t.Fatalf("filter view expected picker/filter binding, got %+v", got)
	}

	// In-place icon, color, opensOn, mode, and missing action commands emit the right effects.
	eff := p.Do(page.Command{Name: "set_icon", Arg: "★"}, s)
	if len(eff) == 0 {
		t.Fatal("set_icon returned no effects")
	}
	if patch, ok := eff[0].(page.Patch); !ok || patch.Props["icon"] != "★" {
		t.Fatalf("set_icon effect = %#v", eff[0])
	}

	eff = p.Do(page.Command{Name: "set_color", Arg: "emerald"}, s)
	if patch, ok := eff[0].(page.Patch); !ok || patch.Props["color"] != "emerald" {
		t.Fatalf("set_color effect = %#v", eff[0])
	}

	eff = p.Do(page.Command{Name: "set_opens_on", Arg: "tasks"}, s)
	if patch, ok := eff[0].(page.Patch); !ok || patch.Props[domain.NounOpensOnKey] != "tasks" {
		t.Fatalf("set_opens_on effect = %#v", eff[0])
	}

	eff = p.Do(page.Command{Name: "toggle_mode"}, s)
	if run, ok := eff[0].(page.Run); !ok || run.Action != "ui.minor_mode.toggle" || run.Args["mode"] != "minor.repo" {
		t.Fatalf("toggle_mode effect = %#v", eff[0])
	}

	// Adding a missing action works even when Tailor Git Repos is already done.
	eff = p.Do(page.Command{Name: "create_wish", Arg: "Squash merge branch"}, s)
	if run, ok := eff[0].(page.Run); !ok || run.Action != "noun.missing_action" || run.Args["kind"] != "repo" || run.Args["title"] != "Squash merge branch" {
		t.Fatalf("create_wish effect = %#v", eff[0])
	}

	// Per-noun data-driven sections allow different nouns to have different layouts.
	customSnap := newFakeSnap()
	customSnap.addNoun(domain.NounSchema{Kind: "change", Plural: "Changes", Icon: "✦", Color: "sky"}, "whatsnew", 3)
	rec := customSnap.records[domain.Ref{Kind: "noun", ID: "change"}]
	rec.Props["sections"] = []any{"props", "missing"}
	customSnap.records[rec.Ref()] = rec
	customSnap.actions = []page.Action{
		{ID: "ui.change.try", Noun: "ui", Verb: "change_try", Title: "Try change", TargetKinds: []string{"change"}},
	}
	cp := Spec().New().(*Page)
	customOut := renderPage(cp, customSnap, 120, 32)
	if !strings.Contains(customOut, "LOOK & HOME") || !strings.Contains(customOut, "MISSING ACTIONS") {
		t.Fatalf("expected configured sections in custom noun layout:\n%s", customOut)
	}
	if strings.Contains(customOut, "SHOWS UP ON") || strings.Contains(customOut, "ACTIONS & BINDINGS") {
		t.Fatalf("omitted sections should not render when noun defines custom sections:\n%s", customOut)
	}
	if acts := cp.shownActions(); len(acts) != 1 || acts[0].actionID != "ui.change.try" {
		t.Fatalf("expected ui.change.try to match noun change, got %+v", acts)
	}
}

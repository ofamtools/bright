package nouns

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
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
	flags   map[string]bool
}

func (fakeSnap) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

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
			"color": sc.Color, "minorMode": sc.MinorMode, domain.OpensOnProp: opensOn,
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
func (f *fakeSnap) Flag(id string, fallback bool) bool {
	if v, ok := f.flags[id]; ok {
		return v
	}
	return fallback
}
func (f *fakeSnap) Epoch() int64   { return f.epoch }
func (f *fakeSnap) Version() int64 { return f.epoch }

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
	if patch, ok := eff[0].(page.Patch); !ok || patch.Props[domain.OpensOnProp] != "tasks" {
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

// Missing actions follow the last action with one empty row between. With the setting off they
// stay at the bottom, and a long action list still leaves them room.
func TestMissingActionsFollowTheLastAction(t *testing.T) {
	heading := func(s *fakeSnap) (gap, fromBottom int) {
		lines := strings.Split(renderPage(Spec().New(), s, 120, 60), "\n")
		at := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "MISSING ACTIONS") })
		if at < 0 {
			t.Fatalf("no missing actions:\n%s", strings.Join(lines, "\n"))
		}
		last := at - 1
		for strings.TrimSpace(string([]rune(lines[last] + strings.Repeat(" ", 120))[40:])) == "" {
			last--
		}
		return at - last - 1, len(lines) - at
	}
	s := sampleSnap()
	if gap, _ := heading(s); gap != 1 {
		t.Errorf("%d empty rows above the missing actions, want 1", gap)
	}
	s.flags = map[string]bool{packedSetting: false}
	if gap, fromBottom := heading(s); gap < 10 || fromBottom > 8 {
		t.Errorf("setting off: %d empty rows above, %d rows from the bottom, want the bottom", gap, fromBottom)
	}
	s = sampleSnap()
	for i := range 80 {
		id := fmt.Sprintf("repo.extra%d", i)
		s.actions = append(s.actions, page.Action{ID: id, Noun: "repo", Title: id, Mode: "normal"})
	}
	if gap, fromBottom := heading(s); gap != 1 || fromBottom < 4 {
		t.Errorf("long list: %d empty rows above, %d rows from the bottom", gap, fromBottom)
	}
}

// TestNounsPagePropertyRowsEmptyModesRebindClashAndMultiHome covers review items #1, #2, #5, #7:
// - propIcon starts at 0 so enter on each of the 5 property rows works via real j/enter commands.
// - Empty normal / own mode views do NOT fall back to shared filter bindings.
// - Multi-home opensOn ("tasks pipelines") marks both as home and preserves other homes.
// - Rebinding detects key clashes in the same mode and only reports "Bound" after Finished/Created.
func TestNounsPagePropertyRowsEmptyModesRebindClashAndMultiHome(t *testing.T) {
	if propIcon != 0 || propCount != 5 {
		t.Fatalf("propIcon=%d propCount=%d, want 0 and 5", propIcon, propCount)
	}
	s := sampleSnap()
	// Add a multi-home noun ("lane" -> "tasks repos") with NO actions in normal or own mode.
	s.addNoun(domain.NounSchema{Kind: "lane", Plural: "Lanes", Icon: "∥", Color: "cyan"}, "tasks repos", 2)

	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 120, H: 36}, s)

	// Enter goes from left list to right side, starting on propIcon (0).
	p.Do(page.Command{Name: "open"}, s) // enters right side on Git Repos
	if p.side != sideContent || p.stop != stopProps || p.propIdx != propIcon {
		t.Fatalf("after entering right side: side=%q stop=%q propIdx=%d", p.side, p.stop, p.propIdx)
	}
	// Row 0 (Icon): enter -> Prompt
	if eff := p.Do(page.Command{Name: "open"}, s); len(eff) != 1 {
		t.Fatalf("enter on Icon = %#v", eff)
	} else if _, ok := eff[0].(page.Prompt); !ok {
		t.Fatalf("enter on Icon want Prompt, got %T", eff[0])
	}
	// Row 1 (Color): j then enter -> Pick
	p.Do(page.Command{Name: "move", N: 1}, s)
	if eff := p.Do(page.Command{Name: "open"}, s); len(eff) != 1 {
		t.Fatalf("enter on Color = %#v", eff)
	} else if pk, ok := eff[0].(page.Pick); !ok || pk.Arg != "set_color" {
		t.Fatalf("enter on Color want set_color Pick, got %#v", eff[0])
	}
	// Row 2 (Opens on): j then enter -> multi-select Pick
	p.Do(page.Command{Name: "move", N: 1}, s)
	if eff := p.Do(page.Command{Name: "open"}, s); len(eff) != 1 {
		t.Fatalf("enter on Opens on = %#v", eff)
	} else if pk, ok := eff[0].(page.Pick); !ok || pk.Arg != "set_opens_on" || !pk.Many {
		t.Fatalf("enter on Opens on want Many set_opens_on Pick, got %#v", eff[0])
	}
	// Row 3 (Mode): j then enter -> ui.minor_mode.toggle
	p.Do(page.Command{Name: "move", N: 1}, s)
	if eff := p.Do(page.Command{Name: "open"}, s); len(eff) != 1 {
		t.Fatalf("enter on Mode = %#v", eff)
	} else if run, ok := eff[0].(page.Run); !ok || run.Action != "ui.minor_mode.toggle" {
		t.Fatalf("enter on Mode want ui.minor_mode.toggle, got %#v", eff[0])
	}
	// Row 4 (Tailor): j then enter -> Open tailor task
	p.Do(page.Command{Name: "move", N: 1}, s)
	if eff := p.Do(page.Command{Name: "open"}, s); len(eff) != 1 {
		t.Fatalf("enter on Tailor = %#v", eff)
	} else if f, ok := eff[0].(page.Open); !ok || f.Ref.ID != "task-tailor-repo" {
		t.Fatalf("enter on Tailor want Open task-tailor-repo, got %#v", eff[0])
	}
	// One more j moves cleanly into SHOWS UP ON (stopPages).
	p.Do(page.Command{Name: "move", N: 1}, s)
	if p.stop != stopPages {
		t.Fatalf("j past Tailor want stopPages, got %q", p.stop)
	}

	// Empty normal and own views for "lane" must be empty (not bleed shared filter bindings).
	p.Do(page.Show{Record: domain.Record{Kind: "noun", ID: "lane"}}, s)
	p.modeFilter = modeNormal
	if got := p.shownActions(); len(got) != 0 {
		t.Fatalf("empty normal view leaked bindings: %+v", got)
	}
	p.modeFilter = modeOwn
	if got := p.shownActions(); len(got) != 0 {
		t.Fatalf("empty own view leaked bindings: %+v", got)
	}
	// Multi-home "tasks repos" marks BOTH tasks and repos as home badges and preserves order when adding "config".
	homeCount := 0
	for _, pg := range p.det.pageList() {
		if pg.isHome {
			homeCount++
		}
	}
	if homeCount != 2 {
		t.Fatalf("expected 2 home badges for 'tasks repos', got %d: %+v", homeCount, p.det.pageList())
	}
	if merged := mergeOpensOnChoice("tasks repos", "config,tasks,repos"); merged != "tasks repos config" {
		t.Fatalf("mergeOpensOnChoice = %q, want %q", merged, "tasks repos config")
	}

	// Rebinding clash detection & post-write confirmation:
	p.Do(page.Show{Record: domain.Record{Kind: "noun", ID: "repo"}}, s)
	p.modeFilter = modeOwn
	p.sortMode = sortWithoutKeysFirst // selects unbound repo.status first
	// Try binding repo.status to "f" (already bound to repo.fetch in minor.repo) -> clash error, no Create!
	clashEff := p.Do(page.Command{Name: "apply_rebind", Arg: "f"}, s)
	if len(clashEff) != 1 {
		t.Fatalf("clash rebind effects = %#v", clashEff)
	}
	if st, ok := clashEff[0].(page.Status); !ok || !st.IsErr || !strings.Contains(st.Text, "already bound") {
		t.Fatalf("expected conflict error status, got %#v", clashEff[0])
	}
	// Binding to free key "z" emits ONLY Create (no premature "Bound" status), then Created emits "Bound".
	okEff := p.Do(page.Command{Name: "apply_rebind", Arg: "z"}, s)
	if len(okEff) != 1 {
		t.Fatalf("expected only Create effect before write completes, got %#v", okEff)
	}
	if _, ok := okEff[0].(page.Create); !ok {
		t.Fatalf("expected page.Create, got %T", okEff[0])
	}
	afterEff := p.Do(page.Created{Record: domain.Record{Kind: "binding", ID: "b-new"}}, s)
	if len(afterEff) != 1 {
		t.Fatalf("expected confirmation Status after Created, got %#v", afterEff)
	}
	if st, ok := afterEff[0].(page.Status); !ok || st.IsErr || !strings.Contains(st.Text, "Bound z") {
		t.Fatalf("expected 'Bound z' status after Created, got %#v", afterEff[0])
	}
}

// A dialog answers with a command of its own, and the store may have moved on since the last picture.
func TestCommandsReadTheNewestSnapshot(t *testing.T) {
	s := sampleSnap()
	p := Spec().New().(*Page)
	renderPage(p, s, 120, 36)
	noun := s.records[domain.Ref{Kind: "noun", ID: "repo"}]
	noun.Props = map[string]any{"title": "Git Repos", "plural": "Git Repos", domain.OpensOnProp: "repos tasks"}
	s.records[noun.Ref()] = noun
	s.byKind["binding"][0].Props = map[string]any{"key": "g", "mode": "minor.repo", "action": "repo.fetch", "enabled": true}
	s.epoch++
	eff := p.Do(page.Command{Name: "set_opens_on", Arg: "config,tasks,repos"}, s)
	if patch, ok := eff[0].(page.Patch); !ok || patch.Props[domain.OpensOnProp] != "repos tasks config" {
		t.Fatalf("set_opens_on lost what was saved meanwhile: %#v", eff[0])
	}
	s.byKind["binding"][0].Props = map[string]any{"key": "z", "mode": "minor.repo", "action": "repo.fetch", "enabled": true}
	s.epoch++
	if pr, ok := p.Do(page.Command{Name: "rebind"}, s)[0].(page.Prompt); !ok || pr.Initial != "z" {
		t.Fatalf("rebind starts from an old key: %#v", pr)
	}
}

type countingSnap struct {
	*fakeSnap
	loads int
}

func (c *countingSnap) Schemas() []domain.NounSchema { c.loads++; return c.fakeSnap.Schemas() }

// A forced reload reads once, without a new epoch, and reaches the rows of the right side too.
func TestForcedReloadReadsOnceAndReachesTheActions(t *testing.T) {
	s := &countingSnap{fakeSnap: sampleSnap()}
	p := Spec().New().(*Page)
	renderPage(p, s, 120, 36)
	p.side, p.stop = sideContent, stopActions
	p.Do(page.Select{Index: 2}, s)
	if at := p.Facts(s).Cursor.At; at != 2 {
		t.Fatalf("the cursor is at %d, want 2", at)
	}
	s.actions, s.loads = s.actions[:1], 0
	p.Do(page.Finished{}, s)
	if s.loads != 1 {
		t.Errorf("read %d times, want once", s.loads)
	}
	if c := p.Facts(s).Cursor; c.At != 0 || c.Size != 1 {
		t.Errorf("cursor %d of %d, want 0 of 1", c.At, c.Size)
	}
	if out := renderPage(p, s, 120, 36); strings.Contains(out, "Open repo folder") {
		t.Errorf("an action that is gone is still drawn:\n%s", out)
	}
}

// The first picture at a size is the same as the next one, whatever the size was before.
func TestFirstPictureAfterAResizeIsRight(t *testing.T) {
	s := sampleSnap()
	s.schemas[0].Also = []string{"note"}
	p := Spec().New().(*Page)
	for _, side := range []string{sideNouns, sideContent} {
		p.side = side
		for _, w := range []int{40, 160, 59, 60, 83, 84, 109, 110, 149, 150, 40, 200} {
			first := renderPage(p, s, w, 36)
			if next := renderPage(p, s, w, 36); first != next {
				t.Errorf("%s at %d changes by itself:\n%s\n---\n%s", side, w, first, next)
			}
			if has := strings.Contains(first, "also: note"); w >= 150 && !has {
				t.Errorf("%s at %d hides what fits:\n%s", side, w, first)
			}
		}
	}
}

func TestMinorModeGuardsEscAndColumnCommand(t *testing.T) {
	if Spec().KeysFirst {
		t.Fatal("nouns Spec must not set KeysFirst")
	}
	s := sampleSnap()
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 120, H: 36}, s)

	f := p.Facts(s)
	if f.Guards["side"] != sideNouns || f.Extra["nestedNav"] != "" {
		t.Fatalf("nouns side facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "inside"}, s)
	f = p.Facts(s)
	if f.Guards["side"] != sideContent || f.Guards["stop"] != stopProps || f.Extra["nestedNav"] != "true" {
		t.Fatalf("content side facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "column", N: -1}, s)
	if got := p.Facts(s).Guards["side"]; got != sideNouns {
		t.Fatalf("column -1 from props returned to %q, want %q", got, sideNouns)
	}
	p.Do(page.Command{Name: "inside"}, s)
	p.Do(page.Command{Name: "esc"}, s)
	if got := p.Facts(s).Guards["side"]; got != sideNouns {
		t.Fatalf("esc returned to %q, want %q", got, sideNouns)
	}
	if got := p.Facts(s).NewKind; got != "noun" {
		t.Fatalf("nouns NewKind = %q, want noun", got)
	}
}

func TestFactsExposeFocusedPageAndUnboundAction(t *testing.T) {
	s := sampleSnap()
	s.addRecord(domain.Record{Kind: "page", ID: "pg-repos", Props: map[string]any{
		"title": "Repo Board", "pageKind": "blocks",
		"blocks": []any{map[string]any{"type": "records", "kind": "repo"}},
	}})
	s.actions = append(s.actions, page.Action{
		ID: "repo.unbound_demo", Noun: "repo", Verb: "unbound_demo",
		Title: "Unbound demo action", Description: "Runs without a binding",
		Tier: "atomic", Mode: "minor.repo",
	})
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 120, H: 36}, s)
	p.Do(page.Command{Name: "inside"}, s)

	// On stopPages: built-in page exposes a page record, and custom page exposes the stored page record.
	p.side, p.stop, p.pageIdx = sideContent, stopPages, 0
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "page" || f.Extra["noun"] != "repo" {
		t.Fatalf("stopPages builtin focused = %v (has=%v) extra=%v, want kind=page + noun=repo", f.Focused.Ref(), f.HasFocused, f.Extra)
	}
	foundCustom := false
	for i, pb := range p.det.pageList() {
		if pb.id == domain.HomeCustomPrefix+"pg-repos" {
			foundCustom = true
			p.pageIdx = i
			f = p.Facts(s)
			if !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "page", ID: "pg-repos"}) || f.Focused.Title() != "Repo Board" {
				t.Fatalf("stopPages custom focused = %v title=%q, want page:pg-repos", f.Focused.Ref(), f.Focused.Title())
			}
		}
	}
	if !foundCustom {
		t.Fatalf("custom page pg-repos missing from pageList: %+v", p.det.pageList())
	}

	// On stopActions: unbound action exposes a verb record with action metadata and owning noun context.
	p.side, p.stop = sideContent, stopActions
	p.sortMode, p.actSort = sortWithoutKeysFirst, sortWithoutKeysFirst
	p.sync(s)
	acts := p.shownActions()
	idx := -1
	for i, a := range acts {
		if a.actionID == "repo.unbound_demo" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("unbound action missing from shownActions: %+v", acts)
	}
	p.Do(page.Select{Index: idx}, s)
	f = p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "verb" || f.Focused.ID != "repo.unbound_demo" || f.Focused.StringProp("ownerNoun") != "repo" || f.Extra["noun"] != "repo" || f.Extra["action"] != "repo.unbound_demo" {
		t.Fatalf("unbound action focused = %v props=%v extra=%v", f.Focused.Ref(), f.Focused.Props, f.Extra)
	}
}

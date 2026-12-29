package data

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type scopedDataWorld struct {
	explorerWorld
	settings []domain.Record
	projects map[domain.Ref][]domain.Record
}

func (w scopedDataWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == "setting" {
		return slices.Values(w.settings)
	}
	return slices.Values(w.recs[kind])
}

func (w scopedDataWorld) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range w.recs[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}

func (w scopedDataWorld) Latest(kind string, _ int) []domain.Record { return w.recs[kind] }
func (w scopedDataWorld) Projects(ref domain.Ref) []domain.Record   { return w.projects[ref] }
func (w scopedDataWorld) LinkedTasks(domain.Ref) []string           { return nil }

func TestDataActiveScopeFiltersDomainNounsKeepsConfigNounsAndDrawsNonFocusBadge(t *testing.T) {
	exemptKinds := []string{
		"scope", "setting", "noun", "view", "mode", "binding",
		"theme", "harness", "profile", "filter_mode", "prompt", "verb",
	}

	schemas := []domain.NounSchema{
		{
			Kind: "task", LabelProp: "title", Icon: "☑", Color: "blue",
			ParentProp: "parentId", Columns: []string{"title", "status"},
		},
	}
	recs := map[string][]domain.Record{
		"task": {
			{Kind: "task", ID: "t-in", Props: map[string]any{"title": "Scoped Task", "status": "in_progress", "projectId": "proj-1"}},
			{Kind: "task", ID: "t-out", Props: map[string]any{"title": "Other Task", "status": "todo", "projectId": "proj-2"}},
		},
	}
	for _, k := range exemptKinds {
		schemas = append(schemas, domain.NounSchema{Kind: k, LabelProp: "title", Icon: "⚙", Color: "cyan", Columns: []string{"title"}})
		recs[k] = []domain.Record{
			{Kind: k, ID: k + "-1", Props: map[string]any{"title": k + " one", "projectId": "proj-unrelated"}},
			{Kind: k, ID: k + "-2", Props: map[string]any{"title": k + " two"}},
		}
	}
	// Replace "scope" records with two real scopes (one active, one inactive) to confirm BOTH remain visible!
	recs["scope"] = []domain.Record{
		{
			Kind: "scope", ID: "sc-main",
			Props: map[string]any{
				"title":      "Project One",
				"icon":       "◎",
				"color":      "violet",
				"projectIds": []any{"proj-1"},
				"active":     true,
			},
		},
		{
			Kind: "scope", ID: "sc-other",
			Props: map[string]any{
				"title":      "Project Two",
				"projectIds": []any{"proj-2"},
				"active":     false,
			},
		},
	}

	s := scopedDataWorld{
		explorerWorld: explorerWorld{
			schemas: schemas,
			recs:    recs,
			flags:   map[string]bool{"ui.scope_enabled": true},
		},
		settings: []domain.Record{
			{Kind: "setting", ID: "scope.active", Props: map[string]any{"value": "sc-main"}},
		},
	}

	p := Spec().New()
	p.Do(Table(), s)

	// 1. Domain noun ("task") is filtered by active scope: only t-in remains.
	if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "t-in" {
		t.Fatalf("scoped task table = size:%d focused:%s, want size:1 focused:t-in", f.Cursor.Size, f.Focused.ID)
	}

	// 2. Every config/meta noun stays 100% UNFILTERED so users can always inspect & edit scopes and system nouns!
	for idx, k := range exemptKinds {
		p.Do(Noun(idx+1), s)
		if got := p.Facts(s).Cursor.Size; got != 2 {
			t.Fatalf("exempt noun %q was filtered: got %d records, want 2", k, got)
		}
	}

	// 3. Draw header badge on task noun: shows "◎ Project One" with pal.Violet, NEVER pal.Focus/pal.FocusBg when unfocused!
	p.Do(Noun(0), s) // back to task
	p.Do(page.Command{Name: "nouns"}, s)
	pal := render.DefaultPalette()
	const w, h = 130, 22
	sc := render.NewScreen(w, h)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)

	txt := renderText(sc)
	if !strings.Contains(txt, "◎ Project One") {
		t.Fatalf("expected active scope badge in Data header:\n%s", txt)
	}
	sideW, _, _ := split(w, h)
	tblX := sideW + 2
	foundViolet := false
	for x := tblX; x < w; x++ {
		c := sc.CellAt(x, 1)
		if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
			t.Fatalf("data header scope badge must never use Focus colors when table unfocused at x=%d: %+v", x, c)
		}
		if c.BG == pal.Violet {
			foundViolet = true
		}
	}
	if !foundViolet {
		t.Fatalf("expected Data header scope badge to paint with pal.Violet")
	}

	// 4. Opt-out via ui.scope_enabled=false restores both tasks and hides the scope badge!
	s.flags["ui.scope_enabled"] = false
	p.Do(Table(), s)
	if got := p.Facts(s).Cursor.Size; got != 2 {
		t.Fatalf("opt-out task count = %d, want 2", got)
	}
	scOff := render.NewScreen(w, h)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: scOff, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	if strings.Contains(renderText(scOff), "◎ Project One") {
		t.Fatalf("opt-out must hide Data scope badge")
	}
}

func TestDataSettleWiresScrolloffToNounsAndRows(t *testing.T) {
	s, p := world{n: 50}, Spec().New()
	p.Do(page.Settle{W: 100, H: 20, Scrolloff: 3}, s)
	dp := p.(*Page)
	if dp.rows.Scrolloff() != 3 {
		t.Fatalf("expected rows scrolloff=3, got %d", dp.rows.Scrolloff())
	}
	// Verify nouns host honors scrolloff=3: with Scrolloff=0, cursor 4 fits on page 0 (ViewTop=0);
	// with Scrolloff=3, ViewTop shifts down to preserve margin below cursor 4.
	emptySchemas := treeWorld{recs: map[string][]domain.Record{}}
	pNoMargin, pMargin := Spec().New(), Spec().New()
	pNoMargin.Do(page.Select{Index: 4}, emptySchemas)
	pNoMargin.Do(page.Settle{W: 80, H: 10, Scrolloff: 0}, emptySchemas)
	pMargin.Do(page.Select{Index: 4}, emptySchemas)
	pMargin.Do(page.Settle{W: 80, H: 10, Scrolloff: 3}, emptySchemas)
	if pNoMargin.Facts(emptySchemas).Cursor.ViewTop != 0 || pMargin.Facts(emptySchemas).Cursor.ViewTop == 0 {
		t.Fatalf("expected nouns scrolloff=3 to shift ViewTop above 0, got noMargin=%d margin=%d",
			pNoMargin.Facts(emptySchemas).Cursor.ViewTop, pMargin.Facts(emptySchemas).Cursor.ViewTop)
	}
}

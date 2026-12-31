package qareview

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type fakeSnap struct {
	page.Snapshot
	recs   []domain.Record
	search string
}

func (f fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range f.recs {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}

func (f fakeSnap) Find(kind, query string) []domain.Record {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []domain.Record
	for _, r := range f.recs {
		if r.Kind != kind || r.BoolProp("archived") {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(r.Title()+" "+r.StringProp("steps")+" "+r.StringProp("category")), q) {
			out = append(out, r)
		}
	}
	return out
}

func (f fakeSnap) Search() string                    { return f.search }
func (f fakeSnap) Flag(_ string, fallback bool) bool { return fallback }

func seedSnap() fakeSnap {
	return fakeSnap{
		recs: []domain.Record{
			{ID: "qa-1", Kind: recordKind, Props: map[string]any{
				"title": "New Prompt Launch Form", "category": "forms", "status": "pending",
				"actionId": "prompt.new", "order": 10, "steps": "1. Open prompt.new\n2. Check styling",
				"expected": "Polished modal renders cleanly.",
			}},
			{ID: "qa-2", Kind: recordKind, Props: map[string]any{
				"title": "Pane Picker Status", "category": "pickers", "status": "approved",
				"actionId": "pane.send", "order": 20, "steps": "1. Open pane.send",
				"expected": "Live panes show status badges.",
			}},
		},
	}
}

func TestQAReviewSideNavApproveRejectAndOpenScreen(t *testing.T) {
	s := seedSnap()
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, s)

	nav := p.SideNav(s)
	if len(nav.Sections) != 2 {
		t.Fatalf("SideNav sections = %d, want 2", len(nav.Sections))
	}
	if nav.Sections[0].Items[0].ID != "qa:qa-1" || !nav.Sections[0].Items[0].Active {
		t.Fatalf("unexpected first side nav item: %+v", nav.Sections[0].Items[0])
	}

	// Open screen runs the linked actionId.
	effs := p.Do(page.Command{Name: "open_screen"}, s)
	if !slices.ContainsFunc(effs, func(e page.Effect) bool {
		r, ok := e.(page.Run)
		return ok && r.Action == "prompt.new"
	}) {
		t.Fatalf("open_screen did not emit page.Run(prompt.new): %+v", effs)
	}

	// Approve patches status=approved.
	effs = p.Do(page.Command{Name: "approve"}, s)
	if !slices.ContainsFunc(effs, func(e page.Effect) bool {
		pt, ok := e.(page.Patch)
		return ok && pt.Ref.ID == "qa-1" && pt.Props["status"] == domain.QAReviewApproved
	}) {
		t.Fatalf("approve did not emit status=approved patch: %+v", effs)
	}

	// Selecting via SideNav switches the focused screen, and Reject sets rejected.
	p.Do(page.SideNavSelect{ID: "qa:qa-2"}, s)
	effs = p.Do(page.Command{Name: "reject"}, s)
	if !slices.ContainsFunc(effs, func(e page.Effect) bool {
		pt, ok := e.(page.Patch)
		return ok && pt.Ref.ID == "qa-2" && pt.Props["status"] == domain.QAReviewRejected
	}) {
		t.Fatalf("reject did not emit status=rejected patch: %+v", effs)
	}

	// Renders cleanly with inner left nav when unified side nav is absent.
	sc := render.NewScreen(140, 40)
	sc.BeginFrame(render.DefaultPalette().Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 140, H: 40}, Palette: render.DefaultPalette(), Live: true}, s)
	var b strings.Builder
	for y := range 40 {
		for x := range 140 {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	out := b.String()
	for _, want := range []string{"QA Review", "SCREENS TO REVIEW", "WHAT TO TEST", "Open Screen", "Approve", "Reject", "1. Open pane.send", "TOTAL", "APPROVED"} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered screen missing %q:\n%s", want, out)
		}
	}

	// Verify declarative hit zones for filter chips (including empty ID for All), actions, and rail items.
	wantHit := func(kind, id string) bool {
		for y := range 40 {
			for x := range 140 {
				for _, z := range sc.HitsAt(x, y) {
					if z.Kind == kind && z.ID == id && z.Rect.W > 0 && z.Rect.H > 0 {
						return true
					}
				}
			}
		}
		return false
	}
	for _, tc := range [][2]string{
		{"qa_filter", ""},
		{"qa_filter", domain.QAReviewPending},
		{"qa_filter", domain.QAReviewApproved},
		{"qa_action", "open_screen"},
		{"qa_action", "approve"},
		{"qa_item", "qa-1"},
		{"qa_item", "qa-2"},
	} {
		if !wantHit(tc[0], tc[1]) {
			t.Fatalf("missing hit zone kind=%q id=%q", tc[0], tc[1])
		}
	}
}

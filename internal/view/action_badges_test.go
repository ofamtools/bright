package view

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type flagSource struct {
	fake
	flags map[string]bool
}

func (s flagSource) Flag(setting string, fallback bool) bool {
	if v, ok := s.flags[setting]; ok {
		return v
	}
	return fallback
}

func TestActionBadgesBindFocusHitZonesAndOptOut(t *testing.T) {
	rec := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Ship badges", "status": "todo", "path": "/tmp/demo"}}

	// Default (ui.action_badges = true): record.hero binds universal focusable action badges.
	b := For(fake{}, rec, "show", "record.show", domain.Facts{Page: "show", FocusedKind: "task", FocusedID: "t1", HasFocus: true})
	if b.Problem() != "" {
		t.Fatalf("record.show problem: %s", b.Problem())
	}
	if b.HeadActions() < 7 {
		t.Fatalf("record.show HeadActions = %d, want >= 7", b.HeadActions())
	}
	if act, _, row, ok := b.Action(0); !ok || act != "record.set" || row != -1 {
		t.Fatalf("Action(0) = (%q, row=%d, ok=%v), want record.set in head", act, row, ok)
	}

	// Unfocused buttons must never use pal.Focus, and each button registers a clickable HitZone.
	pal := render.DefaultPalette()
	scr := render.NewScreen(120, 20)
	scr.BeginFrame(pal.Bg)
	b.Draw(Frame{Screen: scr, Area: render.Rect{X: 4, Y: 0, W: 104, H: 20}, Palette: pal, Live: true})

	hit, ok := scr.FindHit("page", "action", "record.set", 0)
	if !ok || hit.Rect.W <= 0 || hit.Rect.H != 1 {
		t.Fatalf("missing action HitZone for record.set: ok=%v hit=%+v", ok, hit)
	}
	for x := hit.Rect.X; x < hit.Rect.X+hit.Rect.W; x++ {
		cell := scr.CellAt(x, hit.Rect.Y)
		if cell.FG == pal.Focus || cell.BG == pal.Focus {
			t.Fatalf("unfocused action badge at (%d,%d) used pal.Focus", x, hit.Rect.Y)
		}
	}

	// Focused action badge uses pal.Focus exclusively for focus chrome (pal.Bg on pal.Focus, bold)
	// and paints the left focus accent bar.
	scrFocused := render.NewScreen(120, 20)
	scrFocused.BeginFrame(pal.Bg)
	b.Draw(Frame{
		Screen:  scrFocused,
		Area:    render.Rect{X: 4, Y: 0, W: 104, H: 20},
		Palette: pal,
		Actions: ActionFocus{Active: true, Index: 1},
	})
	hit1, ok := scrFocused.FindHit("page", "action", "project.assign", 1)
	if !ok {
		t.Fatalf("missing action HitZone for focused badge 1")
	}
	mid := scrFocused.CellAt(hit1.Rect.X+1, hit1.Rect.Y)
	if mid.BG != pal.Focus || mid.FG != pal.Bg || mid.Attrs&vt.AttrBold == 0 {
		t.Fatalf("focused action badge cell = (FG:%x BG:%x Attrs:%x), want Bg on Focus bold", uint32(mid.FG), uint32(mid.BG), uint32(mid.Attrs))
	}
	bar := scrFocused.CellAt(3, hit1.Rect.Y)
	if bar.Rune != '▌' || bar.FG != pal.Focus || bar.BG != pal.FocusBg {
		t.Fatalf("action bar left accent = %+v, want ▌ Focus on FocusBg", bar)
	}

	// Opt-out (ui.action_badges = false): zero head action badges, falls back to muted hints.
	offSrc := flagSource{flags: map[string]bool{"ui.action_badges": false}}
	bOff := For(offSrc, rec, "show", "record.show", domain.Facts{})
	if bOff.HeadActions() != 0 {
		t.Fatalf("ui.action_badges=false HeadActions = %d, want 0", bOff.HeadActions())
	}

	// Noun-specific Show views also bind action badges cleanly without errors.
	for _, tc := range []struct {
		viewID, kind, firstAction string
	}{
		{"task.show", "task", "task.cycle_status"},
		{"repo.show", "repo", "repo.sync"},
		{"worktree.show", "worktree", "dir.open_files"},
		{"file.show", "file", "file.edit"},
	} {
		r := domain.Record{Kind: tc.kind, ID: "r1", Props: map[string]any{"title": "Sample", "path": "/tmp/sample"}}
		bv := For(fake{}, r, "show", tc.viewID, domain.Facts{})
		if bv.Problem() != "" {
			t.Errorf("%s problem: %s", tc.viewID, bv.Problem())
		}
		if bv.HeadActions() == 0 {
			t.Errorf("%s bound 0 head action badges", tc.viewID)
			continue
		}
		if act, _, _, _ := bv.Action(0); act != tc.firstAction {
			t.Errorf("%s Action(0) = %q, want %q", tc.viewID, act, tc.firstAction)
		}
	}
}

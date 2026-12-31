package sandbox

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/page/sandbox/basekeys"
	"ofam.dev/mabuchii/internal/page/sandbox/keyboxes"
	"ofam.dev/mabuchii/internal/page/sandbox/keyfmt"
	"ofam.dev/o-tui/value"
)

type tabSpec struct {
	id, label, short string
	idx, count       int
}

var listFilters = []struct{ id, label string }{
	{"all", "All"}, {"free", "Free / Safe"}, {"used", "Used / Bound"}, {"issues", "Issues"},
}

func (p *Page) inKeyboxGrid(s page.Snapshot) bool {
	return !p.capturing && p.activeView(s) == 1 && (s == nil || s.Flag(settingKeyboxGrid, true))
}

func (p *Page) gridViewportSize() (w, h int) {
	sw, sh := p.host.Size()
	if sw <= 0 {
		sw = 120
	}
	if sh <= 0 {
		sh = 30
	}
	inspH := 6
	if sh >= 24 {
		inspH = 7
	}
	return max(8, sw-6), max(3, sh-5-inspH)
}

func (p *Page) gridLayout(s page.Snapshot) keyboxes.GridLayout {
	w, _ := p.gridViewportSize()
	return keyboxes.ComputeLayout(keyboxes.BuildCardsWithMods(audit.LoadBindings(s), p.simContext(), p.gridFilter, p.gridMods, queryOf(s)), w)
}

func (p *Page) handleClick(in page.Click, s page.Snapshot) ([]page.Effect, bool) {
	switch in.Kind {
	case "sandbox_tab":
		return p.selectTab(in.ID, in.Index, s), true
	case "sandbox_mod":
		if !p.inKeyboxGrid(s) {
			return nil, true
		}
		if bit, ok := keyboxes.ModByID(in.ID); ok {
			p.gridMods ^= bit
			p.gridPillIdx, p.gridScrollY = 0, 0
			lbl := cmp.Or(p.gridMods.Display(), "none (a-z / A-Z)")
			return []page.Effect{page.Status{Text: "Modifiers -> " + lbl}}, true
		}
		return nil, true
	case "sandbox_filter":
		return p.selectFilterChip(in.ID, in.Index, s), true
	case "keybox_pill":
		if !p.inKeyboxGrid(s) {
			return nil, true
		}
		lay := p.gridLayout(s)
		_, vh := p.gridViewportSize()
		idx := lay.ClampFocus(in.Index)
		if in.ID != "" {
			if found, ok := lay.FindPillByKey(in.ID); ok {
				idx = found
			}
		}
		p.gridPillIdx = idx
		p.gridScrollY = lay.EnsureVisible(p.gridScrollY, vh, idx)
		if in.Double {
			return p.bindSelected(s, true), true
		}
		if pp, ok := lay.FocusedPill(idx); ok {
			return []page.Effect{page.Status{Text: fmt.Sprintf("%s · %s (enter/b or double-click to bind)", pp.Pill.Key, pp.Pill.Summary)}}, true
		}
		return nil, true
	case "keybox_card":
		if !p.inKeyboxGrid(s) {
			return nil, true
		}
		lay := p.gridLayout(s)
		_, vh := p.gridViewportSize()
		if idx, ok := lay.CardFirstPill(in.Index); ok {
			p.gridPillIdx = idx
			p.gridScrollY = lay.EnsureVisible(p.gridScrollY, vh, idx)
		}
		return nil, true
	case "row":
		if p.inKeyboxGrid(s) {
			lay := p.gridLayout(s)
			_, vh := p.gridViewportSize()
			p.gridPillIdx = lay.ClampFocus(in.Index)
			p.gridScrollY = lay.EnsureVisible(p.gridScrollY, vh, p.gridPillIdx)
			if in.Double {
				return p.bindSelected(s, true), true
			}
			return nil, true
		}
		return nil, p.noRows(s)
	}
	return nil, true
}

func (p *Page) selectTab(id string, idx int, s page.Snapshot) []page.Effect {
	target := -1
	for _, tb := range p.tabSpecs(s) {
		if (id != "" && tb.id == id) || (id == "" && tb.idx == idx) {
			target = tb.idx
			break
		}
	}
	if target < 0 || target >= p.viewCount(s) {
		return nil
	}
	p.capturing, p.escPending, p.view, p.gridPillIdx, p.gridScrollY = false, false, target, 0, 0
	p.host.Reset()
	names := []string{"Capture / History", "Key Boxes", "Action View", "Base Bindings (0 Minor)", "Minor Modes & Overlaps"}
	return []page.Effect{page.Status{Text: "Sandbox view -> " + names[p.view]}}
}

func (p *Page) selectFilterChip(id string, idx int, s page.Snapshot) []page.Effect {
	if p.inKeyboxGrid(s) {
		f, ok := keyboxes.FilterByID(id)
		if !ok && idx >= 0 && idx < int(keyboxes.FilterCount) {
			f, ok = keyboxes.Filter(idx), true
		}
		if !ok {
			return nil
		}
		if p.gridFilter == f {
			f = keyboxes.FilterAll
		}
		p.gridFilter, p.gridPillIdx, p.gridScrollY = f, 0, 0
		return []page.Effect{page.Status{Text: "Key Boxes filter -> " + keyboxes.FilterLabel(p.gridFilter)}}
	}
	for i, sp := range listFilters {
		if sp.id == id || (id == "" && i == idx) {
			p.filter = i
			p.host.Reset()
			return []page.Effect{page.Status{Text: "Filter -> " + sp.label}}
		}
	}
	return nil
}

func (p *Page) moveGridPill(s page.Snapshot, dx, dy int) []page.Effect {
	lay := p.gridLayout(s)
	if len(lay.Pills) == 0 {
		return nil
	}
	_, vh := p.gridViewportSize()
	if dx != 0 {
		p.gridPillIdx = lay.StepHorizontal(p.gridPillIdx, dx)
	}
	if dy != 0 {
		p.gridPillIdx = lay.StepVertical(p.gridPillIdx, dy)
	}
	p.gridScrollY = lay.EnsureVisible(p.gridScrollY, vh, p.gridPillIdx)
	if pp, ok := lay.FocusedPill(p.gridPillIdx); ok {
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s · %s", pp.Pill.Key, pp.Pill.Summary)}}
	}
	return nil
}

func (p *Page) jumpGridCard(s page.Snapshot, delta int) []page.Effect {
	lay := p.gridLayout(s)
	if len(lay.Pills) == 0 {
		return nil
	}
	_, vh := p.gridViewportSize()
	p.gridPillIdx = lay.StepCard(p.gridPillIdx, delta)
	p.gridScrollY = lay.EnsureVisible(p.gridScrollY, vh, p.gridPillIdx)
	if pp, ok := lay.FocusedPill(p.gridPillIdx); ok {
		c := lay.Cards[pp.Pill.CardIdx].Card
		lbl := c.Title
		if c.Prefix != "" {
			lbl = "Prefix " + c.Prefix
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s · %s", lbl, pp.Pill.Key)}}
	}
	return nil
}

func (p *Page) tabSpecs(s page.Snapshot) []tabSpec {
	all := audit.LoadBindings(s)
	tabs := []tabSpec{
		{id: "capture", label: "Capture", short: "Cap", idx: 0, count: len(p.history)},
		{id: "boxes", label: "Key Boxes", short: "Boxes", idx: 1, count: keyboxes.OpenCount(all, p.simContext())},
		{id: "actions", label: "Actions", short: "Acts", idx: 2, count: len(audit.BuildActionRows(s, all))},
	}
	if p.viewCount(s) >= 5 {
		baseCnt, minorCnt := 0, 0
		for _, b := range all {
			if !b.Enabled {
				continue
			}
			if basekeys.IsBaseMode(b.Mode) {
				baseCnt++
			} else if strings.HasPrefix(b.Mode, "minor.") {
				minorCnt++
			}
		}
		tabs = append(tabs,
			tabSpec{id: "base", label: "Base Bindings", short: "Base", idx: 3, count: baseCnt},
			tabSpec{id: "minor", label: "Minor Modes", short: "Minor", idx: 4, count: minorCnt},
		)
	}
	return tabs
}

func (p *Page) paintTabs(at declarative.Place) {
	sc, pal, r := at.Canvas.Screen, at.Canvas.Palette, at.Rect
	if sc == nil || r.W < 8 || r.H < 1 {
		return
	}
	x, y, maxX := r.X, r.Y, r.X+r.W
	modeLabel, modeBg := "◆ BROWSE", pal.Accent
	if p.capturing {
		modeLabel, modeBg = "● CAPTURE", pal.Emerald
		if p.escPending {
			modeLabel, modeBg = "● CAPTURE · esc/ctrl+g", pal.Amber
		}
	}
	x = sc.DrawBadge(x, y, maxX, modeLabel, pal.Bg, modeBg, true) + 2

	active := p.activeView(at.Snapshot)
	if p.capturing {
		active = 0
	}
	compact := r.W < 96
	for _, tb := range p.tabSpecs(at.Snapshot) {
		if x >= maxX-2 {
			break
		}
		lbl := tb.label
		if compact {
			lbl = tb.short
		}
		text := fmt.Sprintf("%s (%d)", lbl, tb.count)
		fg, bg, bold := pal.TextDim, pal.Surface, false
		if tb.idx == active {
			fg, bg, bold = pal.Bg, pal.Cyan, true
			if p.capturing && tb.idx == 0 {
				bg = pal.Emerald
			}
		}
		x = sc.DrawBadgeHitZone(x, y, maxX, text, fg, bg, bold, "page", "sandbox_tab", tb.id, tb.idx) + 1
	}
}

func (p *Page) paintFilters(at declarative.Place) {
	sc, pal, r := at.Canvas.Screen, at.Canvas.Palette, at.Rect
	if sc == nil || r.W < 8 || r.H < 1 {
		return
	}
	s, x, y, maxX := at.Snapshot, r.X, r.Y, r.X+r.W
	if p.capturing {
		x = sc.DrawTruncated(x, y, maxX-x, fmt.Sprintf("%d/%d keys", len(p.history), maxHistory), pal.Muted, pal.Bg, 0) + 2
		if sim := p.simLabel(); sim != "" && x < maxX-4 {
			x = sc.DrawBadge(x, y, maxX, sim, pal.Violet, pal.SurfaceHi, false) + 1
		}
		if x < maxX-4 {
			sc.DrawTruncated(x, y, maxX-x, "Press ANY key to inspect · esc esc or ctrl+g to browse", pal.Muted, pal.Bg, 0)
		}
		return
	}
	if p.inKeyboxGrid(s) {
		x = sc.DrawTruncated(x, y, maxX-x, "Mod:", pal.Muted, pal.Bg, 0) + 1
		for i, ms := range keyboxes.ModSpecs() {
			if x >= maxX-2 {
				break
			}
			active := p.gridMods&ms.Bit != 0
			fg, bg, bold := pal.TextDim, pal.Surface, false
			if active {
				fg, bg, bold = pal.Bg, pal.Amber, true
			}
			x = sc.DrawBadgeHitZone(x, y, maxX, ms.Label, fg, bg, bold, "page", "sandbox_mod", ms.ID, i) + 1
		}
		if x < maxX-4 {
			x = sc.DrawTruncated(x, y, maxX-x, "│", pal.Border, pal.Bg, 0) + 1
		}
		for i, sp := range keyboxes.Filters() {
			if x >= maxX-2 {
				break
			}
			x = sc.DrawFilterChipHitZone(x, y, maxX, sp.Label, p.gridFilter == sp.Filter, pal, "page", "sandbox_filter", sp.ID, i) + 1
		}
	} else if p.activeView(s) > 0 {
		for i, sp := range listFilters {
			if x >= maxX-2 {
				break
			}
			x = sc.DrawFilterChipHitZone(x, y, maxX, sp.label, p.filter == i, pal, "page", "sandbox_filter", sp.id, i) + 1
		}
	}
	if q := queryOf(s); q != "" && x < maxX-4 {
		x = sc.DrawBadge(x, y, maxX, "/ "+q, pal.Amber, pal.SurfaceHi, true) + 1
	}
	if sim := p.simLabel(); sim != "" && x < maxX-4 {
		x = sc.DrawBadge(x, y, maxX, sim, pal.Violet, pal.SurfaceHi, false) + 1
	}
	if p.inKeyboxGrid(s) {
		lay := p.gridLayout(s)
		_, vh := p.gridViewportSize()
		if lay.TotalH > vh {
			top := lay.ClampScroll(p.gridScrollY, vh)
			sc.DrawScrollBadge(maxX, y, top, min(vh, lay.TotalH-top), lay.TotalH, pal, pal.Bg)
			return
		}
		if x < maxX-8 {
			sc.DrawTruncated(x+1, y, maxX-x-1, "h/j/k/l move · {/} card · enter/b bind · f filter · / search", pal.Muted, pal.Bg, 0)
		}
		return
	}
	if x < maxX-8 {
		sc.DrawTruncated(x+1, y, maxX-x-1, "tab view · f filter · / search · enter/b bind · u toggle · x unbind · R reset", pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) paintLegend(at declarative.Place) {
	keyboxes.DrawLegend(at.Canvas.Screen, at.Rect, at.Canvas.Palette, p.gridFilter)
}

func (p *Page) paintKeyboxGrid(at declarative.Place) {
	s := at.Snapshot
	lay := keyboxes.ComputeLayout(keyboxes.BuildCardsWithMods(audit.LoadBindings(s), p.simContext(), p.gridFilter, p.gridMods, queryOf(s)), at.Rect.W)
	keyboxes.Render(at.Canvas.Screen, at.Rect, at.Canvas.Palette, lay, p.gridPillIdx, p.gridScrollY, at.Canvas.Live, p.gridFilter, queryOf(s))
}

func (p *Page) readKeyboxGrid(s page.Snapshot) declarative.Reading {
	return declarative.Reading{Values: func() []value.Field {
		all := audit.LoadBindings(s)
		lay := p.gridLayout(s)
		title := fmt.Sprintf(" Key Boxes · %s (%d cards · %d keys) ", keyboxes.FilterLabel(p.gridFilter), len(lay.Cards), len(lay.Pills))
		out := []value.Field{
			declarative.Flag("capturing", false), declarative.Flag("escPending", false),
			declarative.Flag("keyboxGrid", true),
			declarative.Flag("showColorLegend", s == nil || s.Flag(settingColorLegend, true)),
			declarative.Text("inspTitle", title),
			declarative.Text("inspLbl0", "Key"), declarative.Text("inspLbl1", "Simulate"),
			declarative.Text("inspLbl2", "Actions"), declarative.Text("inspLbl3", "Bindings"),
		}
		pp, ok := lay.FocusedPill(p.gridPillIdx)
		if !ok {
			msg := "No key pills in current view · press f to switch filter or esc to clear search"
			if p.gridFilter == keyboxes.FilterClashes {
				msg = "✓ Zero clashes or prefix occlusions"
			}
			return append(out, declarative.Flag("hasGridPill", false),
				declarative.Toned("inspRaw", msg, "muted"),
				declarative.Toned("inspDetails", "Click any filter chip above or press f / tab to switch views", "dim"))
		}
		card := lay.Cards[pp.Pill.CardIdx].Card
		cardLabel := card.Title
		if card.Prefix != "" {
			cardLabel = "Prefix " + card.Prefix
		}
		ev := audit.Simulate(all, pp.Pill.Key, p.simContext())
		out = append(out,
			declarative.Flag("hasGridPill", true), declarative.Text("inspKey", pp.Pill.Key),
			declarative.Text("inspTs", cardLabel+" · "+pp.Pill.Summary),
			declarative.Toned("inspRaw", ev.StatusText, audit.EvalTone(ev)),
			declarative.Toned("inspDetails", fmt.Sprintf("Context %s · h/j/k/l move · {/} card · enter/b bind · u toggle · x unbind · R reset", cmp.Or(p.simLabel(), "all")), "dim"),
		)
		matches := keyfmt.MatchBindings(s, pp.Pill.Key)
		if len(matches) == 0 {
			return append(out, declarative.Flag("hasB0", true),
				declarative.Toned("bind0", "✦ AVAILABLE slot — press Enter, b, or double-click to bind "+pp.Pill.Key, "emerald"))
		}
		for i := 0; i < len(matches) && i < 2; i++ {
			out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", i), true), keyfmt.BindingLineWords(fmt.Sprintf("bind%d", i), matches[i]))
		}
		return out
	}}
}

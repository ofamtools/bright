package sandbox

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/page/sandbox/basekeys"
	"ofam.dev/mabuchii/internal/page/sandbox/keyboxes"
	"ofam.dev/mabuchii/internal/page/sandbox/keyfmt"
	"ofam.dev/o-tui/value"
)

var listFilters = []keyboxes.ListFilterItem{
	{ID: "all", Label: "All"}, {ID: "free", Label: "Free / Safe"}, {ID: "used", Label: "Used / Bound"}, {ID: "issues", Label: "Issues"},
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
	return keyboxes.ComputeLayout(keyboxes.BuildCardsWithReserved(audit.LoadBindings(s), p.simContext(), p.gridFilter, p.gridMods, queryOf(s), reservedTermKeys(s)), w)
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
	case "sandbox_cycle":
		return p.handleCommand(page.Command{Name: in.ID}, s), true
	case "sandbox_sim":
		switch in.ID {
		case "mode":
			return p.handleCommand(page.Command{Name: "sim_mode"}, s), true
		case "page":
			return p.handleCommand(page.Command{Name: "sim_page"}, s), true
		case "noun":
			return p.handleCommand(page.Command{Name: "sim_noun"}, s), true
		}
		return nil, true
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
		if (id != "" && tb.ID == id) || (id == "" && tb.Idx == idx) {
			target = tb.Idx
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
		if sp.ID == id || (id == "" && i == idx) {
			p.filter = i
			p.host.Reset()
			return []page.Effect{page.Status{Text: "Filter -> " + sp.Label}}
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

func (p *Page) tabSpecs(s page.Snapshot) []keyboxes.TabItem {
	all := audit.LoadBindings(s)
	tabs := []keyboxes.TabItem{
		{ID: "capture", Label: "Capture", Short: "Cap", Idx: 0, Count: len(p.history)},
		{ID: "boxes", Label: "Key Boxes", Short: "Boxes", Idx: 1, Count: keyboxes.OpenCount(all, p.simContext())},
		{ID: "actions", Label: "Actions", Short: "Acts", Idx: 2, Count: len(audit.BuildActionRows(s, all))},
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
			keyboxes.TabItem{ID: "base", Label: "Base Bindings", Short: "Base", Idx: 3, Count: baseCnt},
			keyboxes.TabItem{ID: "minor", Label: "Minor Modes", Short: "Minor", Idx: 4, Count: minorCnt},
		)
	}
	return tabs
}

func (p *Page) paintTabs(at declarative.Place) {
	pal := at.Canvas.Palette
	modeLabel, modeBg := "◆ BROWSE", pal.Accent
	active := p.activeView(at.Snapshot)
	if p.capturing {
		active, modeLabel, modeBg = 0, "● CAPTURE", pal.Emerald
		if p.escPending {
			modeLabel, modeBg = page.JoinHints("● CAPTURE", page.JoinKeys("/", "esc", defaultCaptureExitKey)), pal.Amber
		}
	}
	keyboxes.DrawTabs(at.Canvas.Screen, at.Rect, pal, at.Snapshot, p.tabSpecs(at.Snapshot), active, p.capturing, modeLabel, modeBg)
}

func (p *Page) paintFilters(at declarative.Place) {
	s := at.Snapshot
	inGrid := p.inKeyboxGrid(s)
	top, vh, totalH := 0, 0, 0
	if inGrid {
		lay := p.gridLayout(s)
		_, vh = p.gridViewportSize()
		top, totalH = lay.ClampScroll(p.gridScrollY, vh), lay.TotalH
	}
	keyboxes.DrawFilters(at.Canvas.Screen, at.Rect, at.Canvas.Palette, keyboxes.FilterBar{
		Snapshot: s, Capturing: p.capturing, CaptureCount: len(p.history), CaptureMax: maxHistory,
		CapturePrompt: page.JoinHints("Press ANY key to inspect", page.HintWith(" or ", "to browse", "esc esc", defaultCaptureExitKey)),
		InGrid:        inGrid, ActiveView: p.activeView(s), GridMods: p.gridMods, GridFilter: p.gridFilter,
		ListFilter: p.filter, ListFilters: listFilters, Query: queryOf(s),
		Sim: p.simContext(), SimLabel: p.simLabel(), ScrollTop: top, ScrollViewH: vh, ScrollTotalH: totalH,
	})
}

func (p *Page) paintLegend(at declarative.Place) {
	keyboxes.DrawLegend(at.Canvas.Screen, at.Rect, at.Canvas.Palette, p.gridFilter)
}

func (p *Page) paintKeyboxGrid(at declarative.Place) {
	s := at.Snapshot
	lay := keyboxes.ComputeLayout(keyboxes.BuildCardsWithReserved(audit.LoadBindings(s), p.simContext(), p.gridFilter, p.gridMods, queryOf(s), reservedTermKeys(s)), at.Rect.W)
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
		inspRaw := declarative.Toned("inspRaw", ev.StatusText, audit.EvalTone(ev))
		if pp.Pill.TermReserved != nil {
			if ev.Winner == nil && len(ev.SubChords) == 0 {
				inspRaw = declarative.Toned("inspRaw", "⚠ "+keymap.TermKeyWarningFor(pp.Pill.Key, *pp.Pill.TermReserved), "amber")
			} else {
				inspRaw = declarative.Words("inspRaw",
					declarative.Word{Text: ev.StatusText, Tone: audit.EvalTone(ev)},
					declarative.Word{Text: " · ", Tone: "muted"},
					declarative.Word{Text: "⚠ " + keymap.TermKeyReason(*pp.Pill.TermReserved), Tone: "amber", Bold: true},
				)
			}
		}
		out = append(out,
			declarative.Flag("hasGridPill", true), declarative.Text("inspKey", pp.Pill.Key),
			declarative.Text("inspTs", cardLabel+" · "+pp.Pill.Summary),
			inspRaw,
			declarative.Toned("inspDetails", page.JoinHints(
				"Context "+cmp.Or(p.simLabel(), "all"),
				page.Hint("move", page.CommandKey(s, "sandbox", "group_prev", 0, "h"), page.CommandKey(s, "sandbox", "grid_down", 0, "j"), page.CommandKey(s, "sandbox", "grid_up", 0, "k"), page.CommandKey(s, "sandbox", "group_next", 0, "l")),
				page.Hint("card", page.MotionKey(s, "root", -1, "{"), page.MotionKey(s, "root", 1, "}")),
				page.Hint("bind", page.CommandKey(s, "sandbox", "bind", 0, "enter"), page.CommandKey(s, "sandbox", "rebind", 0, "b")),
				page.Hint("toggle", page.CommandKey(s, "sandbox", "unset_toggle", 0, "u")),
				page.Hint("unbind", page.CommandKey(s, "sandbox", "clear", 0, "x")),
				page.Hint("reset", page.CommandKey(s, "sandbox", "reset", 0, "R")),
			), "dim"),
		)
		matches := keyfmt.MatchBindings(s, pp.Pill.Key)
		if len(matches) == 0 {
			out = append(out, declarative.Flag("hasB0", true),
				declarative.Toned("bind0", "✦ AVAILABLE slot — press Enter, b, or double-click to bind "+pp.Pill.Key, "emerald"))
			if pp.Pill.TermReserved != nil {
				out = append(out, declarative.Flag("hasB1", true),
					declarative.Toned("bind1", "⚠ "+keymap.TermKeyWarningFor(pp.Pill.Key, *pp.Pill.TermReserved), "amber"))
			}
			return out
		}
		if pp.Pill.TermReserved != nil {
			out = append(out,
				declarative.Flag("hasB0", true), keyfmt.BindingLineWords("bind0", matches[0]),
				declarative.Flag("hasB1", true), declarative.Toned("bind1", "⚠ "+keymap.TermKeyWarningFor(pp.Pill.Key, *pp.Pill.TermReserved), "amber"),
			)
			return out
		}
		for i := 0; i < len(matches) && i < 2; i++ {
			out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", i), true), keyfmt.BindingLineWords(fmt.Sprintf("bind%d", i), matches[i]))
		}
		return out
	}}
}

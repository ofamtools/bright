package keyboxes

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// TabItem describes one view tab rendered in the Sandbox top tab strip.
type TabItem struct {
	ID, Label, Short string
	Idx, Count       int
}

// ListFilterItem describes one filter chip in Sandbox non-grid views.
type ListFilterItem struct {
	ID, Label string
}

// ToolbarKeys holds live keymap-resolved keycap labels for Sandbox toolbars.
// Empty fields mean unbound, disabled, or hidden via ui.chrome_key_hints=false.
type ToolbarKeys struct {
	TabNext    string
	TabPrev    string
	ViewPrev   string
	ViewNext   string
	FilterKey  string
	SimModeKey string
	SimPageKey string
	SimNounKey string
}

// FilterBar holds the pure render snapshot for the Sandbox filter & simulate bar.
type FilterBar struct {
	Snapshot      page.Snapshot
	Capturing     bool
	CaptureCount  int
	CaptureMax    int
	CapturePrompt string
	InGrid        bool
	ActiveView    int
	GridMods      Mods
	GridFilter    Filter
	ListFilter    int
	ListFilters   []ListFilterItem
	Query         string
	Sim           audit.SimContext
	SimLabel      string
	ScrollTop     int
	ScrollViewH   int
	ScrollTotalH  int
}

type keyPick struct {
	key      string
	custom   bool
	priority int
}

func (p *keyPick) consider(key string, custom bool, priority int) {
	if key == "" {
		return
	}
	if p.key == "" || (custom && !p.custom) || (custom == p.custom && priority > p.priority) {
		*p = keyPick{key: key, custom: custom, priority: priority}
	}
}

func (p keyPick) value() string { return p.key }

func formatKeycap(raw string) string {
	k := page.CompactKey(raw)
	if k == "backtab" {
		return "⇧tab"
	}
	return k
}

func bindingArgs(rec domain.Record) map[string]any {
	switch raw := rec.Props["args"].(type) {
	case map[string]any:
		return raw
	case string:
		var out map[string]any
		if json.Unmarshal([]byte(raw), &out) == nil {
			return out
		}
	}
	return nil
}

// ResolveToolbarKeys resolves live keymap bindings for Sandbox tabs, filters, and
// simulation controls, returning empty strings when ui.chrome_key_hints is off.
func ResolveToolbarKeys(s page.Snapshot) ToolbarKeys {
	if s == nil || !s.Flag(domain.ChromeKeyHintsSetting, true) {
		return ToolbarKeys{}
	}
	modeDisabled := map[string]bool{}
	for m := range s.Records("mode") {
		if en, ok := m.Props["enabled"].(bool); ok && !en {
			modeDisabled[m.ID] = true
		}
	}
	var tabNext, tabPrev, viewPrev, viewNext, filterKey, simMode, simPage, simNoun keyPick
	seenTabsMode, seenViewsMode := false, false
	for rec := range s.Records("binding") {
		if rec.BoolProp("archived") {
			continue
		}
		mode := strings.TrimSpace(rec.StringProp("mode"))
		if mode == "minor.trait.tabs" {
			seenTabsMode = true
		} else if mode == "minor.trait.views" {
			seenViewsMode = true
		}
		if modeDisabled[mode] {
			continue
		}
		if en, ok := rec.Props["enabled"].(bool); ok && !en {
			continue
		}
		key := strings.TrimSpace(rec.StringProp("key"))
		if key == "" {
			continue
		}
		action := strings.TrimSpace(rec.StringProp("action"))
		custom, prio := !rec.BoolProp("builtin"), rec.IntProp("priority")
		args := domain.Record{Props: bindingArgs(rec)}
		switch {
		case mode == "minor.trait.tabs" && action == "ui.subtab.cycle":
			if args.IntProp("delta") < 0 {
				tabPrev.consider(key, custom, prio)
			} else {
				tabNext.consider(key, custom, prio)
			}
		case mode == "minor.trait.views" && action == "ui.view.cycle":
			if args.IntProp("delta") < 0 {
				viewPrev.consider(key, custom, prio)
			} else {
				viewNext.consider(key, custom, prio)
			}
		case mode == "minor.page.sandbox" && action == "ui.page.command":
			switch args.StringProp("command") {
			case "filter_cycle":
				filterKey.consider(key, custom, prio)
			case "sim_mode":
				simMode.consider(key, custom, prio)
			case "sim_page":
				simPage.consider(key, custom, prio)
			case "sim_noun":
				simNoun.consider(key, custom, prio)
			}
		}
	}
	if !seenTabsMode && !modeDisabled["minor.trait.tabs"] {
		if k := cmp.Or(page.KeyForMode(s, "ui.subtab.cycle", "minor.trait.tabs"), page.KeyFor(s, "ui.subtab.cycle")); k != "" {
			tabNext.consider(k, false, 0)
		}
	}
	if !seenViewsMode && !modeDisabled["minor.trait.views"] {
		if k := cmp.Or(page.KeyForMode(s, "ui.view.cycle", "minor.trait.views"), page.KeyFor(s, "ui.view.cycle")); k != "" {
			viewNext.consider(k, false, 0)
		}
	}
	return ToolbarKeys{
		TabNext:    formatKeycap(tabNext.value()),
		TabPrev:    formatKeycap(tabPrev.value()),
		ViewPrev:   formatKeycap(viewPrev.value()),
		ViewNext:   formatKeycap(viewNext.value()),
		FilterKey:  formatKeycap(filterKey.value()),
		SimModeKey: formatKeycap(simMode.value()),
		SimPageKey: formatKeycap(simPage.value()),
		SimNounKey: formatKeycap(simNoun.value()),
	}
}

// DrawTabs paints the Sandbox mode badge, view tabs, and live tab-cycling keycap hints.
func DrawTabs(sc *render.Screen, r render.Rect, pal render.Palette, s page.Snapshot, tabs []TabItem, active int, capturing bool, modeLabel string, modeBg vt.Color) {
	if sc == nil || r.W < 8 || r.H < 1 {
		return
	}
	x, y, maxX := r.X, r.Y, r.X+r.W
	x = sc.DrawBadge(x, y, maxX, modeLabel, pal.Bg, modeBg, true) + 2

	compact := r.W < 116
	for _, tb := range tabs {
		if x >= maxX-2 {
			break
		}
		lbl := tb.Label
		if compact {
			lbl = tb.Short
		}
		text := fmt.Sprintf("%s (%d)", lbl, tb.Count)
		fg, bg, bold := pal.TextDim, pal.Surface, false
		if tb.Idx == active {
			fg, bg, bold = pal.Bg, pal.Cyan, true
			if capturing && tb.Idx == 0 {
				bg = pal.Emerald
			}
		}
		x = sc.DrawBadgeHitZone(x, y, maxX, text, fg, bg, bold, "page", "sandbox_tab", tb.ID, tb.Idx) + 1
	}
	if capturing {
		return
	}
	keys := ResolveToolbarKeys(s)
	if keys.TabPrev != "" && keys.TabNext != "" && x+render.StringWidth(keys.TabPrev)+render.StringWidth(keys.TabNext)+6 <= maxX {
		x = sc.DrawBadgeHitZone(x+1, y, maxX, keys.TabPrev, pal.Muted, pal.SurfaceHi, false, "page", "sandbox_cycle", "view_prev", -1) + 1
		sc.DrawBadgeHitZone(x, y, maxX, keys.TabNext, pal.Muted, pal.SurfaceHi, false, "page", "sandbox_cycle", "view_next", 1)
	} else if keys.TabNext != "" && x+render.StringWidth(keys.TabNext)+3 <= maxX {
		sc.DrawBadgeHitZone(x+1, y, maxX, keys.TabNext, pal.Muted, pal.SurfaceHi, false, "page", "sandbox_cycle", "view_next", 1)
	}
}

func simPillLabel(key, prefix, val string) string {
	if key != "" {
		return fmt.Sprintf("[%s] %s: %s", key, prefix, val)
	}
	return fmt.Sprintf("%s: %s", prefix, val)
}

func simCompactLabel(key, prefix string) string {
	if key != "" {
		return fmt.Sprintf("[%s] %s", key, prefix)
	}
	return prefix
}

// DrawFilters paints the modifier toggles, filter chips, live view-cycling keycaps,
// and always-visible clickable Simulate Mode/Page/Noun pills.
func DrawFilters(sc *render.Screen, r render.Rect, pal render.Palette, fb FilterBar) {
	if sc == nil || r.W < 8 || r.H < 1 {
		return
	}
	x, y, maxX := r.X, r.Y, r.X+r.W
	if fb.Capturing {
		x = sc.DrawTruncated(x, y, maxX-x, fmt.Sprintf("%d/%d keys", fb.CaptureCount, fb.CaptureMax), pal.Muted, pal.Bg, 0) + 2
		if fb.SimLabel != "" && x < maxX-4 {
			x = sc.DrawBadge(x, y, maxX, fb.SimLabel, pal.Violet, pal.SurfaceHi, false) + 1
		}
		if fb.CapturePrompt != "" && x < maxX-4 {
			sc.DrawTruncated(x, y, maxX-x, fb.CapturePrompt, pal.Muted, pal.Bg, 0)
		}
		return
	}

	limitX := maxX
	if fb.InGrid && fb.ScrollTotalH > fb.ScrollViewH {
		sc.DrawScrollBadge(maxX, y, fb.ScrollTop, min(fb.ScrollViewH, fb.ScrollTotalH-fb.ScrollTop), fb.ScrollTotalH, pal, pal.Bg)
		limitX = max(r.X, maxX-11)
	}

	if fb.InGrid {
		x = sc.DrawTruncated(x, y, limitX-x, "Mod:", pal.Muted, pal.Bg, 0) + 1
		for i, ms := range ModSpecs() {
			if x >= limitX-2 {
				break
			}
			active := fb.GridMods&ms.Bit != 0
			fg, bg, bold := pal.TextDim, pal.Surface, false
			if active {
				fg, bg, bold = pal.Bg, pal.Amber, true
			}
			x = sc.DrawBadgeHitZone(x, y, limitX, ms.Label, fg, bg, bold, "page", "sandbox_mod", ms.ID, i) + 1
		}
		if x < limitX-4 {
			x = sc.DrawTruncated(x, y, limitX-x, "│", pal.Border, pal.Bg, 0) + 1
		}
		for i, sp := range Filters() {
			if x >= limitX-2 {
				break
			}
			x = sc.DrawFilterChipHitZone(x, y, limitX, sp.Label, fb.GridFilter == sp.Filter, pal, "page", "sandbox_filter", sp.ID, i) + 1
		}
	} else if fb.ActiveView > 0 {
		for i, sp := range fb.ListFilters {
			if x >= limitX-2 {
				break
			}
			x = sc.DrawFilterChipHitZone(x, y, limitX, sp.Label, fb.ListFilter == i, pal, "page", "sandbox_filter", sp.ID, i) + 1
		}
	}

	keys := ResolveToolbarKeys(fb.Snapshot)
	modeText := simPillLabel(keys.SimModeKey, "Mode", cmp.Or(fb.Sim.Mode, "all"))
	modeNeed := render.StringWidth(modeText) + 3

	if fb.InGrid || fb.ActiveView > 0 {
		if keys.ViewPrev != "" && keys.ViewNext != "" {
			need := render.StringWidth(keys.ViewPrev) + render.StringWidth(keys.ViewNext) + 5
			if x+need+2+modeNeed <= limitX {
				x = sc.DrawBadgeHitZone(x, y, limitX, keys.ViewPrev, pal.Muted, pal.SurfaceHi, false, "page", "sandbox_cycle", "filter_prev", -1) + 1
				x = sc.DrawBadgeHitZone(x, y, limitX, keys.ViewNext, pal.Muted, pal.SurfaceHi, false, "page", "sandbox_cycle", "filter_cycle", 1) + 1
			}
		} else if k := cmp.Or(keys.ViewNext, keys.FilterKey); k != "" {
			need := render.StringWidth(k) + 3
			if x+need+2+modeNeed <= limitX {
				x = sc.DrawBadgeHitZone(x, y, limitX, k, pal.Muted, pal.SurfaceHi, false, "page", "sandbox_cycle", "filter_cycle", 1) + 1
			}
		}
	}

	if fb.Query != "" && x < limitX-4 {
		x = sc.DrawBadge(x, y, limitX, "/ "+fb.Query, pal.Amber, pal.SurfaceHi, true) + 1
	}

	if x > r.X && x+2+modeNeed <= limitX {
		x = sc.DrawTruncated(x, y, limitX-x, "│", pal.Border, pal.Bg, 0) + 1
	}
	if x < limitX-4 {
		fg, bg, bold := pal.Cyan, pal.SurfaceHi, false
		if fb.Sim.Mode != "" {
			fg, bg, bold = pal.Bg, pal.Violet, true
		}
		x = sc.DrawBadgeHitZone(x, y, limitX, modeText, fg, bg, bold, "page", "sandbox_sim", "mode", 0) + 1
	}

	drawOptionalSim := func(id, prefix, val, defVal, key string, idx int) {
		if x >= limitX-4 {
			return
		}
		var text string
		fg, bg, bold := pal.TextDim, pal.Surface, false
		if val != "" {
			text = simPillLabel(key, prefix, val)
			fg, bg, bold = pal.Bg, pal.Violet, true
		} else {
			full := simPillLabel(key, prefix, defVal)
			if x+render.StringWidth(full)+2 <= limitX {
				text = full
			} else {
				text = simCompactLabel(key, prefix)
			}
		}
		if x+render.StringWidth(text)+2 <= limitX {
			x = sc.DrawBadgeHitZone(x, y, limitX, text, fg, bg, bold, "page", "sandbox_sim", id, idx) + 1
		}
	}
	drawOptionalSim("page", "Page", fb.Sim.Page, "all", keys.SimPageKey, 1)
	drawOptionalSim("noun", "Noun", fb.Sim.Noun, "any", keys.SimNounKey, 2)
}

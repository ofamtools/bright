package picker

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type groupedSnap struct {
	snap
	records map[domain.Ref]domain.Record
}

func (s groupedSnap) Record(ref domain.Ref) (domain.Record, bool) {
	rec, ok := s.records[ref]
	return rec, ok
}

func groupedSnapWithStyle(style string) groupedSnap {
	recs := map[domain.Ref]domain.Record{}
	if style != "" {
		recs[domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}] = domain.Record{
			Kind:  "setting",
			ID:    domain.SectionHeaderStyleSetting,
			Props: map[string]any{"value": style},
		}
	}
	return groupedSnap{snap: snap{mode: "fuzzy"}, records: recs}
}

func screenRow(sc *render.Screen, x0, w, y int) string {
	var b strings.Builder
	for x := x0; x < x0+w; x++ {
		r := sc.CellAt(x, y).Rune
		if r == 0 {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

func screenText(sc *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		b.WriteString(screenRow(sc, 0, w, y))
		b.WriteByte('\n')
	}
	return b.String()
}

func sampleGroupedItems() []Item {
	return []Item{
		{ID: "ui.tasks_split", Label: "Tasks Hub Split", Badge: "ON", Color: "emerald", Detail: "Show split detail beside tasks · ui.tasks_split", Group: "Tasks Settings", GroupSubtitle: "tasks", GroupRing: "THIS PAGE", GroupTone: "blue"},
		{ID: "ui.tasks_strip", Label: "Tasks Lane Strip", Badge: "OFF", Color: "muted", Detail: "Display linked lane progress strip · ui.tasks_strip", Group: "Tasks Settings", GroupSubtitle: "tasks", GroupRing: "THIS PAGE", GroupTone: "blue"},
		{ID: "ui.theme", Label: "Color Theme", Badge: "obsidian", Color: "cyan", Detail: "Active color theme · ui.theme", Group: "Global & Appearance", GroupSubtitle: "ui.*", GroupRing: "GLOBAL", GroupTone: "emerald"},
		{ID: "ui.section_header_style", Label: "Section Header Style", Badge: "roomy", Color: "cyan", Detail: "Default section header spacing · ui.section_header_style", Group: "Global & Appearance", GroupSubtitle: "ui.*", GroupRing: "GLOBAL", GroupTone: "emerald"},
		{ID: "noun:task", Label: "◆ Tasks (task)", Badge: "focused schema", Color: "violet", Detail: "Actionable work items · 18 props · noun:task", Group: "Rendered Noun Schemas", GroupSubtitle: "tasks", GroupRing: "SCHEMAS", GroupTone: "violet"},
		{ID: "__more__", Label: "Open Config -> Settings", Badge: "tab", Color: "blue", Detail: "Jump to full Settings table", Group: "More", GroupSubtitle: "scope & config", GroupRing: "ACTIONS", GroupTone: "muted"},
	}
}

func TestGroupedPickerRendersSectionHeadersVariantsAndFilterCounts(t *testing.T) {
	items := sampleGroupedItems()
	p, _ := open(Ask{Title: "Settings · tasks", Items: items, Insert: true, Grouped: true})
	pal := render.DefaultPalette()

	// 1. Default roomy variant: section headers with whitespace above/below and on both sides, never pal.Focus.
	sRoomy := groupedSnapWithStyle("roomy")
	p.Do(page.Settle{W: 100, H: 36}, sRoomy)
	sc := render.NewScreen(100, 36)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 36}, Palette: pal, Live: true}, sRoomy)
	frame := screenText(sc, 100, 36)

	for _, want := range []string{
		"▸ Tasks Settings", "THIS PAGE · 2",
		"▸ Global & Appearance", "GLOBAL · 2",
		"▸ Rendered Noun Schemas", "SCHEMAS · 1",
		"▸ More", "ACTIONS · 1",
		"Tasks Hub Split", "Color Theme", "◆ Tasks (task)",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("roomy grouped picker missing %q:\n%s", want, frame)
		}
	}

	// Verify subsequent header has blank row above & below, >=2 cells horizontal padding, and never pal.Focus.
	innerX, innerW := 2, 96
	globalY := -1
	for y := 1; y < 35; y++ {
		if strings.Contains(screenRow(sc, innerX, innerW, y), "▸ Global & Appearance") {
			globalY = y
			break
		}
	}
	if globalY < 2 || globalY+1 >= 35 {
		t.Fatalf("could not locate Global & Appearance header row in frame:\n%s", frame)
	}
	if strings.TrimSpace(screenRow(sc, innerX, innerW, globalY-1)) != "" {
		t.Errorf("roomy header must have blank row above, got %q", screenRow(sc, innerX, innerW, globalY-1))
	}
	if strings.TrimSpace(screenRow(sc, innerX, innerW, globalY+1)) != "" {
		t.Errorf("roomy header must have blank row below, got %q", screenRow(sc, innerX, innerW, globalY+1))
	}
	hdrLine := screenRow(sc, innerX, innerW, globalY)
	if !strings.HasPrefix(hdrLine, "  ") || !strings.HasSuffix(hdrLine, "  ") {
		t.Errorf("roomy header must have >=2 cells horizontal whitespace on both sides: %q", hdrLine)
	}
	for x := innerX; x < innerX+innerW; x++ {
		c := sc.CellAt(x, globalY)
		if c.FG == pal.Focus || c.BG == pal.Focus {
			t.Fatalf("section header cell at (%d,%d) used pal.Focus", x, globalY)
		}
	}

	// 2. Rule variant renders subtle hairline '─'.
	sRule := groupedSnapWithStyle("rule")
	scRule := render.NewScreen(100, 36)
	scRule.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scRule, Area: render.Rect{W: 100, H: 36}, Palette: pal, Live: true}, sRule)
	ruleFound := false
	for y := 1; y < 35; y++ {
		row := screenRow(scRule, innerX, innerW, y)
		if strings.Contains(row, "▸ Global & Appearance") && strings.Contains(row, "─") {
			ruleFound = true
			break
		}
	}
	if !ruleFound {
		t.Errorf("rule variant must draw hairline '─' on section header:\n%s", screenText(scRule, 100, 36))
	}

	// 3. Compact variant renders single-row header with first item immediately below.
	sCompact := groupedSnapWithStyle("compact")
	scCompact := render.NewScreen(100, 36)
	scCompact.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scCompact, Area: render.Rect{W: 100, H: 36}, Palette: pal, Live: true}, sCompact)
	compactY := -1
	for y := 1; y < 35; y++ {
		if strings.Contains(screenRow(scCompact, innerX, innerW, y), "▸ Global & Appearance") {
			compactY = y
			break
		}
	}
	if compactY < 0 || !strings.Contains(screenRow(scCompact, innerX, innerW, compactY+1), "Color Theme") {
		t.Errorf("compact variant must place item immediately below header:\n%s", screenText(scCompact, 100, 36))
	}

	// 4. Live filtering updates group counts and keeps groups contiguous (zero duplicate headers).
	for _, r := range "tasks" {
		p.Do(page.Type{Rune: r}, sRoomy)
	}
	scFilt := render.NewScreen(100, 36)
	scFilt.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scFilt, Area: render.Rect{W: 100, H: 36}, Palette: pal, Live: true}, sRoomy)
	filtFrame := screenText(scFilt, 100, 36)
	if !strings.Contains(filtFrame, "THIS PAGE · 2") || !strings.Contains(filtFrame, "SCHEMAS · 1") {
		t.Errorf("filtered grouped picker missing updated group counts:\n%s", filtFrame)
	}
	if strings.Count(filtFrame, "▸ Tasks Settings") != 1 {
		t.Errorf("filtered grouped picker fragmented Tasks Settings header:\n%s", filtFrame)
	}
}

func TestGroupedPickerShortViewportScrollingAndClickUnderMultiRowHeader(t *testing.T) {
	items := make([]Item, 0, 12)
	for i := range 4 {
		items = append(items, Item{
			ID: fmt.Sprintf("page-%d", i), Label: fmt.Sprintf("Page Setting %d", i), Badge: "ON", Color: "emerald",
			Group: "Dashboard Settings", GroupSubtitle: "dashboard", GroupRing: "THIS PAGE", GroupTone: "blue",
		})
	}
	for i := range 4 {
		items = append(items, Item{
			ID: fmt.Sprintf("glob-%d", i), Label: fmt.Sprintf("Global Setting %d", i), Badge: "roomy", Color: "cyan",
			Group: "Global & Appearance", GroupSubtitle: "ui.*", GroupRing: "GLOBAL", GroupTone: "emerald",
		})
	}
	for i := range 4 {
		items = append(items, Item{
			ID: fmt.Sprintf("noun-%d", i), Label: fmt.Sprintf("Schema %d", i), Badge: "schema", Color: "violet",
			Group: "Rendered Noun Schemas", GroupSubtitle: "dashboard", GroupRing: "SCHEMAS", GroupTone: "violet",
		})
	}

	s := groupedSnapWithStyle("roomy")
	pal := render.DefaultPalette()
	p, _ := open(Ask{Title: "Settings · dashboard", Items: items, Insert: false, Grouped: true})
	p.Do(page.Settle{W: 80, H: 16}, s) // bodyH = 6 lines

	// Jump to last item (index 11) and verify last item renders cleanly in short viewport.
	p.Do(page.Select{Index: len(items) - 1}, s)
	sc := render.NewScreen(80, 16)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 16}, Palette: pal, Live: true}, s)
	if !strings.Contains(screenText(sc, 80, 16), "Schema 3") {
		t.Fatalf("short viewport scrolled to bottom missing Schema 3:\n%s", screenText(sc, 80, 16))
	}

	// Select first item of second group (index 4): multi-row header should pull into view and click hit zones align.
	p.Do(page.Select{Index: 4}, s)
	sc2 := render.NewScreen(80, 16)
	sc2.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: 80, H: 16}, Palette: pal, Live: true}, s)
	midFrame := screenText(sc2, 80, 16)
	if !strings.Contains(midFrame, "▸ Global & Appearance") || !strings.Contains(midFrame, "Global Setting 0") {
		t.Fatalf("landing on first item of second group must pull its section header into view:\n%s", midFrame)
	}

	// Find the hit zone for item index 5 ("Global Setting 1") directly under the multi-row header.
	var hit5 render.HitZone
	found5 := false
	for y := range 16 {
		for x := range 80 {
			for _, z := range sc2.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "item" && z.Index == 5 {
					hit5, found5 = z, true
				}
			}
		}
	}
	if !found5 || hit5.ID != "glob-1" {
		t.Fatalf("missing modal item hit zone for index 5 under multi-row header (found=%v hit=%+v)", found5, hit5)
	}
	if !strings.Contains(screenRow(sc2, 0, 80, hit5.Rect.Y), "Global Setting 1") {
		t.Fatalf("hit zone Y=%d does not match Global Setting 1 row: %q", hit5.Rect.Y, screenRow(sc2, 0, 80, hit5.Rect.Y))
	}

	// Double-click confirms item 5.
	eff := p.Do(page.Click{Kind: "item", ID: hit5.ID, Index: hit5.Index, Double: true}, s)
	want := []page.Effect{page.Result{Value: Picked{Item: items[5]}}}
	if !reflect.DeepEqual(eff, want) {
		t.Fatalf("double click under multi-row header gave %+v, want %+v", eff, want)
	}

	// Mouse wheel scrolls smoothly and keeps cursor inside viewport.
	p.Do(page.Wheel{Delta: 4}, s)
	c := p.Facts(s).Cursor
	if c.At < c.ViewTop || c.At > c.ViewBottom {
		t.Fatalf("after wheel cursor %d outside visible range [%d,%d]", c.At, c.ViewTop, c.ViewBottom)
	}
}

func TestGroupedPickerDisabledFallsBackToFlatRows(t *testing.T) {
	items := sampleGroupedItems()
	s := groupedSnapWithStyle("roomy")
	pal := render.DefaultPalette()
	p, _ := open(Ask{Title: "Settings · flat", Items: items, Insert: true, Grouped: false})
	p.Do(page.Settle{W: 100, H: 24}, s)

	sc := render.NewScreen(100, 24)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 24}, Palette: pal, Live: true}, s)
	frame := screenText(sc, 100, 24)
	if strings.Contains(frame, "▸ Tasks Settings") || strings.Contains(frame, "▸ Global & Appearance") {
		t.Fatalf("Grouped=false must render flat rows without section headers:\n%s", frame)
	}
	if !strings.Contains(frame, "Tasks Hub Split") || !strings.Contains(frame, "Color Theme") {
		t.Fatalf("flat fallback missing items:\n%s", frame)
	}
}

func TestGroupedPickerKeyCapSublinePreviewAndPreservedFilterOrder(t *testing.T) {
	items := []Item{
		{ID: "task.cycle_status", KeyCap: "s", Label: "Cycle status", Detail: "task.cycle_status", SearchText: "task.cycle_status s cycle", PreviewHead: "task.cycle_status · This Record · key s", PreviewBody: "Cycle status\nRotate task status forward.", Group: "Dots owner", GroupSubtitle: "task", GroupRing: "THIS RECORD", GroupTone: "amber", SubGroup: "task"},
		{ID: "task.complete", KeyCap: "x", Label: "Complete task", Detail: "task.complete", SearchText: "task.complete x done", PreviewHead: "task.complete · This Record · key x", PreviewBody: "Complete task\nMark task done.", Group: "Dots owner", GroupSubtitle: "task", GroupRing: "THIS RECORD", GroupTone: "amber", SubGroup: "task"},
		{ID: "ui.toggle", KeyCap: "t", Label: "Toggle inspector", Detail: "ui.toggle", SearchText: "ui.toggle t inspector", PreviewHead: "ui.toggle · Global · key t", PreviewBody: "Toggle inspector", Group: "Global", GroupSubtitle: "anywhere", GroupRing: "GLOBAL", GroupTone: "emerald", SubGroup: "ui"},
		{ID: "record.tag", KeyCap: "T", Label: "Tag record", Detail: "record.tag", SearchText: "record.tag T tag", PreviewHead: "record.tag · Global · key T", PreviewBody: "Tag record", Group: "Global", GroupSubtitle: "anywhere", GroupRing: "GLOBAL", GroupTone: "emerald", SubGroup: "record"},
	}
	s := groupedSnapWithStyle("roomy")
	pal := render.DefaultPalette()
	p, _ := open(Ask{
		Title:   "Contextual Actions",
		Items:   items,
		Insert:  true,
		Grouped: true,
		Subline: func(it Item) Subline {
			return Subline{Prefix: "Acts on", Text: "Dots owner", Tag: "task", Tone: "emerald", Bold: true}
		},
	})
	p.Do(page.Settle{W: 100, H: 32}, s)
	sc := render.NewScreen(100, 32)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 32}, Palette: pal, Live: true}, s)
	frame := screenText(sc, 100, 32)

	for _, want := range []string{"Acts on", "Dots owner", "▸ Dots owner", "THIS RECORD · 2", "▸ Global", "GLOBAL · 2", "task.cycle_status · This Record · key s", "Rotate task status forward."} {
		if !strings.Contains(frame, want) {
			t.Errorf("grouped picker frame missing %q:\n%s", want, frame)
		}
	}

	// Filtering with "t" matches both groups; THIS RECORD must remain strictly before GLOBAL.
	p.Do(page.Type{Rune: 't'}, s)
	got := p.Filtered(s)
	if len(got) < 3 {
		t.Fatalf("expected >=3 matches for 't', got %d", len(got))
	}
	seenGlobal := false
	for _, it := range got {
		if it.GroupRing == "GLOBAL" {
			seenGlobal = true
		} else if seenGlobal && it.GroupRing == "THIS RECORD" {
			t.Fatalf("filtered grouped picker broke group order: %+v", got)
		}
	}
}

func TestGroupedPickerContiguousMatchGroupBeatsScatteredFuzzyGroup(t *testing.T) {
	items := []Item{
		{ID: "ui.tasks_lane_grouping", Label: "Tasks > Lanes Grouping Mode", Detail: "Default parent grouping on Tasks > Lanes: auto picks wave whenever any lane is running · ui.tasks_lane_grouping", Group: "Tasks Settings", GroupRing: "THIS PAGE"},
		{ID: "__contextual_noun__:lane", Label: "═ Lanes (lane)", Detail: "Work streams · 12 props · noun:lane", Group: "Rendered Noun Schemas", GroupRing: "SCHEMAS"},
	}
	s := groupedSnapWithStyle("roomy")
	p, _ := open(Ask{Title: "Settings · tasks", Items: items, Insert: true, Grouped: true})
	for _, r := range "noun:lane" {
		p.Do(page.Type{Rune: r}, s)
	}
	got := p.Filtered(s)
	if len(got) == 0 || got[0].ID != "__contextual_noun__:lane" {
		t.Fatalf("expected contiguous noun:lane match first over scattered fuzzy match, got %+v", got)
	}
}

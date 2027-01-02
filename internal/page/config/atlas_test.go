package config

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/render"
)

type atlasWorld struct {
	world
	atlasOff bool
	defaults map[string]any
	version  int64
}

func (a atlasWorld) Flag(setting string, fallback bool) bool {
	if setting == domain.ConfigSpatialAtlasSetting && a.atlasOff {
		return false
	}
	return a.world.Flag(setting, fallback)
}

func (a atlasWorld) Version() int64 { return a.version }
func (a atlasWorld) Epoch() int64   { return a.version }

func (a atlasWorld) Record(ref domain.Ref) (domain.Record, bool) {
	if a.byKind != nil {
		for _, rec := range a.byKind[ref.Kind] {
			if rec.ID == ref.ID {
				return rec, true
			}
		}
	}
	return domain.Record{}, false
}

func (a atlasWorld) Label(ref domain.Ref) string {
	if rec, ok := a.Record(ref); ok {
		if title := rec.Title(); title != "" {
			return title
		}
	}
	return ref.ID
}

func (a atlasWorld) Release(string) (domain.Release, bool) { return domain.Release{}, false }
func (a atlasWorld) Members(string) []page.Choice          { return nil }
func (a atlasWorld) Default(ref domain.Ref) (domain.Builtin, bool) {
	if ref.Kind == "setting" && a.defaults != nil {
		if v, ok := a.defaults[ref.ID]; ok {
			return domain.Builtin{ID: ref.ID, Value: v}, true
		}
	}
	return domain.Builtin{}, false
}

func sampleAtlasWorld() atlasWorld {
	return atlasWorld{
		world: world{
			byKind: map[string][]domain.Record{
				"setting": {
					{
						Kind: "setting", ID: "ui.theme",
						Props: map[string]any{
							"title":       "Active Theme",
							"category":    "appearance",
							"valueType":   "ref",
							"targetKind":  "theme",
							"value":       "obsidian",
							"description": "Color palette applied across every page.",
							"pages":       []any{"config", "dashboard"},
						},
					},
					{
						Kind: "setting", ID: "ui.mouse",
						Props: map[string]any{
							"title":       "Mouse Support",
							"category":    "input",
							"valueType":   "bool",
							"value":       true,
							"description": "Enable click and scroll manipulation.",
						},
					},
					{
						Kind: "setting", ID: "mux.layout",
						Props: map[string]any{
							"title":       "Multiplexer Layout",
							"category":    "agents",
							"valueType":   "enum",
							"options":     []any{"grid", "columns", "stack", "focus"},
							"value":       "columns",
							"description": "Default multi-agent terminal layout.",
						},
					},
					{
						Kind: "setting", ID: "ui.fps_cap",
						Props: map[string]any{
							"title":       "Frame Rate Cap",
							"category":    "system",
							"valueType":   "int",
							"min":         15,
							"max":         120,
							"unit":        "fps",
							"value":       90,
							"description": "Maximum redraw frames per second.",
						},
					},
					{
						Kind: "setting", ID: domain.OffLimitsSetting,
						Props: map[string]any{
							"title":       "Off-Limits Rules",
							"category":    "agents",
							"valueType":   "string",
							"value":       "brand:Anthropic",
							"description": "Programs blocked from launching.",
						},
					},
				},
				"theme": {
					{
						Kind: "theme", ID: "obsidian",
						Props: map[string]any{
							"title": "Obsidian", "bg": "#11131a", "surface": "#181b24", "accent": "#7aa2f7",
						},
					},
				},
				"harness": {
					{Kind: "harness", ID: "claude", Props: map[string]any{"title": "Claude Code", "brand": "Anthropic", "online": "yes", "binary": "claude"}},
					{Kind: "harness", ID: "codex", Props: map[string]any{"title": "Codex CLI", "brand": "OpenAI", "online": "yes", "binary": "codex"}},
				},
			},
		},
		defaults: map[string]any{
			"ui.theme":   "obsidian",
			"ui.mouse":   true,
			"mux.layout": "grid",
			"ui.fps_cap": 60,
		},
	}
}

func renderAtlas(p page.Page, s page.Snapshot, w, h int, live bool) (*render.Screen, string) {
	sc := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: w, H: h}, s)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: live}, s)
	return sc, screenText(sc, w, h)
}

func TestAtlasLeftNavRailBadgesAndCategorySwitching(t *testing.T) {
	s := sampleAtlasWorld()
	p := Spec().New()
	p.Do(Tab(3), s) // Settings tab

	sc, frame := renderAtlas(p, s, 140, 26, true)

	for _, want := range []string{
		"CONFIG ATLAS",
		"CATEGORIES",
		"All Settings",
		"Modified",
		"Off-Limits",
		"≠2",
		"≠1",
		"Appearance & Theme",
		"Agents & Panes",
		"Performance & System",
	} {
		if !strings.Contains(frame, want) {
			t.Fatalf("Spatial Atlas missing %q:\n%s", want, frame)
		}
	}

	// Click "Agents & Panes" rail category -> filters canvas to agents settings only.
	hit, ok := sc.FindHit("page", hitAtlasRail, "agents", -1)
	if !ok {
		// Find by scanning hit zones for agents ID.
		for y := 0; y < 26 && !ok; y++ {
			for x := 0; x < 30; x++ {
				if z, found := sc.HitAt(x, y); found && z.Kind == hitAtlasRail && z.ID == "agents" {
					hit, ok = z, true
					break
				}
			}
		}
	}
	if !ok {
		t.Fatal("missing Left Nav Rail hit zone for agents category")
	}
	p.Do(page.Click{Kind: hit.Kind, ID: hit.ID, Index: hit.Index}, s)
	f := p.Facts(s)
	if f.Cursor.Size != 2 {
		t.Fatalf("agents category expected 2 settings, got %d", f.Cursor.Size)
	}

	// Click "Off-Limits" rail item -> renders interactive program toggle cards and clicks toggle.
	var offHit render.HitZone
	foundOff := false
	for y := 0; y < 26 && !foundOff; y++ {
		for x := 0; x < 30; x++ {
			if z, ok := sc.HitAt(x, y); ok && z.Kind == hitAtlasRail && z.ID == atlasSectionOffLimits {
				offHit, foundOff = z, true
				break
			}
		}
	}
	if !foundOff {
		t.Fatal("missing Left Nav Rail hit zone for Off-Limits")
	}
	p.Do(page.Click{Kind: offHit.Kind, ID: offHit.ID, Index: offHit.Index}, s)
	sc2, frame2 := renderAtlas(p, s, 140, 26, true)
	for _, want := range []string{"Claude Code", "Codex CLI", "⊘ off limits", "○ allowed"} {
		if !strings.Contains(frame2, want) {
			t.Fatalf("Off-Limits section missing %q:\n%s", want, frame2)
		}
	}

	var toggleHit render.HitZone
	foundToggle := false
	for y := 2; y < 26 && !foundToggle; y++ {
		for x := 25; x < 140; x++ {
			if z, ok := sc2.HitAt(x, y); ok && z.Kind == hitAtlasOffLimits && z.ID == "codex" {
				toggleHit, foundToggle = z, true
				break
			}
		}
	}
	if !foundToggle {
		t.Fatal("missing clickable off-limits toggle pill for codex")
	}
	fx := p.Do(page.Click{Kind: toggleHit.Kind, ID: toggleHit.ID, Index: toggleHit.Index}, s)
	if len(fx) == 0 {
		t.Fatal("clicking off-limits pill returned no effects")
	}
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.toggle_off_limits" || run.Args["id"] != "codex" {
		t.Fatalf("off-limits click emitted %#v, want record.toggle_off_limits for codex", fx)
	}
}

func TestAtlasTactileControlsBoolEnumIntAndReset(t *testing.T) {
	s := sampleAtlasWorld()
	p := Spec().New()
	p.Do(Tab(3), s)

	sc, frame := renderAtlas(p, s, 140, 30, true)

	// Verify tactile controls & theme color swatches render cleanly.
	for _, want := range []string{"● on", "grid", "columns", "90 fps", "≠ MOD", "↺ Reset", "Palette", "██"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("Atlas canvas missing tactile widget %q:\n%s", want, frame)
		}
	}

	findHit := func(kind, id string, sub int) (render.HitZone, bool) {
		for y := 0; y < 30; y++ {
			for x := 0; x < 140; x++ {
				if z, ok := sc.HitAt(x, y); ok && z.Kind == kind && z.ID == id && (sub == -9999 || z.Sub == sub) {
					return z, true
				}
			}
		}
		return render.HitZone{}, false
	}

	// 1. Bool toggle click -> record.set value=false.
	bh, ok := findHit(hitAtlasBool, "ui.mouse", -9999)
	if !ok {
		t.Fatal("missing bool switch hit zone for ui.mouse")
	}
	fx := p.Do(page.Click{Kind: bh.Kind, ID: bh.ID, Index: bh.Index}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.set" || run.Args["id"] != "ui.mouse" || run.Args["value"] != false {
		t.Fatalf("bool click emitted %#v, want record.set ui.mouse=false", fx)
	}

	// 2. Enum segmented pill click -> record.set value="stack" (option index 2).
	eh, ok := findHit(hitAtlasEnum, "mux.layout", 2)
	if !ok {
		t.Fatal("missing enum pill hit zone for mux.layout option 'stack'")
	}
	fx = p.Do(page.Click{Kind: eh.Kind, ID: eh.ID, Index: eh.Index, Sub: eh.Sub}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.set" || run.Args["id"] != "mux.layout" || run.Args["value"] != "stack" {
		t.Fatalf("enum click emitted %#v, want record.set mux.layout=stack", fx)
	}

	// 3. Int stepper [+] and [-] clicks -> record.set stepped value.
	incHit, ok := findHit(hitAtlasIntStep, "ui.fps_cap", 5)
	if !ok {
		t.Fatal("missing int [+] stepper hit zone for ui.fps_cap")
	}
	fx = p.Do(page.Click{Kind: incHit.Kind, ID: incHit.ID, Index: incHit.Index, Sub: incHit.Sub}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.set" || run.Args["id"] != "ui.fps_cap" || run.Args["value"] != 95 {
		t.Fatalf("int [+] click emitted %#v, want record.set ui.fps_cap=95", fx)
	}

	decHit, ok := findHit(hitAtlasIntStep, "ui.fps_cap", -5)
	if !ok {
		t.Fatal("missing int [-] stepper hit zone for ui.fps_cap")
	}
	fx = p.Do(page.Click{Kind: decHit.Kind, ID: decHit.ID, Index: decHit.Index, Sub: decHit.Sub}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.set" || run.Args["id"] != "ui.fps_cap" || run.Args["value"] != 85 {
		t.Fatalf("int [-] click emitted %#v, want record.set ui.fps_cap=85", fx)
	}

	// 4. [↺ Reset] pill click on modified setting -> setting.reset.
	rh, ok := findHit(hitAtlasReset, "ui.fps_cap", -9999)
	if !ok {
		t.Fatal("missing [↺ Reset] hit zone for modified ui.fps_cap")
	}
	fx = p.Do(page.Click{Kind: rh.Kind, ID: rh.ID, Index: rh.Index}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "setting.reset" || run.Args["id"] != "ui.fps_cap" {
		t.Fatalf("reset click emitted %#v, want setting.reset ui.fps_cap", fx)
	}
}

func TestAtlasSearchAndModifiedOnlyFilter(t *testing.T) {
	s := sampleAtlasWorld()
	p := Spec().New()
	p.Do(Tab(3), s)

	// Toggle modified-only via 'f' command -> narrows to 2 modified settings (mux.layout, ui.fps_cap).
	p.Do(page.Command{Name: "toggle_modified"}, s)
	f := p.Facts(s)
	if f.Extra["modifiedOnly"] != "true" || f.Cursor.Size != 2 {
		t.Fatalf("toggle_modified expected 2 modified settings, got extra=%+v size=%d", f.Extra, f.Cursor.Size)
	}

	// Toggle off -> restores all 5 settings.
	p.Do(page.Command{Name: "toggle_modified"}, s)
	if got := p.Facts(s).Cursor.Size; got != 5 {
		t.Fatalf("expected all 5 settings after toggling modified off, got %d", got)
	}

	// Live '/' search across categories narrows to ui.fps_cap.
	for _, r := range "fps_cap" {
		p.Do(page.Search{Rune: r}, s)
	}
	f = p.Facts(s)
	if f.Cursor.Size != 1 || f.Focused.ID != "ui.fps_cap" {
		t.Fatalf("search 'fps_cap' expected ui.fps_cap, got size=%d focused=%q", f.Cursor.Size, f.Focused.ID)
	}
}

func TestAtlasOptOutRestoresCompactColumnsView(t *testing.T) {
	s := sampleAtlasWorld()
	s.atlasOff = true
	p := Spec().New()
	p.Do(Tab(3), s)

	_, frame := renderAtlas(p, s, 140, 20, true)
	if !strings.Contains(frame, "VALUE · CATEGORY · DESCRIPTION") {
		t.Fatalf("opt-out ui.config_spatial_atlas=false must render compact table header:\n%s", frame)
	}
	if strings.Contains(frame, "CONFIG ATLAS") || strings.Contains(frame, "CATEGORIES") {
		t.Fatalf("opt-out ui.config_spatial_atlas=false must not render Spatial Atlas rail:\n%s", frame)
	}
	if p.Facts(s).Extra["atlas"] != "" {
		t.Fatalf("expected atlas extra empty when opted out, got %+v", p.Facts(s).Extra)
	}
}

func TestAtlasFocusExclusivityInspectorAndStampInvalidation(t *testing.T) {
	s := sampleAtlasWorld()
	p := Spec().New().(*Page)
	p.Do(Tab(3), s)

	// 1. Live=false must NEVER emit pal.Focus or pal.FocusBg anywhere.
	pal := render.DefaultPalette()
	scOff, _ := renderAtlas(p, s, 140, 26, false)
	for y := 0; y < 26; y++ {
		for x := 0; x < 140; x++ {
			cell := scOff.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
				t.Fatalf("Live=false cell (%d,%d) used exclusive Focus color", x, y)
			}
		}
	}

	// 2. Live=true with Card 0 focused: Card 1 (right column, x >= 85, y=2..6) must NEVER use pal.Focus!
	scLive, _ := renderAtlas(p, s, 140, 26, true)
	card0FocusCells := 0
	for y := 2; y < 7; y++ {
		for x := 27; x < 82; x++ {
			if scLive.CellAt(x, y).FG == pal.Focus {
				card0FocusCells++
			}
		}
		for x := 85; x < 140; x++ {
			cell := scLive.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
				t.Fatalf("unfocused Card 1 cell (%d,%d) must NEVER use pal.Focus", x, y)
			}
		}
	}
	if card0FocusCells == 0 {
		t.Fatal("focused Card 0 should use pal.Focus chrome when Live=true")
	}

	// 3. Unified Inspector integration: Facts.Focused is real record AND Facts.About has Setting DNA.
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "setting" || f.About == nil || f.About.Title == "" {
		t.Fatalf("expected Focused setting + Setting DNA About, got has=%v kind=%q about=%+v", f.HasFocused, f.Focused.Kind, f.About)
	}

	// 4. Stamp invalidates on toggle, search, category change, and h/l rail focus.
	st0 := p.stamp(s)
	p.Do(page.Command{Name: "toggle_modified"}, s)
	st1 := p.stamp(s)
	if st1 == st0 {
		t.Fatal("Stamp must change after toggle_modified")
	}
	p.Do(page.Search{Rune: 'm'}, s)
	st2 := p.stamp(s)
	if st2 == st1 {
		t.Fatal("Stamp must change after search")
	}
	p.Do(page.Search{Op: "clear"}, s)
	p.Do(page.Column{Step: -1}, s) // focus Left Nav Rail
	st3 := p.stamp(s)
	if st3 == st2 || p.Facts(s).Extra["atlasFocus"] != "rail" {
		t.Fatalf("Stamp and atlasFocus must update when focusing Left Nav Rail (st3=%q focus=%q)", st3, p.Facts(s).Extra["atlasFocus"])
	}
	p.Do(page.Select{Index: 3}, s) // move to first category in rail
	st4 := p.stamp(s)
	if st4 == st3 {
		t.Fatal("Stamp must change when switching category in Left Nav Rail")
	}
}

func TestAtlasNarrowWidthAndKeyboardControls(t *testing.T) {
	s := sampleAtlasWorld()
	p := Spec().New()
	p.Do(Tab(3), s)

	// Narrow width (< 76 cols) collapses Left Nav Rail to top category chips.
	_, narrowFrame := renderAtlas(p, s, 68, 22, true)
	if strings.Contains(narrowFrame, "CATEGORIES") {
		t.Fatalf("narrow viewport (<76 cols) should collapse Left Nav Rail:\n%s", narrowFrame)
	}
	if !strings.Contains(narrowFrame, "All") || !strings.Contains(narrowFrame, "Off-Limits") {
		t.Fatalf("narrow viewport should render clickable top category chips:\n%s", narrowFrame)
	}

	// Keyboard space on bool setting toggles via record.set.
	p.Do(page.Settle{W: 140, H: 26}, s)
	p.Do(page.Reveal{Record: s.byKind["setting"][1]}, s) // ui.mouse (bool)
	fx := p.Do(page.Command{Name: "atlas_toggle"}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.set" || run.Args["id"] != "ui.mouse" || run.Args["value"] != false {
		t.Fatalf("space on bool setting emitted %#v, want record.set ui.mouse=false", fx)
	}

	// Keyboard space on enum setting cycles to next option via record.set.
	p.Do(page.Reveal{Record: s.byKind["setting"][2]}, s) // mux.layout (currently "columns")
	fx = p.Do(page.Command{Name: "atlas_toggle"}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.set" || run.Args["id"] != "mux.layout" || run.Args["value"] != "stack" {
		t.Fatalf("space on enum setting emitted %#v, want record.set mux.layout=stack", fx)
	}

	// Keyboard +/- on int setting steps via record.set; R resets via setting.reset.
	p.Do(page.Reveal{Record: s.byKind["setting"][3]}, s) // ui.fps_cap (90)
	fx = p.Do(page.Command{Name: "widen_col"}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "record.set" || run.Args["id"] != "ui.fps_cap" || run.Args["value"] != 95 {
		t.Fatalf("+ on int setting emitted %#v, want record.set ui.fps_cap=95", fx)
	}
	fx = p.Do(page.Command{Name: "reset_setting"}, s)
	if run, ok := fx[0].(page.Run); !ok || run.Action != "setting.reset" || run.Args["id"] != "ui.fps_cap" {
		t.Fatalf("R on setting emitted %#v, want setting.reset ui.fps_cap", fx)
	}
}

func TestConfigSpecSubtabStepsTabsEvenWithSpatialAtlas(t *testing.T) {
	s := sampleAtlasWorld()
	spec := Spec()
	p := spec.New()
	p.Do(Tab(3), s) // Settings tab with Spatial Atlas active
	p.Do(page.Settle{W: 140, H: 26}, s)
	if got := p.Facts(s).Extra["filterTargetKind"]; got != "setting" {
		t.Fatalf("expected setting tab before step_tab, got %q", got)
	}
	in, _ := spec.Cycles(cycles.Subtab, func(when string) bool { return when == "" })
	if in == nil {
		t.Fatal("Config Spec().Cycles must handle cycles.Subtab")
	}
	cmd, ok := in.(page.Command)
	if !ok || cmd.Name != "step_tab" || cmd.N != 1 {
		t.Fatalf("Subtab cycle intent = %#v, want page.Command{Name: step_tab, N: 1}", in)
	}
	p.Do(in, s)
	if got := p.Facts(s).Extra["filterTargetKind"]; got == "setting" {
		t.Fatalf("Subtab cycle stayed trapped on Settings tab (kind=%q)", got)
	}
}

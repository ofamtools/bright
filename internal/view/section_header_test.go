package view

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/sectionhead"
)

type settingFake struct {
	fake
	settings map[string]string
}

func (s settingFake) Record(ref domain.Ref) (domain.Record, bool) {
	if ref.Kind == "setting" {
		if val, ok := s.settings[ref.ID]; ok {
			return domain.Record{Kind: "setting", ID: ref.ID, Props: map[string]any{"value": val}}, true
		}
	}
	return s.fake.Record(ref)
}

func screenRow(scr *render.Screen, y, w int) string {
	var b strings.Builder
	for x := range w {
		r := scr.CellAt(x, y).Rune
		if r == 0 {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

func TestSectionHeaderComponentRegistered(t *testing.T) {
	if !slices.Contains(Components(), showsSectionHeader) {
		t.Fatalf("Components() missing %q: %v", showsSectionHeader, Components())
	}
}

func TestSectionHeaderRenderVariantsAndProps(t *testing.T) {
	pal := render.DefaultPalette()
	root := domain.Record{
		Kind: "task",
		ID:   "t1",
		Props: map[string]any{
			"title":  "Refactor Renderer",
			"status": "open",
		},
	}

	layout := map[string]any{
		"show": "stack",
		"parts": []any{
			map[string]any{
				"name":         "roomy_hdr",
				"show":         "section_header",
				"glyph":        "▸",
				"title":        "{title}",
				"subtitle":     "status: {status}",
				"right":        "ACTIVE · 3",
				"tone":         "cyan",
				"subtitleTone": "muted",
				"rightTone":    "amber",
			},
			map[string]any{
				"name":     "rule_hdr",
				"show":     "section_header",
				"title":    "History",
				"right":    "2",
				"variant":  "rule",
				"ruleTone": "border",
			},
			map[string]any{
				"name":    "compact_hdr",
				"show":    "section_header",
				"title":   "Dense",
				"variant": "compact",
			},
			map[string]any{
				"name":      "custom_pad_hdr",
				"show":      "section_header",
				"title":     "Custom",
				"padTop":    0,
				"padBottom": 0,
				"padX":      4,
			},
			map[string]any{
				"name":    "omit_top_hdr",
				"show":    "section_header",
				"title":   "First",
				"omitTop": true,
			},
		},
	}

	v, err := Parse(stored("hdrs", layout))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	b, err := v.Bind(root, fake{}, domain.Facts{})
	if err != nil {
		t.Fatalf("Bind failed: %v", err)
	}

	// Expected heights in head:
	// roomy_hdr (3) + rule_hdr (2) + compact_hdr (1) + custom_pad_hdr (1) + omit_top_hdr (2) = 9.
	if got := b.HeadHeight(70, 0); got != 9 {
		t.Fatalf("HeadHeight = %d, want 9", got)
	}

	scr := render.NewScreen(70, 14)
	scr.BeginFrame(pal.Bg)
	b.Draw(Frame{
		Screen:  scr,
		Area:    render.Rect{X: 0, Y: 0, W: 70, H: 14},
		Palette: pal,
	})

	// roomy_hdr occupies rows 0..2: row 0 blank, row 1 text with 2-cell left/right padding, row 2 blank.
	if strings.TrimSpace(screenRow(scr, 0, 70)) != "" {
		t.Errorf("roomy top pad row 0 should be blank, got %q", screenRow(scr, 0, 70))
	}
	row1 := screenRow(scr, 1, 70)
	if !strings.HasPrefix(row1, "  ▸ Refactor Renderer") || !strings.Contains(row1, "status: open") || !strings.HasSuffix(row1, "ACTIVE · 3  ") {
		t.Errorf("roomy text row 1 mismatch: %q", row1)
	}
	if strings.TrimSpace(screenRow(scr, 2, 70)) != "" {
		t.Errorf("roomy bottom pad row 2 should be blank, got %q", screenRow(scr, 2, 70))
	}

	// rule_hdr occupies rows 3..4: row 3 blank, row 4 hairline rule.
	if strings.TrimSpace(screenRow(scr, 3, 70)) != "" {
		t.Errorf("rule top pad row 3 should be blank, got %q", screenRow(scr, 3, 70))
	}
	row4 := screenRow(scr, 4, 70)
	if !strings.Contains(row4, "History") || !strings.Contains(row4, "─") || !strings.HasSuffix(row4, "2  ") {
		t.Errorf("rule text row 4 mismatch: %q", row4)
	}

	// compact_hdr occupies row 5 with 1-cell left padding.
	row5 := screenRow(scr, 5, 70)
	if !strings.HasPrefix(row5, " Dense") {
		t.Errorf("compact row 5 mismatch: %q", row5)
	}

	// custom_pad_hdr (padTop=0, padBottom=0, padX=4) occupies row 6 with 4-cell left padding.
	row6 := screenRow(scr, 6, 70)
	if !strings.HasPrefix(row6, "    Custom") {
		t.Errorf("custom_pad_hdr row 6 mismatch: %q", row6)
	}

	// omit_top_hdr occupies rows 7..8 (text on row 7, bottom pad on row 8).
	row7 := screenRow(scr, 7, 70)
	if !strings.HasPrefix(row7, "  First") {
		t.Errorf("omit_top_hdr row 7 mismatch: %q", row7)
	}
	if strings.TrimSpace(screenRow(scr, 8, 70)) != "" {
		t.Errorf("omit_top_hdr bottom pad row 8 should be blank, got %q", screenRow(scr, 8, 70))
	}

	// Verify pal.Focus is never used on any section_header cell.
	for y := range 9 {
		for x := range 70 {
			c := scr.CellAt(x, y)
			if c.FG == pal.Focus || c.BG == pal.Focus {
				t.Fatalf("section_header painted pal.Focus at (%d,%d)", x, y)
			}
		}
	}
}

func TestSectionHeaderInheritsSettingVariantAndAllowsNodeOverride(t *testing.T) {
	root := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Item"}}
	layout := map[string]any{
		"show": "stack",
		"parts": []any{
			map[string]any{"show": "section_header", "title": "Inherited"},
			map[string]any{"show": "section_header", "title": "Explicit", "variant": "roomy"},
		},
	}
	v, err := Parse(stored("inherit", layout))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		setting string
		wantH   int
	}{
		{"", sectionhead.Height(sectionhead.Header{Variant: sectionhead.VariantRoomy}) + 3},
		{"compact", 1 + 3},
		{"rule", 2 + 3},
		{"roomy", 3 + 3},
	} {
		src := settingFake{settings: map[string]string{}}
		if tc.setting != "" {
			src.settings[domain.SectionHeaderStyleSetting] = tc.setting
		}
		b, err := v.Bind(root, src, domain.Facts{})
		if err != nil {
			t.Fatalf("setting %q: Bind error: %v", tc.setting, err)
		}
		if got := b.HeadHeight(60, 0); got != tc.wantH {
			t.Errorf("setting %q: HeadHeight = %d, want %d", tc.setting, got, tc.wantH)
		}
	}
}

func TestSectionHeaderSpotHeightAndClipping(t *testing.T) {
	pal := render.DefaultPalette()
	root := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Demo"}}
	v, err := Parse(stored("spots_hdr", section(
		map[string]any{"show": "section_header", "title": "Section One"},
		map[string]any{"show": "text", "text": "body row"},
	)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := v.Bind(root, fake{}, domain.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	// Spot 0 is inside a titled section (+2 for section title/rule) plus 3 for roomy section_header = 5.
	if got := b.SpotHeight(0, true, 60); got != 5 {
		t.Fatalf("SpotHeight(0, true) = %d, want 5", got)
	}

	// Verify clipping when bottom allows fewer rows than Height(3).
	scr := render.NewScreen(40, 6)
	scr.BeginFrame(pal.Bg)
	f := Frame{Screen: scr, Area: render.Rect{X: 0, Y: 0, W: 40, H: 2}, Palette: pal}
	hdr := sectionhead.Header{Title: "Clipped", Variant: sectionhead.VariantRoomy}
	taken := row{kind: showsSectionHeader, sectionHdr: &hdr}.draw(f, 0, 0, 40, 2, pal.Bg)
	if taken != 2 {
		t.Fatalf("clipped draw took %d rows, want 2", taken)
	}
	for y := 2; y < 6; y++ {
		if strings.TrimSpace(screenRow(scr, y, 40)) != "" {
			t.Errorf("painted below bottom at row %d: %q", y, screenRow(scr, y, 40))
		}
	}
}

func TestCheckValidatesSectionHeaderProps(t *testing.T) {
	l := lib{}

	valid := stored("valid_hdr", `{
		"show": "stack",
		"parts": [
			{
				"show": "section_header",
				"title": "{summary}",
				"subtitle": "turn details",
				"right": "4",
				"glyph": "▸",
				"variant": "rule",
				"tone": "cyan",
				"subtitleTone": "muted",
				"rightTone": "amber",
				"ruleTone": "border",
				"padX": 2,
				"padTop": 1,
				"padBottom": 0,
				"omitTop": false
			}
		]
	}`)
	valid.Props["noun"] = "turn"
	if err := Check(valid, l).Added(Report{}); err != nil {
		t.Fatalf("valid section_header rejected: %v", err)
	}

	// Slots and Format round-trip cleanly.
	slots, err := Slots(valid, func(string) (domain.Record, bool) { return domain.Record{}, false })
	if err != nil || len(slots) != 2 || slots[1].Show != showsSectionHeader || slots[1].Now != `"{summary}"` {
		t.Fatalf("Slots = %+v, err=%v", slots, err)
	}
	if formatted := Format(valid.Props); !strings.Contains(formatted, `"show": "section_header"`) {
		t.Fatalf("Format missing section_header: %s", formatted)
	}

	for slot, want := range map[string]string{
		`{"show":"section_header"}`:                               `section_header needs a title`,
		`{"show":"section_header","title":"X","variant":"giant"}`: `unknown variant "giant"`,
		`{"show":"section_header","title":"X","tone":"focus"}`:    `unknown tone "focus"`,
		`{"show":"section_header","title":"X","ruleTone":"nope"}`: `unknown ruleTone "nope"`,
		`{"show":"section_header","title":"X","padX":1.5}`:        `padX must be a whole number`,
		`{"show":"section_header","title":"X","omitTop":"yes"}`:   `omitTop is true or false`,
		`{"show":"section_header","title":"{respnse}"}`:           `unknown property "respnse"`,
		`{"show":"section_header","title":"X","bogus":1}`:         `a slot has no "bogus"`,
		`{"show":"text","text":"X","padTop":1}`:                   `a slot has no "padTop"`,
	} {
		rec := stored("bad_hdr", `{"show":"stack","parts":[`+slot+`]}`)
		rec.Props["noun"] = "turn"
		if err := Check(rec, l).Added(Report{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\n got: %v\nwant substring: %s", slot, err, want)
		}
	}
}

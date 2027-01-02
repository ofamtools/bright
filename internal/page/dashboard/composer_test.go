package dashboard

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/render"
)

func TestDashboardComposerCenteredPlacementNavClickFocusAndOptOut(t *testing.T) {
	now := time.Unix(1000, 0)
	baseRecs := []domain.Record{
		{Kind: "pipeline", ID: "pipe-rel", Props: map[string]any{"title": "Release Train"}},
		{
			Kind:      "run",
			ID:        "run-live-1",
			CreatedAt: now.Add(-60 * time.Second),
			UpdatedAt: now.Add(-5 * time.Second),
			Props:     map[string]any{"title": "Release Train", "pipelineId": "pipe-rel", "status": "running", "currentStep": "Verify"},
		},
		{Kind: "task", ID: "task-1", Props: map[string]any{"title": "Ship omni composer", "status": "open"}},
	}

	makeSnap := func(composerOn bool) activeRunSnap {
		return activeRunSnap{
			pagerSnap: pagerSnap{
				flags: map[string]bool{
					domain.DashboardSmoothSetting:               false,
					domain.DashboardActivePipelinesStripSetting: true,
					domain.DashboardOmniComposerSetting:         composerOn,
				},
				recs: baseRecs,
			},
		}
	}

	t.Run("centered directly below Active Releases and above 2-column split cards", func(t *testing.T) {
		snap := makeSnap(true)
		p := newPage()
		p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)

		compRect := p.view.ComposerRect()
		if compRect.W < 48 || compRect.H < 3 {
			t.Fatalf("unexpected composer rect: %+v", compRect)
		}
		if compRect.X <= 0 {
			t.Fatalf("expected horizontally centered composer on wide screen, got X=%d (W=%d)", compRect.X, compRect.W)
		}
		if len(p.view.Cards) == 0 || compRect.Y+compRect.H >= p.view.Cards[0].Y {
			t.Fatalf("expected composer (Y=%d..%d) strictly above first card (Y=%d)", compRect.Y, compRect.Y+compRect.H, p.view.Cards[0].Y)
		}

		scr, text := renderFrame(p, snap, 160, 44)
		activeIdx := strings.Index(text, "ACTIVE RELEASES & PIPELINES")
		compIdx := strings.Index(text, "Ask #ask:medium")
		cardIdx := strings.Index(text, "+ New agent")
		if activeIdx < 0 || compIdx < 0 || cardIdx < 0 {
			t.Fatalf("missing expected regions (active=%d comp=%d card=%d):\n%s", activeIdx, compIdx, cardIdx, text)
		}
		if !(activeIdx < compIdx && compIdx < cardIdx) {
			t.Fatalf("wrong vertical order: active=%d comp=%d card=%d (want active < comp < card)", activeIdx, compIdx, cardIdx)
		}

		// Unfocused composer must NEVER use pal.Focus chrome.
		pal := render.DefaultPalette()
		onScreen := p.ComposerRect() // where it was drawn: the sheet scrolls to the focused card
		if onScreen.W != compRect.W || onScreen.H != compRect.H {
			t.Fatalf("composer drawn at %+v, want the size of %+v", onScreen, compRect)
		}
		for y := onScreen.Y; y < onScreen.Y+onScreen.H; y++ {
			for x := onScreen.X; x < onScreen.X+onScreen.W; x++ {
				cell := scr.CellAt(x, y)
				if cell.FG == pal.Focus || cell.BG == pal.Focus {
					t.Fatalf("unfocused composer leaked pal.Focus at (%d,%d): %+v", x, y, cell)
				}
			}
		}

		// Hit zone ZoneComposer is registered across the composer box.
		hits := findHits(scr, 160, 44, sheet.ZoneComposer)
		if !hits["composer"] {
			t.Fatalf("missing ZoneComposer hit zone in rendered frame")
		}
	})

	t.Run("StopComposer j/k navigation stays Normal mode; click/Enter/i enters Insert mode", func(t *testing.T) {
		snap := makeSnap(true)
		p := newPage()
		p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)

		stops, _ := p.view.Stops(0)
		compStop := -1
		for i, st := range stops {
			if st.Section == sheet.StopComposer {
				compStop = i
				break
			}
		}
		if compStop <= 1 {
			t.Fatalf("expected StopComposer after StopGauge & StopActiveFlow, got index %d in %+v", compStop, stops)
		}
		if stops[compStop-1].Section != sheet.StopActiveFlow || stops[compStop+1].Section < 0 {
			t.Fatalf("StopComposer should sit between StopActiveFlow and first section card: %+v", stops)
		}

		// Selecting StopComposer via keyboard motion focuses it in Normal mode (NOT Insert mode!).
		effs := p.Do(page.Select{Index: compStop}, snap)
		if len(effs) != 0 || !p.view.OnComposer || p.composerEditing {
			t.Fatalf("motion to StopComposer must stay in Normal mode: effs=%+v OnComposer=%v editing=%v", effs, p.view.OnComposer, p.composerEditing)
		}

		// Focused composer DOES use pal.Focus border chrome.
		focusedScr, _ := renderFrame(p, snap, 160, 44)
		pal := render.DefaultPalette()
		compRect := p.view.ComposerRect()
		if cell := focusedScr.CellAt(compRect.X, sheet.HeaderRows+compRect.Y); cell.FG != pal.Focus {
			t.Fatalf("focused composer top-left border FG=%v, want pal.Focus=%v", cell.FG, pal.Focus)
		}

		// Pressing Enter (activate) on StopComposer enters Insert mode.
		actEff := p.Do(page.Command{Name: "activate"}, snap)
		if len(actEff) != 1 || actEff[0] != (page.Mode{Insert: true}) || !p.composerEditing {
			t.Fatalf("activate on StopComposer = %+v (editing=%v), want Mode{Insert:true}", actEff, p.composerEditing)
		}

		// Typing updates live deterministic route preview immediately.
		for _, r := range "#ask:medium why?" {
			p.Do(page.Type{Rune: r}, snap)
		}
		if !strings.Contains(p.view.ComposerRoute, "My Question (medium) + Spawn") {
			t.Fatalf("live route preview = %q, want My Question (medium) + Spawn", p.view.ComposerRoute)
		}
		_, editText := renderFrame(p, snap, 160, 44)
		if !strings.Contains(editText, "INSERT") || !strings.Contains(editText, "My Question (medium) + Spawn") {
			t.Fatalf("editing frame missing INSERT pill or live route preview:\n%s", editText)
		}

		// Live route preview also resolves #profile title alongside + Spawn.
		snapProf := makeSnap(true)
		snapProf.recs = append(append([]domain.Record{}, baseRecs...),
			domain.Record{Kind: "profile", ID: "claude-opus", Props: map[string]any{"title": "Claude · Opus"}},
			domain.Record{Kind: "tag", ID: "tag-opus", Props: map[string]any{"name": "opus", "strip": true, "profileId": "claude-opus"}},
			domain.Record{Kind: "tag", ID: "tag-agent", Props: map[string]any{"name": "agent", "strip": true, "makes": "agent_task", "spawnsPane": true}},
		)
		pProf := newPage()
		pProf.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snapProf)
		pProf.Do(page.Command{Name: "compose"}, snapProf)
		for _, r := range "#agent fix the test #opus" {
			pProf.Do(page.Type{Rune: r}, snapProf)
		}
		wantBadge := "⚡ Agent Task + Spawn · #opus (Claude · Opus)"
		if pProf.view.ComposerRoute != wantBadge {
			t.Fatalf("profile-enriched route preview = %q, want %q", pProf.view.ComposerRoute, wantBadge)
		}

		// Esc (leave) exits Insert mode while preserving draft text.
		leaveEff := p.Do(page.Command{Name: "leave"}, snap)
		if len(leaveEff) != 1 || leaveEff[0] != (page.Mode{Insert: false}) || p.composerEditing {
			t.Fatalf("leave = %+v (editing=%v), want Mode{Insert:false}", leaveEff, p.composerEditing)
		}

		// Clicking ZoneComposer re-enters Insert mode immediately.
		clickEff := p.Do(page.Click{Kind: sheet.ZoneComposer, ID: "composer"}, snap)
		if len(clickEff) != 1 || clickEff[0] != (page.Mode{Insert: true}) || !p.composerEditing {
			t.Fatalf("click ZoneComposer = %+v (editing=%v), want Mode{Insert:true}", clickEff, p.composerEditing)
		}
	})

	t.Run("opt-out ui.dashboard_omni_composer=false hides composer and removes StopComposer", func(t *testing.T) {
		snapOn := makeSnap(true)
		pOn := newPage()
		pOn.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snapOn)
		cardYWith := pOn.view.Cards[0].Y

		snapOff := makeSnap(false)
		pOff := newPage()
		pOff.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snapOff)
		cardYWithout := pOff.view.Cards[0].Y

		if cardYWithout >= cardYWith {
			t.Fatalf("expected cards to move up when composer is opted out: with=%d without=%d", cardYWith, cardYWithout)
		}
		for _, st := range func() []sheet.Stop { s, _ := pOff.view.Stops(0); return s }() {
			if st.Section == sheet.StopComposer {
				t.Fatalf("StopComposer should not exist when ui.dashboard_omni_composer=false")
			}
		}
		scrOff, textOff := renderFrame(pOff, snapOff, 160, 44)
		if strings.Contains(textOff, "Ask #ask:medium") {
			t.Errorf("opted-out frame still rendered composer placeholder:\n%s", textOff)
		}
		if hits := findHits(scrOff, 160, 44, sheet.ZoneComposer); len(hits) > 0 {
			t.Errorf("opted-out frame still emitted ZoneComposer hits: %v", hits)
		}
	})

	t.Run("4-line default height via ui.dashboard_omni_composer_lines and rendered ComposerRect", func(t *testing.T) {
		snapDefault := makeSnap(true)
		p := newPage()
		p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snapDefault)
		if got := p.view.ComposerRect().H; got != 6 {
			t.Fatalf("default empty composer box height = %d, want 6 (4 body lines + 2 borders)", got)
		}

		// Drawing populates the screen-space ComposerRect on dashboard.Page.
		renderFrame(p, snapDefault, 160, 44)
		screenRect := p.ComposerRect()
		if screenRect.W < 48 || screenRect.H != 6 || screenRect.X <= 0 || screenRect.Y < sheet.HeaderRows {
			t.Fatalf("unexpected rendered ComposerRect: %+v", screenRect)
		}

		// Custom ui.dashboard_omni_composer_lines=6 expands visible body lines to 6 (height 8).
		snapTall := makeSnap(true)
		snapTall.recs = append(append([]domain.Record{}, baseRecs...), domain.Record{
			Kind:  "setting",
			ID:    domain.DashboardOmniComposerLinesSetting,
			Props: map[string]any{"value": 6},
		})
		pTall := newPage()
		pTall.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snapTall)
		if got := pTall.view.ComposerRect().H; got != 8 {
			t.Fatalf("6-line composer box height = %d, want 8 (6 body lines + 2 borders)", got)
		}
	})

	t.Run("#config morphs composer to single-line with keycap card grid below and Tab toggles edit rebind", func(t *testing.T) {
		formRec := domain.Record{
			Kind: domain.CodedFormKind,
			ID:   "form-model",
			Props: map[string]any{
				"title":           "Model & Harness Config",
				"triggers":        []any{"config", "edit", "model", "c"},
				"compositionMode": "absolute",
				"conflictMode":    "replace",
				"autoInfer":       true,
				"facets": []any{
					map[string]any{"id": "harness", "label": "Harness", "tone": "cyan", "order": 1},
					map[string]any{"id": "model", "label": "Model", "tone": "violet", "order": 2},
					map[string]any{"id": "effort", "label": "Effort", "tone": "amber", "order": 3},
				},
				"options": []any{
					map[string]any{"code": "a", "facet": "harness", "value": "antigravity", "label": "Antigravity"},
					map[string]any{"code": "c", "facet": "harness", "value": "claude", "label": "Claude"},
					map[string]any{"code": "n", "facet": "model", "value": "neon", "label": "Neon", "requires": map[string]any{"harness": []any{"antigravity"}}},
					map[string]any{"code": "o", "facet": "model", "value": "opus", "label": "Opus", "requires": map[string]any{"harness": []any{"claude"}}},
					map[string]any{"code": "h", "facet": "effort", "value": "high", "label": "High"},
				},
			},
		}
		snap := makeSnap(true)
		snap.recs = append(append([]domain.Record{}, baseRecs...), formRec)
		p := newPage()
		p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)
		p.Do(Act("compose", ""), snap)
		for _, r := range "#config nh" {
			p.Do(page.Type{Rune: r}, snap)
		}
		p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)

		if got := p.view.ComposerRect().H; got != 3 {
			t.Fatalf("coded-form single-line box height = %d, want 3 (1 body line + 2 borders)", got)
		}
		scr, frameText := renderFrame(p, snap, 160, 44)
		if !strings.Contains(frameText, "Harness") || !strings.Contains(frameText, "Antigravity") || !strings.Contains(frameText, "[n] Neon") {
			t.Fatalf("expected multi-column coded form card grid in frame:\n%s", frameText)
		}
		if hits := findHits(scr, 160, 44, sheet.ZoneCodedOption); len(hits) == 0 {
			t.Fatalf("expected clickable ZoneCodedOption hits in coded form drawer")
		}

		// Tab toggles into EDIT CODES mode and typing a letter emits a persisting page.Patch.
		p.Do(Act("codeform_toggle_mode", ""), snap)
		effs := p.Do(page.Type{Rune: 'z'}, snap)
		patched := false
		for _, e := range effs {
			if pt, ok := e.(page.Patch); ok && pt.Ref == (domain.Ref{Kind: domain.CodedFormKind, ID: "form-model"}) {
				patched = true
			}
		}
		if !patched {
			t.Fatalf("expected rebinding in EDIT mode to emit page.Patch on coded_form:form-model, got %+v", effs)
		}

		// Opt-out ui.dashboard_omni_coded_forms=false keeps the normal 4-line composer.
		snapOff := makeSnap(true)
		snapOff.recs = append(append([]domain.Record{}, baseRecs...), formRec, domain.Record{
			Kind:  "setting",
			ID:    domain.DashboardOmniCodedFormsSetting,
			Props: map[string]any{"value": false},
		})
		pOff := newPage()
		pOff.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snapOff)
		pOff.Do(Act("compose", ""), snapOff)
		for _, r := range "#config nh" {
			pOff.Do(page.Type{Rune: r}, snapOff)
		}
		pOff.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snapOff)
		if got := pOff.view.ComposerRect().H; got != 6 {
			t.Fatalf("opted-out coded forms composer height = %d, want 6", got)
		}
	})
}

func TestComposerEditClearsWheelingAndSnapsBack(t *testing.T) {
	snap := activeRunSnap{
		pagerSnap: pagerSnap{
			flags: map[string]bool{
				domain.DashboardSmoothSetting:       false,
				domain.DashboardOmniComposerSetting: true,
			},
		},
	}
	p := newPage()
	p.Do(page.Settle{W: 160, H: 44, Scrolloff: 3}, snap)
	p.Do(Act("compose", ""), snap)
	p.Do(page.Wheel{Delta: 9}, snap)
	if !p.wheeling {
		t.Fatal("expected Wheel to set p.wheeling = true")
	}
	p.Do(page.Type{Rune: 'a'}, snap)
	if p.wheeling {
		t.Fatal("expected typing in composer to clear p.wheeling so composer snaps back into view")
	}
	p.Do(page.Wheel{Delta: 9}, snap)
	p.Do(page.ReplaceText{Back: 1, Text: "b"}, snap)
	if p.wheeling {
		t.Fatal("expected ReplaceText in composer to clear p.wheeling")
	}
}

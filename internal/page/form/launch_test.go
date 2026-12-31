package form

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type launchSnap struct {
	page.Snapshot
	records map[string][]domain.Record
	rels    []domain.Relation
	now     time.Time
	ver     int64
}

func (s *launchSnap) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(s.records[kind])
}

func (s *launchSnap) LivePanes() iter.Seq[domain.Record] {
	return slices.Values([]domain.Record(nil))
}

func (s *launchSnap) Relations(string) []domain.Relation { return s.rels }

func (s *launchSnap) Record(ref domain.Ref) (domain.Record, bool) {
	for _, rec := range s.records[ref.Kind] {
		if rec.ID == ref.ID {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func (s *launchSnap) Style(kind string) (string, string) {
	switch kind {
	case "profile":
		return "◈", "cyan"
	case "project":
		return "◈", "cyan"
	case "dir":
		return "⊞", "amber"
	default:
		return "◆", "cyan"
	}
}

func (s *launchSnap) Schemas() []domain.NounSchema { return nil }
func (s *launchSnap) Flag(string, bool) bool       { return true }
func (s *launchSnap) Now() time.Time               { return s.now }
func (s *launchSnap) Version() int64               { return s.ver }
func (s *launchSnap) Epoch() int64                 { return 0 }

func screenText(sc *render.Screen) string {
	w, h := sc.Size()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func newLaunchTestSnap() *launchSnap {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	return &launchSnap{
		now: now,
		ver: 1,
		records: map[string][]domain.Record{
			"harness": {
				{ID: "claude", Kind: "harness", Props: map[string]any{"title": "Claude Code"}},
				{ID: "codex", Kind: "harness", Props: map[string]any{"title": "OpenAI Codex"}},
				{ID: "antigravity", Kind: "harness", Props: map[string]any{"title": "Antigravity (agy)"}},
			},
			"profile": {
				{ID: "claude-opus", Kind: "profile", Props: map[string]any{
					"title": "Claude · Opus (high)", "harness": "claude", "model": "opus", "effort": "high", "permissionMode": "default",
				}},
				{ID: "codex-high", Kind: "profile", Props: map[string]any{
					"title": "Codex · Default (high)", "harness": "codex", "model": "default", "effort": "high", "permissionMode": "auto",
				}},
				{ID: "agy-neon", Kind: "profile", Props: map[string]any{
					"title": "Antigravity · Neon", "harness": "antigravity", "model": "neon", "effort": "max", "permissionMode": "auto", "extraArgs": "--effort max",
				}},
			},
			"project": {
				{ID: "proj-bright", Kind: "project", Props: map[string]any{
					"title": "bright", "icon": "◈", "color": "cyan", "status": "active",
					"cwd":  "/work/bright/main",
					"dirs": []string{"/work/bright/main", "/work/bright/recent-wt", "/work/bright/frequent-wt"},
				}},
				{ID: "proj-video", Kind: "project", Props: map[string]any{
					"title": "video ideas", "icon": "▶", "color": "amber", "status": "active",
					"cwd":  "/work/video",
					"dirs": []string{"/work/video"},
				}},
			},
			"dir": {
				{ID: "d1", Kind: "dir", Props: map[string]any{
					"title": "recent-wt", "path": "/work/bright/recent-wt", "projectId": "proj-bright",
					"useCount": 2, "lastUsedAt": now.Add(-5 * time.Minute).Format(time.RFC3339),
				}},
				{ID: "d2", Kind: "dir", Props: map[string]any{
					"title": "frequent-wt", "path": "/work/bright/frequent-wt", "projectId": "proj-bright",
					"useCount": 25, "lastUsedAt": now.Add(-3 * time.Hour).Format(time.RFC3339),
				}},
				{ID: "d3", Kind: "dir", Props: map[string]any{
					"title": "main", "path": "/work/bright/main", "projectId": "proj-bright",
					"useCount": 10, "lastUsedAt": now.Add(-24 * time.Hour).Format(time.RFC3339),
				}},
				{ID: "d4", Kind: "dir", Props: map[string]any{
					"title": "video", "path": "/work/video", "projectId": "proj-video",
					"useCount": 50, "lastUsedAt": now.Add(-1 * time.Minute).Format(time.RFC3339),
				}},
			},
		},
	}
}

func TestLaunchStripsHaveNoSpacesInsideAndOneBeforeThePlus(t *testing.T) {
	snap := newLaunchTestSnap()
	spec := LaunchSpec(LaunchAsk{
		Title:     "Dispatch Agent",
		ProfileID: "claude-opus",
		ProjectID: "proj-bright",
	})
	lp := spec.New().(*Launch)
	sc := render.NewScreen(96, 22)
	pal := render.DefaultPalette()

	lp.Do(page.Settle{W: 96, H: 22}, snap)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{X: 0, Y: 0, W: 96, H: 22}, Palette: pal}, snap)
	out := screenText(sc)

	// 3 profiles side by side, a space and `+` -> "◈◈◈ +"
	if !strings.Contains(out, "◈◈◈ +") {
		t.Fatalf("expected zero-gap profile icon strip '◈◈◈ +', got:\n%s", out)
	}
	// 2 projects side by side, a space and `+` -> "◈▶ +"
	if !strings.Contains(out, "◈▶ +") {
		t.Fatalf("expected zero-gap project icon strip '◈▶ +', got:\n%s", out)
	}
	// 4 dirs side by side, a space and `+` -> "⊞⊞⊞⊞ +"
	if !strings.Contains(out, "⊞⊞⊞⊞ +") {
		t.Fatalf("expected zero-gap cwd icon strip '⊞⊞⊞⊞ +', got:\n%s", out)
	}
	// The `+` is clicked where it stands, and the empty cell before it is no icon.
	for x := range 96 {
		for y := range 22 {
			for _, z := range sc.HitsAt(x, y) {
				if z.ID == "+" && sc.CellAt(x, y).Rune != '+' || strings.HasPrefix(z.Kind, "launch_") && z.Kind != "launch_prompt" && sc.CellAt(x, y).Rune == ' ' {
					t.Errorf("%s %q is clicked at %d,%d, where %q stands", z.Kind, z.ID, x, y, sc.CellAt(x, y).Rune)
				}
			}
		}
	}
	// Details area displays focused profile's details below the strips.
	if !strings.Contains(out, "Claude Code") || !strings.Contains(out, "opus") {
		t.Fatalf("expected focused profile details below strips, got:\n%s", out)
	}
}

func TestLaunchCursorMovesDetailsAndPlusTriggersCreate(t *testing.T) {
	snap := newLaunchTestSnap()
	lp := LaunchSpec(LaunchAsk{
		Title:     "Launch Prompt",
		ProfileID: "claude-opus",
		ProjectID: "proj-bright",
	}).New().(*Launch)
	sc := render.NewScreen(96, 22)
	pal := render.DefaultPalette()

	// Move right twice onto agy-neon -> details update live!
	lp.Do(page.Column{Step: 1}, snap)
	lp.Do(page.Column{Step: 1}, snap)
	if lp.ProfileID() != "agy-neon" {
		t.Fatalf("ProfileID = %q, want agy-neon", lp.ProfileID())
	}
	sc.Clear(pal.Bg)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{X: 0, Y: 0, W: 96, H: 22}, Palette: pal}, snap)
	out := screenText(sc)
	if !strings.Contains(out, "Antigravity · Neon") || !strings.Contains(out, "--effort max") {
		t.Fatalf("expected details for focused agy-neon profile, got:\n%s", out)
	}

	// Move right once more onto `+` -> details show new profile prompt & Enter emits LaunchCreate.
	lp.Do(page.Column{Step: 1}, snap)
	sc.Clear(pal.Bg)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{X: 0, Y: 0, W: 96, H: 22}, Palette: pal}, snap)
	if out := screenText(sc); !strings.Contains(out, "+ New Agent Profile") {
		t.Fatalf("expected + New Agent Profile details when cursor is on +, got:\n%s", out)
	}
	effs := lp.Do(page.Command{Name: "activate"}, snap)
	if len(effs) != 1 {
		t.Fatalf("expected 1 effect on + activate, got %+v", effs)
	}
	res, ok := effs[0].(page.Result)
	if !ok {
		t.Fatalf("expected page.Result, got %T", effs[0])
	}
	create, ok := res.Value.(LaunchCreate)
	if !ok || create.Kind != "profile" {
		t.Fatalf("expected LaunchCreate{Kind: profile}, got %+v", res.Value)
	}
}

func TestLaunchProjectSwitchReranksCwdStrip(t *testing.T) {
	snap := newLaunchTestSnap()
	lp := LaunchSpec(LaunchAsk{
		Title:     "Launch Prompt",
		ProfileID: "claude-opus",
		ProjectID: "proj-bright",
	}).New().(*Launch)

	// Initial cwd must be proj-bright's most recently used dir (/work/bright/recent-wt),
	// followed by most often used (/work/bright/frequent-wt), then /work/bright/main, then /work/video.
	lp.Do(page.Select{Index: launchRowCwd}, snap)
	if lp.Cwd() != "/work/bright/recent-wt" {
		t.Fatalf("initial cwd = %q, want /work/bright/recent-wt (MRU in proj-bright)", lp.Cwd())
	}
	lp.Do(page.Column{Step: 1}, snap)
	if lp.Cwd() != "/work/bright/frequent-wt" {
		t.Fatalf("second cwd = %q, want /work/bright/frequent-wt (MFU after 1st in proj-bright)", lp.Cwd())
	}
	lp.Do(page.Column{Step: 1}, snap)
	if lp.Cwd() != "/work/bright/main" {
		t.Fatalf("third cwd = %q, want /work/bright/main", lp.Cwd())
	}
	lp.Do(page.Column{Step: 1}, snap)
	if lp.Cwd() != "/work/video" {
		t.Fatalf("fourth cwd = %q, want /work/video (non-project dir after project dirs)", lp.Cwd())
	}

	// Switch to Project row and move right onto proj-video -> Cwd immediately switches to /work/video!
	lp.Do(page.Select{Index: launchRowProject}, snap)
	lp.Do(page.Column{Step: 1}, snap)
	if lp.ProjectID() != "proj-video" {
		t.Fatalf("ProjectID = %q, want proj-video", lp.ProjectID())
	}
	if lp.Cwd() != "/work/video" {
		t.Fatalf("cwd after switching to proj-video = %q, want /work/video", lp.Cwd())
	}
}

func TestLaunchDrawChangesNothing(t *testing.T) {
	snap := newLaunchTestSnap()
	lp := LaunchSpec(LaunchAsk{ProfileID: "codex-high", ProjectID: "proj-video", Prompt: "hello", AllowPromptEdit: true}).New().(*Launch)
	canvas := page.Canvas{Screen: render.NewScreen(96, 22), Area: render.Rect{W: 96, H: 22}, Palette: render.DefaultPalette()}
	before := *lp
	lp.Draw(canvas, snap)
	if lp.synced != before.synced || lp.lastVersion != before.lastVersion || lp.cwd != before.cwd || lp.profileCur != before.profileCur || lp.projectCur != before.projectCur {
		t.Fatalf("Draw changed the page: %+v, before %+v", *lp, before)
	}
	lp.Do(page.Settle{W: 96, H: 22}, snap)
	if lp.ProfileCursor() != 1 || lp.ProjectCursor() != 1 || lp.Cwd() != "/work/video" {
		t.Fatalf("Settle must bring the cursors to what is chosen: %+v", *lp)
	}
}

func TestLaunchConfirmCarriesClearedProjectAndRequiresPrompt(t *testing.T) {
	snap := newLaunchTestSnap()
	confirmed := func(effects []page.Effect) (LaunchConfirmed, bool) {
		for _, e := range effects {
			if r, ok := e.(page.Result); ok {
				c, ok := r.Value.(LaunchConfirmed)
				return c, ok
			}
		}
		return LaunchConfirmed{}, false
	}
	for _, key := range []string{"confirm", "activate"} {
		lp := LaunchSpec(LaunchAsk{ProjectID: "proj-bright"}).New().(*Launch)
		lp.Do(page.Select{Index: launchRowProject}, snap)
		lp.Do(page.Command{Name: "clear_row"}, snap)
		if got, ok := confirmed(lp.Do(page.Command{Name: key}, snap)); !ok || got.ProjectID != "" || !got.ProjectCleared {
			t.Errorf("%s after clearing the project = %+v %v", key, got, ok)
		}
		lp.Do(page.Column{Step: 1}, snap)
		if got, _ := confirmed(lp.Do(page.Command{Name: key}, snap)); got.ProjectID != "proj-video" || got.ProjectCleared {
			t.Errorf("%s after choosing a project again = %+v", key, got)
		}
	}
	lp := LaunchSpec(LaunchAsk{Prompt: "  ", AllowPromptEdit: true, PromptRequired: true}).New().(*Launch)
	if _, ok := confirmed(lp.Do(page.Command{Name: "confirm"}, snap)); ok || lp.RowIndex() != launchRowPrompt {
		t.Errorf("a blank required prompt was confirmed, row %d", lp.RowIndex())
	}
}

func TestLaunchStaysOnAddAcrossSnapshotUpdates(t *testing.T) {
	snap := newLaunchTestSnap()
	lp := LaunchSpec(LaunchAsk{
		Title:           "Spawn Agent Pane",
		ProfileID:       "claude-opus",
		ProjectID:       "proj-bright",
		AllowPromptEdit: true,
	}).New().(*Launch)

	lp.Do(page.Select{Index: launchRowCwd}, snap)
	lp.Do(page.Command{Name: "strip_last"}, snap)
	if lp.CwdCursor() != 4 {
		t.Fatalf("CwdCursor on + = %d, want 4", lp.CwdCursor())
	}

	// A new dir arrives in the background while the modal is open -> cursor stays on `+`.
	snap.records["dir"] = append(snap.records["dir"], domain.Record{
		ID: "d5", Kind: "dir", Props: map[string]any{"title": "extra", "path": "/work/bright/extra", "projectId": "proj-bright"},
	})
	snap.ver++
	lp.Do(page.Column{Step: 0}, snap)
	if lp.CwdCursor() != 5 {
		t.Fatalf("CwdCursor after background dir add = %d, want 5 (+)", lp.CwdCursor())
	}

	// Stepping left leaves `+` onto the last dir; jumping to start returns to 0.
	lp.Do(page.Column{Step: -1}, snap)
	if lp.CwdCursor() != 4 {
		t.Fatalf("CwdCursor after step left = %d, want 4", lp.CwdCursor())
	}
	lp.Do(page.Command{Name: "strip_first"}, snap)
	if lp.CwdCursor() != 0 {
		t.Fatalf("CwdCursor after strip_first = %d, want 0", lp.CwdCursor())
	}
}

func TestLaunchAlwaysShowsFinalPromptPreviewAndUpdatesLive(t *testing.T) {
	snap := newLaunchTestSnap()
	lp := LaunchSpec(LaunchAsk{
		Title:           "Dispatch · Ship feature",
		ProfileID:       "claude-opus",
		ProjectID:       "proj-bright",
		AllowPromptEdit: true,
		PromptPreview: func(in LaunchPreviewInput) string {
			var parts []string
			if in.ProjectID != "" && !in.ProjectCleared {
				parts = append(parts, "Project: "+in.ProjectTitle+" ("+in.ProjectID+")")
			}
			if strings.TrimSpace(in.Prompt) != "" {
				parts = append(parts, strings.TrimSpace(in.Prompt))
			} else {
				parts = append(parts, "Work through the current task:")
			}
			parts = append(parts, "Task [tk-1] (todo): Ship feature")
			return strings.Join(parts, "\n\n")
		},
	}).New().(*Launch)

	sc := render.NewScreen(100, 28)
	pal := render.DefaultPalette()
	lp.Do(page.Settle{W: 100, H: 28}, snap)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 28}, Palette: pal}, snap)
	out := screenText(sc)

	// Cursor is on Profile (row 0), yet BOTH profile details and the auto-generated prompt preview show.
	if !strings.Contains(out, "Claude Code") {
		t.Fatalf("expected focused profile details, got:\n%s", out)
	}
	if !strings.Contains(out, "Prompt Preview") || !strings.Contains(out, "AUTO-GENERATED") {
		t.Fatalf("expected Prompt Preview with AUTO-GENERATED badge on Profile row, got:\n%s", out)
	}
	if !strings.Contains(out, "Project: bright (proj-bright)") || !strings.Contains(out, "Task [tk-1] (todo): Ship feature") {
		t.Fatalf("expected generated task prompt in preview, got:\n%s", out)
	}

	// Clearing Project immediately removes the Project line from the live preview.
	lp.Do(page.Select{Index: launchRowProject}, snap)
	lp.Do(page.Command{Name: "clear_row"}, snap)
	if got := lp.FinalPrompt(snap); strings.Contains(got, "Project:") {
		t.Fatalf("expected Project prefix removed after clearing project, got:\n%s", got)
	}

	// Focusing Prompt row with empty user input still shows the generated prompt (not empty help text).
	lp.Do(page.Select{Index: launchRowPrompt}, snap)
	sc.Clear(pal.Bg)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 28}, Palette: pal}, snap)
	out = screenText(sc)
	if !strings.Contains(out, "Prompt Preview") || !strings.Contains(out, "Task [tk-1] (todo): Ship feature") {
		t.Fatalf("expected Prompt row to show generated prompt preview, got:\n%s", out)
	}

	// Typing custom instructions updates the preview to FINAL PROMPT combining user + generated prompt.
	lp.Do(page.Command{Name: "edit_prompt"}, snap)
	for _, r := range "Focus on tests" {
		lp.Do(page.Type{Rune: r}, snap)
	}
	sc.Clear(pal.Bg)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 28}, Palette: pal}, snap)
	out = screenText(sc)
	if !strings.Contains(out, "FINAL PROMPT") || !strings.Contains(out, "Focus on tests") || !strings.Contains(out, "Task [tk-1] (todo): Ship feature") {
		t.Fatalf("expected combined custom + auto prompt preview while typing, got:\n%s", out)
	}
}

func TestLaunchFramedCardsModePillAndConfirmHitZone(t *testing.T) {
	snap := newLaunchTestSnap()
	lp := LaunchSpec(LaunchAsk{
		Title:           "New Prompt",
		ProfileID:       "claude-opus",
		ProjectID:       "proj-bright",
		AllowPromptEdit: true,
	}).New().(*Launch)
	pal := render.DefaultPalette()

	// Normal mode at 100x28: header mode pill, Target & Session card, Prompt Composer card, Inspector card, clickable launch_confirm.
	sc := render.NewScreen(100, 28)
	lp.Do(page.Settle{W: 100, H: 28}, snap)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 28}, Palette: pal}, snap)
	out := screenText(sc)
	for _, want := range []string{"New Prompt", "LAUNCH", "NORMAL", "TARGET & SESSION", "PROMPT", "PROFILE", "Claude Code"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in rendered Launch modal, got:\n%s", want, out)
		}
	}
	hit, ok := sc.FindHit("modal", "launch_confirm", "confirm", 0)
	if !ok {
		t.Fatalf("expected clickable launch_confirm hit zone in header")
	}
	for hx := hit.Rect.X; hx < hit.Rect.X+hit.Rect.W; hx++ {
		if sc.CellAt(hx, hit.Rect.Y).Rune == ' ' {
			t.Fatalf("launch_confirm hit zone contains space at (%d,%d)", hx, hit.Rect.Y)
		}
	}
	effs := lp.Do(page.Click{Kind: hit.Kind, ID: hit.ID, Index: hit.Index}, snap)
	if len(effs) == 0 {
		t.Fatalf("clicking launch_confirm produced no effects")
	}

	// Entering Prompt insert mode flips mode pill to INSERT and shows live editing counter.
	lp.Do(page.Command{Name: "edit_prompt"}, snap)
	for _, r := range "Ship it" {
		lp.Do(page.Type{Rune: r}, snap)
	}
	sc.Clear(pal.Bg)
	lp.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 28}, Palette: pal}, snap)
	out = screenText(sc)
	for _, want := range []string{"INSERT", "EDITING", "Ship it", "Prompt Preview"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q while editing prompt, got:\n%s", want, out)
		}
	}

	// Narrow layout (64x26) renders stacked Inspector + Prompt Preview cleanly without panicking.
	lp.Do(page.Command{Name: "stop_edit"}, snap)
	lp.Do(page.Select{Index: launchRowProfile}, snap)
	narrow := render.NewScreen(64, 26)
	lp.Do(page.Settle{W: 64, H: 26}, snap)
	lp.Draw(page.Canvas{Screen: narrow, Area: render.Rect{W: 64, H: 26}, Palette: pal}, snap)
	narrowOut := screenText(narrow)
	if !strings.Contains(narrowOut, "PROFILE") || !strings.Contains(narrowOut, "Prompt Preview") || !strings.Contains(narrowOut, "Ship it") {
		t.Fatalf("expected stacked Inspector and Prompt Preview at 64x26, got:\n%s", narrowOut)
	}
}

package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/data"
)

// bottom is the last line of the screen, where a search is typed.
func (u *hubUI) bottom() string {
	lines := strings.Split(strings.TrimRight(u.screen(), "\n"), "\n")
	return lines[len(lines)-1]
}

func (u *hubUI) typed(text string) { u.press(strings.Split(text, "")...) }

// The owner saw "Filter mode -> substring" on Config while it filtered with FUZZY.
func TestConfigFiltersByTheModeItNames(t *testing.T) {
	u := newHub(t, 170, 40)
	u.press("g", "8", "/")
	if got := u.bottom(); !strings.Contains(got, "FUZZY") {
		t.Fatalf("an empty search does not name its mode: %q", got)
	}
	const row = "Document & Artifact" // "dcmnt" is in it as a subsequence only
	u.typed("dcmnt")
	check := func(when, badge, name string, found bool) {
		t.Helper()
		got := u.screen()
		if !strings.Contains(got, badge) || strings.Contains(got, row) != found {
			t.Fatalf("%s: want %s and the row %v:\n%s", when, badge, found, got)
		}
		if name != "" && !strings.Contains(u.bottom(), "Filter mode -> "+name) {
			t.Fatalf("%s: the message says %q, want %s", when, u.bottom(), name)
		}
	}
	check("typing", "FUZZY", "", true)
	u.press("ctrl+m")
	check("ctrl+m while typing", "SUBSTR", "", false)
	if got := u.bottom(); !strings.Contains(got, "/ dcmnt") || !strings.Contains(got, "SUBSTR") {
		t.Fatalf("the line of the search does not name the mode: %q", got)
	}
	u.press("enter")
	check("enter", "SUBSTR", "substring", false)
	u.press("ctrl+m")
	check("ctrl+m after enter -> regex", "REGEX", "regex", false)
	u.press("ctrl+m")
	check("ctrl+m -> exact", "EXACT", "exact", false)
	u.press("ctrl+m")
	check("ctrl+m -> facet", "FACET", "facet", false)
	u.press("ctrl+m")
	check("ctrl+m wraps to fuzzy", "FUZZY", "fuzzy", true)

	u.press("ctrl+m", "g", ",")
	if got := u.screen(); u.a.ui.overlay != overlayPicker || !strings.Contains(got, "INSERT  >") || strings.Count(got, "SUBSTR") != 2 {
		t.Fatalf("a dialog opened next has another mode:\n%s", got)
	}
}

// enter on a match opens a form over the page. It has no filter, so it must not offer a mode.
func TestAFormDoesNotOfferAFilterMode(t *testing.T) {
	u := newHub(t, 170, 40)
	u.press("g", "8", "l", "l", "l", "/")
	u.typed("theme")
	u.press("enter")
	hasFilterCycle := func() bool {
		return slices.ContainsFunc(u.a.hintBindings(u.a.currentFacts()), func(b keymap.Binding) bool {
			return b.Action == "ui.filter_mode.cycle"
		})
	}
	if bot := u.bottom(); !strings.Contains(bot, "FUZZY") || !strings.Contains(bot, "^m") || !hasFilterCycle() {
		t.Fatalf("the filtered page does not offer filter mode cycling: %q", bot)
	}
	u.press("enter")
	if bot := u.bottom(); u.a.ui.overlay != overlayForm || strings.Contains(bot, "filter mode") || strings.Contains(bot, "FUZZY") || hasFilterCycle() {
		t.Fatalf("overlay %q: %q", u.a.ui.overlay, bot)
	}
}

func TestEveryPageWithAFilterModeUsesIt(t *testing.T) {
	const query = "zqxv"
	for _, tc := range []struct {
		id    pageID
		modes bool
	}{
		{"focus", true}, {"feed", true}, {"tasks", true}, {"today", true}, {"data", true}, {"pipelines", true},
		{"questions", true}, {"checklists", true}, {"agents", true}, {"schedules", true},
	} {
		t.Run(string(tc.id), func(t *testing.T) {
			u := newHub(t, 170, 45)
			if tc.id == pageAgents {
				u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
				u.mux.add("seed-pane", "Z1 Q2 X3 V4", "", "running")
				u.a.refreshCacheIfNeeded()
			}
			for kind, props := range map[string]map[string]any{
				"task":      {"title": "Z1 Q2 X3 V4", "status": "in_progress", "todayDate": time.Now().Format("2006-01-02")},
				"turn":      {"title": "Z1 Q2 X3 V4", "prompt": "Z1 Q2 X3 V4", "response": "ok", "status": "done"},
				"pipeline":  {"title": "Z1 Q2 X3 V4"},
				"lane":      {"title": "Z1 Q2 X3 V4", "laneStatus": "running"},
				"question":  {"title": "Z1 Q2 X3 V4", "status": "open", "direction": "from_agent"},
				"decision":  {"title": "Z1 Q2 X3 V4", "status": "open"},
				"checklist": {"title": "Z1 Q2 X3 V4"},
				"schedule":  {"title": "Z1 Q2 X3 V4", "cron": "0 9 * * *", "enabled": true},
			} {
				if tc.id == "focus" && (kind == "question" || kind == "decision") {
					continue // Focus shows what waits for an answer, whatever is typed
				}
				u.add(kind, "seed-"+kind, props)
			}
			u.a.openHostedPage(tc.id, nil)
			u.screen()
			for i := 0; tc.id == "data"; i++ {
				u.a.openHostedPage(tc.id, data.Noun(i))
				if f, _ := u.a.hostedFacts(); f.NewKind == "task" || i == 100 {
					break
				}
			}
			u.press("/")
			u.typed(query)
			if got := strings.Contains(u.bottom(), "FUZZY"); got != tc.modes {
				t.Fatalf("names a mode: %v, want %v: %q", got, tc.modes, u.bottom())
			}
			if !tc.modes {
				u.press("ctrl+m")
				if u.a.search.activeModalFilterMode() != filterModeFuzzy {
					t.Fatal("ctrl+m changed a mode that this page does not use")
				}
				return
			}
			if got := u.screen(); !strings.Contains(got, "Z1 Q2 X3 V4") {
				t.Fatalf("fuzzy does not find it:\n%s", got)
			}
			u.press("ctrl+m")
			if got := u.screen(); strings.Contains(got, "Z1 Q2 X3 V4") || !strings.Contains(u.bottom(), "SUBSTR") {
				t.Fatalf("substring still finds it:\n%s", got)
			}
		})
	}
}

func TestChangingTheFilterModeSettingWins(t *testing.T) {
	u := newHub(t, 170, 40)
	u.press("g", "8", "/", "ctrl+m", "esc")
	u.set("setting", "ui.modal_filter_mode", "value", "regex")
	u.screen()
	u.press("/")
	if !strings.Contains(u.bottom(), "REGEX") {
		t.Fatalf("the setting is regex: %q", u.bottom())
	}
}

// Result keeps the rows it found, so a mode changed in a dialog over it must reach it too.
func TestResultFollowsAModeChangedInADialog(t *testing.T) {
	h := newUI(t)
	h.palette("task.list")
	title := h.list("task")[0].Title()
	h.press("/")
	h.text(title[:1] + title[len(title)-4:])
	h.press("enter")
	h.line(title)
	h.press(":", "ctrl+m", "esc", "esc")
	h.line("No row has that in it")
}

func TestUnifiedFilterModesAcrossSurfacesAndMouseClick(t *testing.T) {
	u := newHub(t, 170, 40)
	u.add("task", "t-bug", map[string]any{"title": "Fix login bug", "status": "todo", "projectId": "bright", "tags": []any{"bug"}})
	u.add("task", "t-done", map[string]any{"title": "Fix login legacy", "status": "done", "projectId": "bright", "tags": []any{"bug"}})
	u.add("task", "t-other", map[string]any{"title": "Other feature", "status": "todo", "projectId": "other", "tags": []any{"feat"}})

	// 1. Main search bar: Facet mode filters with key:val + #tag + !negation and shows facet pills + count.
	u.a.openHostedPage(pageTasks, nil)
	u.screen()
	u.press("/")
	// Cycle fuzzy -> substring -> regex -> exact -> facet.
	u.press("ctrl+m", "ctrl+m", "ctrl+m", "ctrl+m")
	if got := u.a.search.activeModalFilterMode(); got != filterModeFacet {
		t.Fatalf("expected facet mode after 4 ctrl+m presses, got %q", got)
	}
	u.typed("status:todo #bug !done")
	scr := u.screen()
	if !strings.Contains(scr, "Fix login bug") {
		t.Fatalf("facet mode must match t-bug:\n%s", scr)
	}
	if strings.Contains(scr, "Fix login legacy") || strings.Contains(scr, "Other feature") {
		t.Fatalf("facet mode must exclude t-done and t-other:\n%s", scr)
	}
	bot := u.bottom()
	if !strings.Contains(bot, "FACET") || !strings.Contains(bot, "#bug") || !strings.Contains(bot, "!done") {
		t.Fatalf("bottom search bar must show FACET pill and active facet chips, got %q", bot)
	}

	// 2. Mouse click on bottom-bar filter-mode pill cycles mode WITHOUT leaving search editing!
	z, ok := u.a.screen.FindHit("shell", "filter_mode", "cycle", 0)
	if !ok {
		t.Fatalf("expected clickable shell filter_mode HitZone on bottom bar: %q", bot)
	}
	u.a.HandleKeyForTest(keymap.Key{
		Name: "mouse:press",
		Mouse: keymap.MouseEvent{
			Kind:   keymap.MousePress,
			Button: 0,
			X:      z.Rect.X + 1,
			Y:      z.Rect.Y,
		},
	})
	if !u.a.ui.isSearchEditing() {
		t.Fatal("clicking bottom-bar filter-mode pill must keep search editing active")
	}
	if got := u.a.search.activeModalFilterMode(); got != filterModeFuzzy {
		t.Fatalf("clicking pill from facet must cycle to fuzzy, got %q", got)
	}

	// 3. Apply filter (enter) -> normal-mode bottom bar still renders clickable pill, and clicking cycles mode.
	u.press("enter")
	u.screen()
	zApplied, ok := u.a.screen.FindHit("shell", "filter_mode", "cycle", 0)
	if !ok {
		t.Fatalf("expected clickable shell filter_mode HitZone in applied normal-mode bottom bar: %q", u.bottom())
	}
	u.a.HandleKeyForTest(keymap.Key{
		Name:  "mouse:press",
		Mouse: keymap.MouseEvent{Kind: keymap.MousePress, Button: 0, X: zApplied.Rect.X + 1, Y: zApplied.Rect.Y},
	})
	if got := u.a.search.activeModalFilterMode(); got != filterModeSubstring {
		t.Fatalf("clicking applied bottom-bar pill must cycle fuzzy -> substring, got %q", got)
	}
	u.press("esc")

	// 4. Picker modal: ctrl+m and mouse click on modal filter-mode pill both cycle without closing modal.
	u.press("g", ",")
	u.screen()
	if u.a.ui.overlay != overlayPicker {
		t.Fatalf("expected picker overlay, got %q", u.a.ui.overlay)
	}
	zModal, ok := u.a.screen.FindHit("modal", "filter_mode", "cycle", 0)
	if !ok {
		t.Fatalf("expected clickable modal filter_mode HitZone inside picker:\n%s", u.screen())
	}
	u.a.HandleKeyForTest(keymap.Key{
		Name:  "mouse:press",
		Mouse: keymap.MouseEvent{Kind: keymap.MousePress, Button: 0, X: zModal.Rect.X + 1, Y: zModal.Rect.Y},
	})
	if u.a.ui.overlay != overlayPicker {
		t.Fatal("clicking modal filter-mode pill must not close picker")
	}
	if got := u.a.search.activeModalFilterMode(); got != filterModeRegex {
		t.Fatalf("clicking picker pill must cycle substring -> regex, got %q", got)
	}
	u.press("esc", "esc")

	// 5. Show page: ctrl+m cycles filter mode and shows pill in breadcrumb.
	u.a.openRecordShow(domain.Ref{Kind: "task", ID: "t-bug"})
	u.screen()
	u.press("/")
	u.typed("login")
	u.press("ctrl+m")
	if got := u.a.search.activeModalFilterMode(); got != filterModeExact {
		t.Fatalf("Show page ctrl+m must cycle regex -> exact, got %q", got)
	}
	if scr := u.screen(); !strings.Contains(scr, "EXACT") {
		t.Fatalf("Show page filter breadcrumb must show active mode badge:\n%s", scr)
	}
	u.press("esc")

	// 6. Custom user-created filter_mode record appears live in ctrl+m cycle and pill badge!
	u.add("filter_mode", "custom.strict", map[string]any{
		"name":       "Strict Title",
		"targetKind": "*",
		"matchType":  "exact",
		"badge":      "STRICT",
		"color":      "rose",
		"order":      1,
		"enabled":    true,
	})
	u.a.reads.forget()
	u.a.openHostedPage(pageTasks, nil)
	u.press("/")
	u.a.setModalFilterMode(filterMode("custom.strict"))
	if got := u.bottom(); !strings.Contains(got, "STRICT") {
		t.Fatalf("custom filter_mode pill must render in bottom bar, got %q", got)
	}
	u.press("esc")

	// 7. Opt-out ui.unified_filter_modes=false falls back cleanly to legacy 3-mode cycle.
	u.set("setting", domain.UnifiedFilterModesSetting, "value", false)
	u.a.setModalFilterMode(filterModeRegex)
	u.press("/")
	u.press("ctrl+m")
	if got := u.a.search.activeModalFilterMode(); got != filterMode("custom.strict") && got != filterModeFuzzy {
		t.Fatalf("with ui.unified_filter_modes=false, regex must skip exact/facet and wrap, got %q", got)
	}
}

// Config shows its pill also with nothing typed, once the mode is not fuzzy. A click has to work.
func TestTheModePillOfConfigWorksWithoutAText(t *testing.T) {
	u := newHub(t, 170, 40)
	u.press("g", "8")
	u.a.setModalFilterMode(filterModeSubstring)
	u.screen()
	z, ok := u.a.screen.FindHit("page", "filter_mode", "cycle", 0)
	if !ok {
		t.Fatalf("Config shows no pill:\n%s", u.screen())
	}
	u.a.HandleKeyForTest(keymap.Key{
		Name:  "mouse:press",
		Mouse: keymap.MouseEvent{Kind: keymap.MousePress, Button: 0, X: z.Rect.X + 1, Y: z.Rect.Y},
	})
	if got := u.screen(); u.a.search.activeModalFilterMode() != filterModeRegex || !strings.Contains(got, "REGEX") || !strings.Contains(got, "Filter mode -> regex") {
		t.Fatalf("the click did not change the mode to regex:\n%s", got)
	}
}

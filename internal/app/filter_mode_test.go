package app

import (
	"strings"
	"testing"
	"time"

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
	u.press("ctrl+r")
	check("ctrl+r while typing", "SUBSTR", "", false)
	if got := u.bottom(); !strings.Contains(got, "/ dcmnt   SUBSTR ") {
		t.Fatalf("the line of the search does not name the mode: %q", got)
	}
	u.press("enter")
	check("enter", "SUBSTR", "substring", false)
	u.press("ctrl+r")
	check("ctrl+r after enter", "REGEX", "regex", false)
	u.press("ctrl+r")
	check("ctrl+r again", "FUZZY", "fuzzy", true)

	u.press("ctrl+r", "g", ",")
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
	if !strings.Contains(u.bottom(), "ctrl+r filter mode") {
		t.Fatalf("the filtered page does not offer ctrl+r: %q", u.bottom())
	}
	u.press("enter")
	if u.a.ui.overlay != overlayForm || strings.Contains(u.bottom(), "filter mode") {
		t.Fatalf("overlay %q: %q", u.a.ui.overlay, u.bottom())
	}
}

func TestEveryPageWithAFilterModeUsesIt(t *testing.T) {
	const query = "zqxv"
	for _, tc := range []struct {
		id    pageID
		modes bool
	}{
		{"focus", true}, {"feed", true}, {"tasks", true}, {"today", true}, {"data", true}, {"pipelines", true},
		{"questions", true}, {"checklists", true}, {"agents", false}, {"schedules", false},
	} {
		t.Run(string(tc.id), func(t *testing.T) {
			u := newHub(t, 170, 45)
			for kind, props := range map[string]map[string]any{
				"task":      {"title": "Z1 Q2 X3 V4", "status": "in_progress", "todayDate": time.Now().Format("2006-01-02")},
				"turn":      {"title": "Z1 Q2 X3 V4", "prompt": "Z1 Q2 X3 V4", "response": "ok", "status": "done"},
				"pipeline":  {"title": "Z1 Q2 X3 V4"},
				"lane":      {"title": "Z1 Q2 X3 V4", "laneStatus": "running"},
				"question":  {"title": "Z1 Q2 X3 V4", "status": "open", "direction": "from_agent"},
				"decision":  {"title": "Z1 Q2 X3 V4", "status": "open"},
				"checklist": {"title": "Z1 Q2 X3 V4"},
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
				u.press("ctrl+r")
				if u.a.search.activeModalFilterMode() != filterModeFuzzy {
					t.Fatal("ctrl+r changed a mode that this page does not use")
				}
				return
			}
			if got := u.screen(); !strings.Contains(got, "Z1 Q2 X3 V4") {
				t.Fatalf("fuzzy does not find it:\n%s", got)
			}
			u.press("ctrl+r")
			if got := u.screen(); strings.Contains(got, "Z1 Q2 X3 V4") || !strings.Contains(u.bottom(), "SUBSTR") {
				t.Fatalf("substring still finds it:\n%s", got)
			}
		})
	}
}

func TestChangingTheFilterModeSettingWins(t *testing.T) {
	u := newHub(t, 170, 40)
	u.press("g", "8", "/", "ctrl+r", "esc")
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
	h.press(":", "ctrl+r", "esc", "esc")
	h.line("No row has that in it")
}

package app

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

// topicsHub has two panes that spoke of the export; one of them also of the footer.
func topicsHub(t *testing.T) *hubUI {
	u := newHub(t, 132, 40)
	u.mux.add("pane-a", "Alpha", "", "idle")
	u.mux.add("pane-b", "Beta", "", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "prompt": "The export makes a zip. The footer is too tall.", "response": "Done."})
	u.add("turn", "turn-2", map[string]any{"paneId": "pane-b", "prompt": "Is the export slow?", "response": "No."})
	u.add("topic", "topi-export", map[string]any{"title": "Project export", "description": "Makes a zip of a project."})
	u.add("topic", "topi-footer", map[string]any{"title": "Footer", "otherNames": "bottom bar"})
	for _, args := range []map[string]any{
		{"turnId": "turn-1", "topic": "Project export", "words": "The export makes a zip."},
		{"turnId": "turn-1", "topic": "Footer", "words": "The footer is too tall."},
		{"turnId": "turn-2", "topic": "Project export"},
	} {
		if err := u.a.runAction("topic.link", args); err != nil {
			t.Fatal(err)
		}
	}
	u.a.refreshCacheIfNeeded()
	return u
}

func TestTopicsPage(t *testing.T) {
	u := topicsHub(t)
	for _, on := range []bool{false, true} {
		u.set("setting", domain.TopicsPageSetting, "value", on)
		u.a.refreshCacheIfNeeded()
		pins := slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "topics" })
		if picks := len(u.a.ui.topicsPickerItems()) == 1; pins != on || picks != on {
			t.Errorf("setting %v: in the pins %v, in the picker %v", on, pins, picks)
		}
	}
	// Enter on a topic, wherever it is, leads here.
	rec, _ := u.a.lib.storedRecord(domain.Ref{Kind: "topic", ID: "topi-export"})
	u.a.openHome(rec)
	u.wantFocused("topic", "topi-export")
	got := u.screen()
	for _, want := range []string{"2 exchanges", "Makes a zip of a project.", "2 panes", "2 of 2", "in Beta", "Is the export slow?"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q is missing:\n%s", want, got)
		}
	}
	u.press("enter", "h")
	u.wantFocused("turn", "turn-1")
	if got := u.screen(); !strings.Contains(got, "in Alpha") || !strings.Contains(got, "▎The export makes a zip. The footer") {
		t.Fatalf("h goes to what was said in the other pane:\n%s", got)
	}

	// c, then a name that does not exist yet, makes that topic and moves the exchange there.
	u.press("c", "/")
	for _, r := range "Zip" {
		u.press(string(r))
	}
	u.press("ctrl+s")
	u.a.refreshCacheIfNeeded()
	links, _ := u.st.Related(t.Context(), domain.Ref{Kind: "turn", ID: "turn-1"}, domain.TopicEdge)
	var about []string
	for _, rel := range links {
		topic, _ := u.st.Get(t.Context(), rel.To)
		about = append(about, topic.Title())
	}
	slices.Sort(about)
	if strings.Join(about, ", ") != "Footer, Zip" {
		t.Fatalf("the exchange is about %v:\n%s", about, u.screen())
	}

	// The search finds a topic by its other name.
	u.press("esc", "/")
	for _, r := range "bottom" {
		u.press(string(r))
	}
	u.press("enter")
	u.wantFocused("topic", "topi-footer")
	if got := u.screen(); !strings.Contains(got, "1 of 3 found") {
		t.Fatalf("the search leaves one topic:\n%s", got)
	}
	u.press("esc")

	// m merges into another one.
	u.press("m")
	if !u.a.ui.overlayInsert { // a short list starts in normal mode, where e edits
		u.press("i")
	}
	for _, r := range "export" {
		u.press(string(r))
	}
	pickFocused(u.a)
	if _, err := u.st.Get(t.Context(), domain.Ref{Kind: "topic", ID: "topi-footer"}); err == nil {
		t.Fatalf("the merged topic is still there:\n%s", u.screen())
	}
}

// On By pane, the topics are the same ones, and esc leaves the chosen topic first.
func TestByPaneShowsOneTopic(t *testing.T) {
	u := topicsHub(t)
	if err := u.a.runAction("ui.page.by_pane", nil); err != nil {
		t.Fatal(err)
	}
	for u.a.refreshCacheIfNeeded(); !strings.Contains(u.screen(), "▸ ◈ Footer"); {
		u.press("j")
		if f, _ := u.a.factsOf(pageByPane); f.Focused.ID == "pane-a" && !strings.Contains(u.screen(), "▸ ◈ Footer") {
			t.Fatalf("the pane shows its topics:\n%s", u.screen())
		}
	}
	u.press("o", "/")
	for _, r := range "foot" {
		u.press(string(r))
	}
	pickFocused(u.a)
	if got := u.screen(); !strings.Contains(got, "▾ ◈ Footer") || !strings.Contains(got, "▸ CONVERSATION") {
		t.Fatalf("the footer is open in place:\n%s", got)
	}
	u.press("esc")
	if f, _ := u.a.factsOf(pageByPane); f.Extra["topic"] != "" || f.Extra["side"] != "content" {
		t.Fatalf("esc closes the topic: %v", f.Extra)
	}
	u.press("space")
	if f, _ := u.a.factsOf(pageByPane); f.Extra["topic"] != "topi-footer" {
		t.Fatalf("space opens the row in focus: %v", f.Extra)
	}
	u.press("esc")
	u.press("esc")
	if f, _ := u.a.factsOf(pageByPane); f.Extra["side"] != "panes" {
		t.Fatalf("esc goes back to the panes: %v", f.Extra)
	}
}

package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
)

// TestNounsPageSettingNavigationInPlaceEditsAndMissingActions exercises the full Nouns page
// end-to-end through App, SQLite store, keymap, page picker, and pins.
func TestNounsPageSettingNavigationInPlaceEditsAndMissingActions(t *testing.T) {
	u := newHub(t, 136, 42)
	ctx := context.Background()

	// Seed a Tailor every noun root and mark the task noun's tailor task done so we verify
	// missing actions still attach cleanly when a noun is marked done.
	rootTask, _, err := u.st.EnsureTailorRoot(ctx, "proj-bright")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := u.st.SyncAllNounTailors(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	tasks, _ := u.st.List(ctx, domain.Query{Kind: "task"})
	var taskTailorID string
	for _, rec := range tasks {
		if rec.StringProp("parentId") == rootTask.ID && rec.StringProp(domain.TailorNounKindProp) == "task" {
			taskTailorID = rec.ID
			if _, err := u.st.SetProperty(ctx, rec.Ref(), "status", "done"); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if taskTailorID == "" {
		t.Fatal("expected synced Tailor Tasks entry")
	}

	// Setting ui.nouns_page removes/restores Nouns from both page pins and the g j page picker.
	for _, on := range []bool{false, true} {
		u.set("setting", domain.NounsPageSetting, "value", on)
		u.a.refreshCacheIfNeeded()
		pins := slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "nouns" })
		u.press("g", "j")
		picks := slices.ContainsFunc(u.choices(), func(it picker.Item) bool { return it.ID == "page:nouns" })
		u.press("esc", "esc")
		if pins != on || picks != on {
			t.Errorf("setting %v: in pins %v, in picker %v", on, pins, picks)
		}
	}

	// Open the Nouns page and focus the "task" noun.
	if err := u.a.runAction("ui.page.nouns", nil); err != nil {
		t.Fatal(err)
	}
	taskNoun, err := u.st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatal(err)
	}
	u.a.tell(pageNouns, page.Show{Record: taskNoun})
	screen := u.screen()
	for _, want := range []string{"Nouns", "Tasks", "LOOK & HOME", "SHOWS UP ON", "ACTIONS & BINDINGS", "MISSING ACTIONS"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("expected %q on Nouns page:\n%s", want, screen)
		}
	}

	// Change icon, color, opensOn, and minor mode in place.
	u.a.tell(pageNouns, page.Command{Name: "set_icon", Arg: "☑"})
	u.a.tell(pageNouns, page.Command{Name: "set_color", Arg: "emerald"})
	u.a.tell(pageNouns, page.Command{Name: "set_opens_on", Arg: "tasks"})
	u.a.tell(pageNouns, page.Command{Name: "toggle_mode"})

	updatedNoun, err := u.st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if updatedNoun.StringProp("icon") != "☑" || updatedNoun.StringProp("color") != "emerald" || updatedNoun.OpensOn() != "tasks" {
		t.Fatalf("unexpected updated noun props: icon=%q color=%q opensOn=%q",
			updatedNoun.StringProp("icon"), updatedNoun.StringProp("color"), updatedNoun.OpensOn())
	}
	modeRec, err := u.st.Get(ctx, domain.Ref{Kind: "mode", ID: "minor.task"})
	if err != nil {
		t.Fatal(err)
	}
	if modeRec.BoolProp("enabled") {
		t.Fatalf("expected toggle_mode to flip minor.task enabled to false")
	}

	// Toggle sort (s) and cycle mode views (m) through normal, insert, filter, and minor.task.
	u.press("s")
	if f, _ := u.a.factsOf(pageNouns); f.Extra["sortMode"] != "without_keys" {
		t.Fatalf("expected without_keys sortMode after s, got %v", f.Extra)
	}
	u.press("m")
	if f, _ := u.a.factsOf(pageNouns); f.Extra["modeFilter"] != "normal" {
		t.Fatalf("expected normal modeFilter after m, got %v", f.Extra)
	}
	u.press("m", "m", "m")
	if f, _ := u.a.factsOf(pageNouns); f.Extra["modeFilter"] != "own" {
		t.Fatalf("expected own modeFilter after 4 presses of m, got %v", f.Extra)
	}

	// Write down a missing action even though Tailor Tasks is done.
	u.a.tell(pageNouns, page.Command{Name: "create_wish", Arg: "Split task into parallel subtasks"})
	u.a.refreshCacheIfNeeded()
	screen = u.screen()
	if !strings.Contains(screen, "Split task into parallel subtasks") {
		t.Fatalf("expected new missing action on Nouns page:\n%s", screen)
	}

	// Creating a brand-new noun automatically creates its tailor task & lane under Tailor every noun.
	if _, err := u.st.Create(ctx, "noun", "deployment", map[string]any{"plural": "Deployments", "icon": "🚀", "color": "sky"}); err != nil {
		t.Fatal(err)
	}
	u.a.refreshCacheIfNeeded()
	allTasks, _ := u.st.List(ctx, domain.Query{Kind: "task"})
	foundDeploy := false
	for _, rec := range allTasks {
		if rec.StringProp("parentId") == rootTask.ID && rec.StringProp(domain.TailorNounKindProp) == "deployment" {
			foundDeploy = true
			break
		}
	}
	if !foundDeploy {
		t.Fatalf("expected new noun deployment to automatically get a tailor task under Tailor every noun")
	}

	// Real-key press test on every property row (Icon, Color, Opens on, Mode, Tailor) + page.Reveal via enter-goes-home.
	u.a.switchPage(pageTasks)
	u.a.openHome(taskNoun)
	if u.a.ui.page != pageNouns {
		t.Fatalf("enter on a noun record opened %q, want %q", u.a.ui.page, pageNouns)
	}
	u.wantFocused("noun", "task")

	// Press real keys: enter into right side, enter on Icon (input dialog), esc; j + enter on Color (picker), esc;
	// j + enter on Opens on (multi-picker), esc; j + enter on Mode (toggles minor.task back on); j + enter on Tailor (follows to Tasks).
	u.press("enter") // enters right side on propIcon (row 0)
	u.press("enter") // Icon prompt (starts in insert mode)
	if !u.a.over.dialogOpen() || !strings.Contains(dialogTitle(u.a), "Icon for") {
		t.Fatalf("real enter on Icon row did not open Icon prompt: overlay=%v title=%q", u.a.ui.overlay, dialogTitle(u.a))
	}
	u.press("esc", "esc") // exit insert mode, then close input dialog
	u.press("j", "enter") // Color picker
	if !u.a.over.dialogOpen() || !strings.Contains(dialogTitle(u.a), "Color for") {
		t.Fatalf("real enter on Color row did not open Color picker: overlay=%v title=%q", u.a.ui.overlay, dialogTitle(u.a))
	}
	u.press("esc", "esc")
	u.press("j", "enter") // Opens on multi-picker
	if !u.a.over.dialogOpen() || !strings.Contains(dialogTitle(u.a), "Where enter goes") {
		t.Fatalf("real enter on Opens on row did not open Opens on picker: overlay=%v title=%q", u.a.ui.overlay, dialogTitle(u.a))
	}
	u.press("esc")
	if u.a.over.dialogOpen() {
		u.press("esc")
	}
	u.press("j", "enter") // Mode toggle (minor.task was false -> now true)
	modeAfter, err := u.st.Get(ctx, domain.Ref{Kind: "mode", ID: "minor.task"})
	if err != nil || !modeAfter.BoolProp("enabled") {
		t.Fatalf("real enter on Mode row did not toggle minor.task back on: err=%v enabled=%v", err, modeAfter.BoolProp("enabled"))
	}
	u.press("j", "enter") // Tailor task -> follows to Tasks page
	if u.a.ui.page != pageTasks {
		t.Fatalf("real enter on Tailor row opened %q, want %q", u.a.ui.page, pageTasks)
	}
}

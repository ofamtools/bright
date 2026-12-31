package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// The pages draw a copy of a turn with only its last reply. What is shown as the record's
// properties, edited and saved is the stored record: the whole response, byte for byte.
func TestACopyOfATurnIsNeverShownAsItsPropertiesOrSaved(t *testing.T) {
	u := newHub(t, 132, 40)
	whole := domain.JoinAnswers(domain.JoinAnswers("I start the build.", "The build runs."), "Done: 3 files changed.")
	u.task("ship", "Ship the build", "active")
	u.mux.add("pane-a", "Alpha", "ship", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "taskId": "ship", "status": "done", "prompt": "Build it.",
		"promptSource": "hook", "captureSource": "hook", "response": whole})
	u.a.refreshCacheIfNeeded()
	turn := domain.Ref{Kind: "turn", ID: "turn-1"}
	stored := func(when string) domain.Record {
		t.Helper()
		rec, err := u.st.Get(context.Background(), turn)
		if err != nil || rec.StringProp("response") != whole {
			t.Fatalf("%s: the stored response is %q (%v)", when, rec.StringProp("response"), err)
		}
		for _, invented := range []string{domain.EarlierRepliesProp, domain.EarlierShortProp, "lastReply", domain.TextNoteProp} {
			if _, has := rec.Props[invented]; has {
				t.Fatalf("%s: %s was stored", when, invented)
			}
		}
		return rec
	}
	u.selectTask("ship")
	u.press("l")
	u.toRow("turn", "turn-1")
	confirmAndVerifyClosed := func(when string) {
		t.Helper()
		if u.a.ui.overlay == overlayConfirm {
			u.press("y")
		}
		if _, open := formPage(u.a); open {
			t.Fatalf("%s: form stayed open after save", when)
		}
	}

	for _, state := range []string{"closed", "opened"} {
		if state == "opened" {
			u.press(domain.RepliesKey)
		}
		if shown, _ := u.a.shownRecord(turn); (shown.StringProp("response") == whole) || shown.StringProp(domain.EarlierRepliesProp) == "" {
			t.Fatalf("%s: the page does not get a copy: %v", state, shown.Props)
		}
		focused, _ := u.a.focusedRecord()
		if _, has := focused.Props[domain.EarlierRepliesProp]; has || focused.StringProp("response") != whole {
			t.Fatalf("%s: the record in focus is the copy: %v", state, focused.Props)
		}

		u.press("e") // save without a change
		fp, ok := formPage(u.a)
		if !ok {
			t.Fatalf("%s: e opened no form", state)
		}
		for _, f := range fp.Fields() {
			if f.Name == "response" && domain.FormatValue(f.Value) != whole {
				t.Fatalf("%s: the form has %q as the response", state, domain.FormatValue(f.Value))
			}
		}
		u.press("ctrl+s")
		confirmAndVerifyClosed(state + ", saved without a change")
		stored(state + ", saved without a change")

		u.press("e") // save after changing another field
		if fp, ok = formPage(u.a); !ok {
			t.Fatalf("%s: the second e opened no form", state)
		}
		for range len(fp.Fields()) {
			if fp.Fields()[fp.FieldIndex()].Name == "prompt" {
				break
			}
			u.press("j")
		}
		if fp.Fields()[fp.FieldIndex()].Name != "prompt" {
			t.Fatalf("%s: the form has no prompt to change", state)
		}
		u.press("enter", "!", "ctrl+s")
		if fp.EditingText() {
			u.press("enter", "ctrl+s")
		}
		confirmAndVerifyClosed(state + ", saved with another prompt")
		if rec := stored(state + ", saved with another prompt"); rec.StringProp("prompt") == "Build it." {
			t.Fatalf("%s: the changed prompt was not saved", state)
		}
		u.set("turn", "turn-1", "prompt", "Build it.")
		u.a.refreshCacheIfNeeded()
	}

	for _, key := range []string{"U", "*"} { // read, star: on the record that the page has in focus
		u.press(key)
		u.screen() // an unread turn moves up to Needs You: drawing takes the cursor there
		stored("after " + key)
	}
	u.wantFocused("turn", "turn-1")
	focused, _ := u.a.focusedRecord()
	for _, action := range []string{"record.toggle_pin", "record.duplicate", "record.delete"} {
		if err := u.a.runAction(action, map[string]any{"kind": focused.Kind, "id": focused.ID}); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		stored("after " + action)
	}
	turns, _ := u.st.List(context.Background(), domain.Query{Kind: "turn", IncludeArchived: true})
	if len(turns) != 2 || turns[0].StringProp("response") != whole || turns[1].StringProp("response") != whole {
		t.Fatalf("the duplicate does not have the whole response: %d turns", len(turns))
	}
}

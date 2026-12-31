package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Mabuchii shares a key between bindings with different guards. The Nouns page turns such a
// binding off and on again, refuses a key only when the guard is the same too, and names
// the other user of a shared key. Several homes survive an enter in their picker.
func TestNounsPageSharedKeysAndSeveralHomes(t *testing.T) {
	u := newHub(t, 136, 42)
	ctx := context.Background()
	bindings, err := u.st.List(ctx, domain.Query{Kind: "binding", Limit: 2000})
	if err != nil {
		t.Fatal(err)
	}
	on := func(b domain.Record) bool { v, has := b.Prop("enabled"); return !has || v != false }
	same := func(a, b domain.Record, prop string) bool {
		return strings.TrimSpace(a.StringProp(prop)) == strings.TrimSpace(b.StringProp(prop))
	}
	var shared domain.Record
	for _, b := range bindings {
		mode := b.StringProp("mode")
		if !strings.HasPrefix(b.StringProp("action"), "task.") || !on(b) || (mode != "normal" && mode != "minor.page.tasks") {
			continue
		}
		for _, other := range bindings {
			if other.ID != b.ID && on(other) && same(b, other, "mode") && same(b, other, "key") && !same(b, other, "when") {
				shared = b
			}
		}
	}
	if shared.ID == "" {
		t.Fatal("no task binding shares its key with another guard")
	}
	sharedMode := shared.StringProp("mode")
	u.add("binding", "bind-same", map[string]any{"key": "f8", "mode": sharedMode, "when": shared.StringProp("when"), "action": "ui.help", "enabled": true})
	u.add("binding", "bind-other", map[string]any{"key": "f9", "mode": sharedMode, "when": "page==feed", "action": "ui.help", "enabled": true})
	u.a.refreshCacheIfNeeded()

	if err := u.a.runAction("ui.page.nouns", nil); err != nil {
		t.Fatal(err)
	}
	noun := func(kind string) domain.Record {
		rec, err := u.st.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	u.a.tell(pageNouns, page.Show{Record: noun("task")})
	u.press("enter")
	for i := 0; i < 400 && u.focused() != shared.Ref(); i++ {
		u.press("j")
	}
	if u.focused() != shared.Ref() {
		t.Fatalf("j did not reach %s (%s) in the actions of Tasks", shared.ID, shared.StringProp("action"))
	}
	enabled := func() bool {
		rec, _ := u.st.Get(ctx, shared.Ref())
		return on(rec)
	}
	u.press("space")
	off := !enabled()
	u.screen() // the page reads the change when it is drawn
	u.press("space")
	if !off || !enabled() {
		t.Fatalf("space turns the shared binding off (%v) and on again (%v) · %s", off, enabled(), u.a.ui.statusMsg)
	}
	rebind := func(key string) (string, string) {
		u.screen()
		u.press("b", "ctrl+u") // the prompt starts with the key it has
		u.press(strings.Split(key, "")...)
		u.press("enter")
		u.a.refreshCacheIfNeeded()
		rec, _ := u.st.Get(ctx, shared.Ref())
		return rec.StringProp("key"), u.a.ui.statusMsg
	}
	if key, status := rebind("f8"); key != shared.StringProp("key") || !strings.Contains(status, "already bound") {
		t.Errorf("same mode, key and guard must be refused: key %q · %s", key, status)
	}
	if key, status := rebind("f9"); key != "f9" || !strings.Contains(status, "also used by ui.help when page==feed") {
		t.Errorf("a key shared under another guard goes through with a note: key %q · %s", key, status)
	}

	// Several homes: enter in the picker without a change keeps both, in their order.
	before := noun("lane").StringProp(domain.OpensOnProp)
	u.press("esc")
	u.a.tell(pageNouns, page.Show{Record: noun("lane")})
	u.screen()
	u.press("o")
	if !u.a.over.dialogOpen() {
		t.Fatal("o did not open the picker of homes")
	}
	pickFocused(u.a)
	u.a.refreshCacheIfNeeded()
	if after := noun("lane").StringProp(domain.OpensOnProp); len(strings.Fields(before)) < 2 || after != before {
		t.Errorf("homes of lane were %q, after enter in the picker %q", before, after)
	}
}

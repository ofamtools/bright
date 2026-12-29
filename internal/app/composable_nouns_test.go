package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

func TestAttachmentComposesFileImageClipboardAndSeparatesRelatedActions(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	proj, _ := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Bright"})
	wt, _ := st.Create(ctx, "worktree", "wt-1", map[string]any{"title": "wt-feat", "path": "/tmp/wt-feat"})
	lane, _ := st.Create(ctx, "lane", "lane-1", map[string]any{"title": "Lane 1", "projectId": proj.ID, "worktreeId": wt.ID})
	task, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Task 1", "projectId": proj.ID, "laneId": lane.ID})
	pane, _ := st.Create(ctx, "pane", "pane-1", map[string]any{"title": "Claude", "taskId": task.ID, "laneId": lane.ID, "projectId": proj.ID})
	att, err := st.Create(ctx, "attachment", "atta-1", map[string]any{
		"title":    "clipboard-20261227.png",
		"filename": "clipboard-20261227.png",
		"path":     "/tmp/clipboard-20261227.png",
		"mimeType": "image/png",
		"source":   "clipboard_image",
		"taskId":   task.ID,
		"paneId":   pane.ID,
	})
	if err != nil {
		t.Fatalf("create attachment: %v", err)
	}

	a.openRecordShow(att.Ref())
	a.reloadCache()

	facts := a.currentFacts()
	if facts.FocusedKind != "attachment" {
		t.Fatalf("FocusedKind = %q, want attachment", facts.FocusedKind)
	}
	for _, wantMode := range []string{"minor.attachment", "minor.file", "minor.image", "minor.clipboard"} {
		if !facts.HasMinorMode(wantMode) {
			t.Errorf("attachment missing composed minor mode %q (got %v)", wantMode, facts.MinorModes)
		}
	}
	if !keymap.EvalWhen("hasProp:path", facts) {
		t.Errorf("expected hasProp:path to be true on attachment (FocusedProps=%v)", facts.FocusedProps)
	}

	a.HandleKeyForTest(keymap.Key{Name: ";", Rune: ';'})
	entries := a.overlayActionItems(facts)

	var nounIDs, relatedIDs []string
	for _, e := range entries {
		switch e.scope {
		case keymap.ScopeNoun:
			nounIDs = append(nounIDs, e.spec.ID)
		case keymap.ScopeRelated:
			relatedIDs = append(relatedIDs, e.spec.ID)
		}
	}
	for _, want := range []string{"attachment.copy_mention", "file.open_os", "file.reveal", "image.copy", "image.inspect", "clipboard.copy_content"} {
		if !slices.Contains(nounIDs, want) {
			t.Errorf("THIS RECORD missing composed action %q (got %v)", want, nounIDs)
		}
	}
	for _, parentAct := range []string{"task.indent", "pane.spawn", "worktree.unlink", "lane.create", "project.create"} {
		if slices.Contains(nounIDs, parentAct) {
			t.Errorf("THIS RECORD must not contain unrelated parent action %q", parentAct)
		}
		if !slices.Contains(relatedIDs, parentAct) {
			t.Errorf("RELATED should contain parent action %q (got %v)", parentAct, relatedIDs)
		}
	}

	// Command target for composed actions must target the attachment itself.
	for _, actID := range []string{"file.open_os", "image.copy", "clipboard.copy_content", "attachment.copy_mention"} {
		sp, ok := a.catalog.Get(actID)
		if !ok {
			t.Fatalf("missing catalog action %q", actID)
		}
		target, _ := a.commandTarget(sp)
		if target != att.Ref() {
			t.Errorf("commandTarget(%s) = %v, want %v", actID, target, att.Ref())
		}
	}

	// Opt-out ui.actions_show_related=false hides RELATED completely.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.ActionsShowRelatedSetting}, "value", false); err != nil {
		t.Fatalf("set ui.actions_show_related=false: %v", err)
	}
	a.reloadCache()
	filtered := a.overlayActionItems(a.currentFacts())
	for _, e := range filtered {
		if e.scope == keymap.ScopeRelated {
			t.Errorf("with ui.actions_show_related=false, unexpected RELATED action %q", e.spec.ID)
		}
	}

	// Verify rendered `;` modal labels THIS RECORD and RELATED separately.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.ActionsShowRelatedSetting}, "value", true); err != nil {
		t.Fatalf("set ui.actions_show_related=true: %v", err)
	}
	a.reloadCache()
	scr := strings.Join(frameRows(a), "\n")
	if !strings.Contains(scr, "This Record") || !strings.Contains(scr, "📎 clipboard-") {
		t.Errorf("expected the attachment in the THIS RECORD gutter in `;` overlay:\n%s", scr)
	}
}

// modeByProp makes a seeded mode follow a property instead of a noun.
func (h *uiHarness) modeByProp(mode, prop string) {
	h.t.Helper()
	ref := domain.Ref{Kind: "mode", ID: mode}
	if _, err := h.st.Patch(context.Background(), ref, map[string]any{"targetKind": "", "when": "hasProp:" + prop}); err != nil {
		h.t.Fatalf("patch %s: %v", ref, err)
	}
}

func TestPropertyModesFollowTheFocusedDot(t *testing.T) {
	h := newDotsUI(t)
	h.modeByProp("minor.clipboard", "direction") // the question of the dot has it, the task does not
	h.modeByProp("minor.image", "level")         // the other way round
	if _, err := h.st.Create(context.Background(), "binding", "test.star", map[string]any{
		"key": "f9", "mode": "minor.clipboard", "action": "record.toggle_star", "enabled": true,
	}); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	h.on(pageTasks, dotsOwner)
	h.focusDot(dotsQuestion)

	h.press("f9")
	if !h.get(dotsQuestion.Kind, dotsQuestion.ID).BoolProp("starred") {
		t.Errorf("the key of a hasProp mode did not reach the dot (status %q)", h.a.ui.statusMsg)
	}

	h.wantDot(dotsQuestion)
	h.press(";")
	var noun []string
	for _, e := range h.a.overlayActionItems(h.a.currentFacts()) {
		if e.scope == keymap.ScopeNoun {
			noun = append(noun, e.spec.ID)
		}
	}
	if !slices.Contains(noun, "clipboard.copy_content") || slices.Contains(noun, "image.copy") {
		t.Errorf("THIS RECORD must go by the properties of the dot, not of the row: %v", noun)
	}
}

func TestPropertyModesStayOutOfTheSideTabs(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	h := &uiHarness{t: t, a: u.a, st: u.st}
	h.modeByProp("minor.image", "title")
	if _, err := h.st.Create(context.Background(), "page", "board", map[string]any{"title": "Board", "body": "text", "pinned": true}); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	h.press("g", "\\")
	h.a.sideTabs.GoTo("page:board")
	f := h.a.currentFacts()
	if !h.a.sideTabsFocused() || !slices.Contains(f.FocusedProps, "title") {
		t.Fatalf("the keys are not on the row of the page: %+v", f)
	}
	if f.HasMinorMode("minor.image") {
		t.Errorf("a hasProp mode of the row leaked into the list: %v", f.MinorModes)
	}
}

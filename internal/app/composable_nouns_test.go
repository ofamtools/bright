package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/store"
)

func TestAttachmentComposesFileImageClipboardAndSeparatesRelatedActions(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	proj, _ := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Bright"})
	wt, _ := st.Create(ctx, "worktree", "wt-1", map[string]any{"title": "wt-feat", "path": "/tmp/wt-feat"})
	lane, _ := st.Create(ctx, "lane", "lane-1", map[string]any{"title": "Lane 1", "projectId": proj.ID})
	task, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Task 1", "projectId": proj.ID, "laneId": lane.ID})
	pane, _ := st.Create(ctx, "pane", "pane-1", map[string]any{"title": "Claude", "taskId": task.ID, "laneId": lane.ID, "worktreeId": wt.ID, "projectId": proj.ID})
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
			t.Errorf("THIS NOUN missing composed action %q (got %v)", want, nounIDs)
		}
	}
	for _, parentAct := range []string{"task.indent", "pane.spawn", "worktree.unlink", "lane.create", "project.create"} {
		if slices.Contains(nounIDs, parentAct) {
			t.Errorf("THIS NOUN must not contain unrelated parent action %q", parentAct)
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

	// Verify rendered `;` modal labels THIS NOUN and RELATED separately.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.ActionsShowRelatedSetting}, "value", true); err != nil {
		t.Fatalf("set ui.actions_show_related=true: %v", err)
	}
	a.reloadCache()
	scr := strings.Join(frameRows(a), "\n")
	if !strings.Contains(scr, "THIS NOUN") {
		t.Errorf("expected THIS NOUN gutter in `;` overlay:\n%s", scr)
	}
}

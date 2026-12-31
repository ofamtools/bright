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

	proj, _ := st.Create(ctx, "project", "proj-1", map[string]any{"title": "Mabuchii"})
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

func TestComposableFileAndDirNounsInheritMinorModesAndActions(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	doc, err := st.Create(ctx, "document", "doc-comp-1", map[string]any{"title": "Spec", "path": "/tmp/spec.md"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	cf, err := st.Create(ctx, "code_file", "cf-comp-1", map[string]any{"title": "main.go", "path": "/tmp/main.go"})
	if err != nil {
		t.Fatalf("create code_file: %v", err)
	}
	vid, err := st.Create(ctx, "video", "vid-comp-1", map[string]any{"title": "Demo", "path": "/tmp/demo.mp4"})
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	wt, err := st.Create(ctx, "worktree", "wt-comp-1", map[string]any{"title": "feat-wt", "path": "/tmp/wt-comp"})
	if err != nil {
		t.Fatalf("create worktree: %v", err)
	}
	repo, err := st.Create(ctx, "repo", "repo-comp-1", map[string]any{"title": "bright", "path": "/tmp/bright"})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	ambigCtx, err := st.Create(ctx, "context", "ctx-comp-1", map[string]any{"title": "Note", "path": "/tmp/ambiguous"})
	if err != nil {
		t.Fatalf("create context: %v", err)
	}

	cases := []struct {
		rec         domain.Record
		wantModes   []string
		wantActions []string
		wantKeyO    string
	}{
		{
			rec:         doc,
			wantModes:   []string{"minor.document", "minor.file"},
			wantActions: []string{"document.open", "file.open_os", "file.reveal", "file.copy_path", "file.edit"},
			wantKeyO:    "document.open",
		},
		{
			rec:         cf,
			wantModes:   []string{"minor.file"},
			wantActions: []string{"file.open_mabuchii", "file.open_os", "file.reveal", "file.copy_path", "file.edit"},
			wantKeyO:    "file.open_mabuchii",
		},
		{
			rec:         vid,
			wantModes:   []string{"minor.video", "minor.file"},
			wantActions: []string{"video.play", "file.open_os", "file.reveal", "file.copy_path", "file.edit"},
			wantKeyO:    "video.play",
		},
		{
			rec:         wt,
			wantModes:   []string{"minor.worktree", "minor.dir"},
			wantActions: []string{"dir.open_mabuchii", "dir.open_files", "dir.open_os", "dir.reveal", "dir.copy_path"},
			wantKeyO:    "dir.open_mabuchii",
		},
		{
			rec:         repo,
			wantModes:   []string{"minor.dir"},
			wantActions: []string{"dir.open_mabuchii", "dir.open_files", "dir.open_os", "dir.reveal", "dir.copy_path"},
			wantKeyO:    "dir.open_mabuchii",
		},
	}

	for _, tc := range cases {
		a.openRecordShow(tc.rec.Ref())
		a.reloadCache()
		facts := a.currentFacts()
		for _, wantMode := range tc.wantModes {
			if !facts.HasMinorMode(wantMode) {
				t.Errorf("%s missing minor mode %q (got %v)", tc.rec.Kind, wantMode, facts.MinorModes)
			}
		}

		// Verify `o` resolves deterministically without clashing with noun-specific open actions.
		a.keymap.Reset()
		res := a.keymap.Feed("o", facts)
		if !res.Matched || res.Binding.Action != tc.wantKeyO {
			t.Errorf("%s key 'o' resolved to %+v, want action %q", tc.rec.Kind, res, tc.wantKeyO)
		}

		// Verify `;` Actions places composed actions under THIS RECORD and targets the record itself.
		a.HandleKeyForTest(keymap.Key{Name: ";", Rune: ';'})
		var nounIDs []string
		for _, e := range a.overlayActionItems(facts) {
			if e.scope == keymap.ScopeNoun {
				nounIDs = append(nounIDs, e.spec.ID)
			}
		}
		for _, actID := range tc.wantActions {
			if !slices.Contains(nounIDs, actID) {
				t.Errorf("%s THIS RECORD missing composed action %q (got %v)", tc.rec.Kind, actID, nounIDs)
			}
			sp, ok := a.catalog.Get(actID)
			if !ok {
				t.Fatalf("missing catalog action %q", actID)
			}
			target, _ := a.commandTarget(sp)
			if target != tc.rec.Ref() {
				t.Errorf("%s commandTarget(%s) = %v, want %v", tc.rec.Kind, actID, target, tc.rec.Ref())
			}
		}
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
	}

	// Verify context (ambiguous path) does NOT compose file or dir.
	a.openRecordShow(ambigCtx.Ref())
	a.reloadCache()
	ctxFacts := a.currentFacts()
	if ctxFacts.HasMinorMode("minor.file") || ctxFacts.HasMinorMode("minor.dir") {
		t.Errorf("context must not compose minor.file or minor.dir, got %v", ctxFacts.MinorModes)
	}

	// Verify dir.open_mabuchii ('o') and dir.reveal ('r') stay out of the way on worktrees/repos/dirty pages.
	for _, tc := range []struct {
		page string
		kind string
		key  string
		want string
	}{
		{"worktrees", "worktree", "o", "ui.page.command"},
		{"worktrees", "worktree", "r", "ui.page.command"},
		{"repos", "repo", "o", "ui.page.command"},
		{"repos", "repo", "r", "ui.page.command"},
		{"dirty", "worktree", "r", "ui.page.command"},
	} {
		minors := []string{"minor.dir", "minor.page." + tc.page}
		if tc.kind == "worktree" {
			minors = append([]string{"minor.worktree"}, minors...)
		}
		f := domain.Facts{Page: tc.page, MajorMode: "normal", MinorModes: minors, FocusedKind: tc.kind, HasFocus: true}
		a.keymap.Reset()
		res := a.keymap.Feed(tc.key, f)
		if !res.Matched || res.Binding.Action != tc.want {
			t.Errorf("page=%s kind=%s key=%q resolved to %+v, want %q", tc.page, tc.kind, tc.key, res, tc.want)
		}
	}
}

func TestComposableURLModeActivatesViaHasPropURL(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	withURL := []struct {
		kind     string
		id       string
		url      string
		wantKeyO string
	}{
		{"link", "link-u1", "https://example.com/link", "link.open"},
		{"pr", "pr-u1", "https://github.com/org/repo/pull/42", "pr.open"},
		{"service", "svc-u1", "http://127.0.0.1:8080", "service.open"},
		{"slack_message", "slk-u1", "https://slack.com/archives/C123/p1", ""},
		{"context", "ctx-u1", "https://docs.example.com/spec", ""},
	}

	for _, tc := range withURL {
		rec, err := st.Create(ctx, tc.kind, tc.id, map[string]any{"title": tc.id, "url": tc.url})
		if err != nil {
			t.Fatalf("create %s: %v", tc.kind, err)
		}
		a.openRecordShow(rec.Ref())
		a.reloadCache()
		facts := a.currentFacts()
		if !facts.HasMinorMode("minor.url") {
			t.Errorf("%s with url missing minor.url (got %v, props=%v)", tc.kind, facts.MinorModes, facts.FocusedProps)
		}
		if tc.wantKeyO != "" {
			a.keymap.Reset()
			res := a.keymap.Feed("o", facts)
			if !res.Matched || res.Binding.Action != tc.wantKeyO {
				t.Errorf("%s key 'o' = %+v, want %q", tc.kind, res, tc.wantKeyO)
			}
		}

		// `;` Actions includes url.copy and url.open under THIS RECORD targeting rec.
		a.HandleKeyForTest(keymap.Key{Name: ";", Rune: ';'})
		var nounIDs []string
		for _, e := range a.overlayActionItems(facts) {
			if e.scope == keymap.ScopeNoun {
				nounIDs = append(nounIDs, e.spec.ID)
			}
		}
		for _, actID := range []string{"url.copy", "url.open"} {
			if !slices.Contains(nounIDs, actID) {
				t.Errorf("%s THIS RECORD missing %q (got %v)", tc.kind, actID, nounIDs)
			}
			sp, _ := a.catalog.Get(actID)
			if target, _ := a.commandTarget(sp); target != rec.Ref() {
				t.Errorf("%s commandTarget(%s) = %v, want %v", tc.kind, actID, target, rec.Ref())
			}
		}
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
		a.HandleKeyForTest(keymap.Key{Name: "esc"})

		// Chord `y u` copies the record's URL without clashing with any noun keybinding.
		a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
		a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
		if !strings.Contains(a.ui.statusMsg, "Copied URL: "+tc.url) {
			t.Errorf("%s pressing 'y u' status = %q, want Copied URL: %s", tc.kind, a.ui.statusMsg, tc.url)
		}
	}

	// Records without a non-empty url must NOT activate minor.url.
	withoutURL := []struct {
		kind  string
		id    string
		props map[string]any
	}{
		{"task", "task-no-url", map[string]any{"title": "Plain task"}},
		{"document", "doc-no-url", map[string]any{"title": "Plain doc", "path": "/tmp/a.md"}},
		{"context", "ctx-empty-url", map[string]any{"title": "Empty URL context", "url": ""}},
		{"pr", "pr-no-url", map[string]any{"title": "Draft PR without URL"}},
	}
	for _, tc := range withoutURL {
		rec, err := st.Create(ctx, tc.kind, tc.id, tc.props)
		if err != nil {
			t.Fatalf("create %s: %v", tc.kind, err)
		}
		a.openRecordShow(rec.Ref())
		a.reloadCache()
		facts := a.currentFacts()
		if facts.HasMinorMode("minor.url") {
			t.Errorf("%s without url must not activate minor.url (got %v, props=%v)", tc.kind, facts.MinorModes, facts.FocusedProps)
		}
	}
}

func TestComposableGuardNoOverloadedHasPropModes(t *testing.T) {
	ctx := context.Background()
	_, st, _ := newFeedTestRig(t)
	modes, err := st.List(ctx, domain.Query{Kind: "mode"})
	if err != nil {
		t.Fatalf("list modes: %v", err)
	}
	forbidden := map[string]bool{
		"title":   true,
		"summary": true,
		"status":  true,
		"body":    true,
		"path":    true,
	}
	for _, m := range modes {
		when := m.StringProp("when")
		for _, tok := range strings.FieldsFunc(when, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '&' || r == '|' || r == '!' || r == '(' || r == ')'
		}) {
			if prop, ok := strings.CutPrefix(tok, "hasProp:"); ok && forbidden[prop] {
				t.Errorf("seeded mode %q uses forbidden overloaded hasProp:%s (when=%q)", m.ID, prop, when)
			}
		}
	}
}

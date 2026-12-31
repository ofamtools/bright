package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/store"
)

func typeString(a *App, s string) {
	for _, r := range s {
		name := string(r)
		if r == ' ' {
			name = "space"
		}
		a.HandleKeyForTest(keymap.Key{Name: name, Rune: r})
	}
}

func TestCtrlRFilterModeMigrationAndFilesModalCycling(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	// Simulate older database where bind.modal.filter_mode.insert had when="overlayOpen" and key="ctrl+r".
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "bind.modal.filter_mode.insert"}, "when", "overlayOpen"); err != nil {
		t.Fatalf("set legacy when: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "bind.modal.filter_mode.insert"}, "key", "ctrl+r"); err != nil {
		t.Fatalf("set legacy key: %v", err)
	}
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("re-seed migration: %v", err)
	}
	migrated, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: "bind.modal.filter_mode.insert"})
	if err != nil {
		t.Fatalf("get migrated binding: %v", err)
	}
	if got := migrated.StringProp("when"); got != "filterByMode" {
		t.Fatalf("legacy overlayOpen binding was not migrated: got when=%q, want filterByMode", got)
	}
	if got := migrated.StringProp("key"); got != "ctrl+m" {
		t.Fatalf("legacy ctrl+r binding was not migrated: got key=%q, want ctrl+m", got)
	}

	// Verify ctrl+m cycles filter modes inside the Files page search!
	a := newTestAppWithStore(t, st)
	a.SetSize(140, 40)
	dir := t.TempDir()
	for _, name := range []string{"alpha_one.txt", "beta_two.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("hi"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	a.openDirInFilesPage(dir)
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	typeString(a, "aon") // fuzzy matches alpha_one.txt, substring does NOT!
	if a.search.activeModalFilterMode() != filterModeFuzzy {
		t.Fatalf("initial filter mode = %q, want fuzzy", a.search.activeModalFilterMode())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+m"})
	if a.search.activeModalFilterMode() != filterModeSubstring {
		t.Fatalf("ctrl+m in Files search did not cycle to substring, got %q", a.search.activeModalFilterMode())
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+m"})
	if a.search.activeModalFilterMode() != filterModeRegex {
		t.Fatalf("second ctrl+m in Files search did not cycle to regex, got %q", a.search.activeModalFilterMode())
	}
}

func TestUniversalInputPrefixesAcrossTextboxes(t *testing.T) {
	a, st := newClipboardTestApp(t, nil)
	ctx := context.Background()

	// Seed a tracked attachment, a saved command, and a tag so @, /, # all have crisp matches.
	attFile := filepath.Join(t.TempDir(), "design-diagram.png")
	if err := os.WriteFile(attFile, samplePNGBytes(), 0o644); err != nil {
		t.Fatalf("write att: %v", err)
	}
	if _, err := st.Create(ctx, "attachment", "att-pref-1", map[string]any{
		"title": "design-diagram.png", "filename": "design-diagram.png", "path": attFile, "mimeType": "image/png",
	}); err != nil {
		t.Fatalf("create attachment: %v", err)
	}
	if _, err := st.Create(ctx, "command", "cmd-pref-1", map[string]any{
		"title": "deploy-staging", "command": "make deploy-staging",
	}); err != nil {
		t.Fatalf("create command: %v", err)
	}
	if _, err := st.Create(ctx, "tag", "tag-pref-1", map[string]any{
		"name": "urgent-fix", "title": "urgent-fix", "color": "rose",
	}); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	a.reloadCache()

	// 1. Input modal: @ path autocomplete works and replaces @des with @<abs_path> !
	a.openInput(input.Prompt{Title: "Notes", Text: "See "}, false, nil, nil)
	typeString(a, "@des")
	if !a.prefixes.isActive() {
		t.Fatal("expected @ prefix popup to open in Input modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	ip, ok := a.over.activeInputPage()
	if !ok {
		t.Fatal("expected input page open")
	}
	if !strings.Contains(ip.Text(), "@"+attFile) {
		t.Fatalf("input text after @ autocomplete = %q, want @%s", ip.Text(), attFile)
	}

	// 2. Input modal: / command autocomplete inserts command text!
	typeString(a, "/deploy-st")
	if !a.prefixes.isActive() {
		t.Fatal("expected / command popup to open in Input modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if !strings.Contains(ip.Text(), "make deploy-staging") {
		t.Fatalf("input text after / command autocomplete = %q, want 'make deploy-staging'", ip.Text())
	}

	// 3. Input modal: # tag autocomplete inserts #urgent-fix !
	typeString(a, "#urgent-f")
	if !a.prefixes.isActive() {
		t.Fatal("expected # tag popup to open in Input modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	if !strings.Contains(ip.Text(), "#urgent-fix") {
		t.Fatalf("input text after # tag autocomplete = %q, want #urgent-fix", ip.Text())
	}

	// 4. Input modal: $ skill autocomplete discovers skills and inserts $<skill> !
	if _, err := st.Create(ctx, "prompt", "pr-skill-1", map[string]any{
		"title": "mabuchii-triage-skill", "description": "Triage workflow skill", "tags": []string{"skill"},
	}); err != nil {
		t.Fatalf("create skill prompt: %v", err)
	}
	a.reloadCache()
	typeString(a, "$mabuchii-triage")
	if !a.prefixes.isActive() {
		t.Fatal("expected $ skill popup to open in Input modal")
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	if !strings.Contains(ip.Text(), "$mabuchii-triage-skill") {
		t.Fatalf("input text after $ skill autocomplete = %q, want $mabuchii-triage-skill", ip.Text())
	}

	// 5. Esc dismisses popup without leaving insert mode!
	typeString(a, "#urgent-f")
	if !a.prefixes.isActive() {
		t.Fatal("expected # popup active before esc")
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.prefixes.isActive() {
		t.Fatal("expected esc to dismiss prefix popup")
	}
	if a.inputMode() != "insert" {
		t.Fatalf("esc dismissing prefix popup must stay in insert mode, got %q", a.inputMode())
	}
	a.closeModal()

	// 5. Feed composer: @ prefix works in composer too!
	a.ui.page = pageFeed
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	typeString(a, "Review @design-dia")
	if !a.prefixes.isActive() {
		t.Fatal("expected @ prefix popup in Feed composer")
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	if !strings.Contains(a.composer.Text(), "@"+attFile) {
		t.Fatalf("composer text after @ autocomplete = %q, want @%s", a.composer.Text(), attFile)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 6. Opt-out setting ui.input_prefixes=false disables popups completely!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.input_prefixes"}, "value", false)
	a.reloadCache()
	a.openInput(input.Prompt{Title: "OptOut"}, false, nil, nil)
	typeString(a, "@des")
	if a.prefixes.isActive() {
		t.Fatal("expected ui.input_prefixes=false to disable prefix popup")
	}
	a.closeModal()
}

func TestCtrlXSubModeFilePickerAndContextInsertFromModal(t *testing.T) {
	a, st := newClipboardTestApp(t, nil)
	ctx := context.Background()

	// Seed a context record and a link record.
	if _, err := st.Create(ctx, "context", "ctx-ins-1", map[string]any{
		"title": "Deployment Runbook", "body": "Run scripts/deploy.sh --verify",
	}); err != nil {
		t.Fatalf("create context: %v", err)
	}
	a.reloadCache()

	// 1. From Input modal in insert mode: ctrl+x c opens context picker and inserts into Input!
	a.openInput(input.Prompt{Title: "Prompt", Text: "Plan: "}, false, nil, nil)
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+x"})
	if !a.triggers.active() {
		t.Fatal("expected ctrl+x to enter insert sub-mode")
	}
	a.HandleKeyForTest(keymap.Key{Name: "c", Rune: 'c'})
	if a.ui.currentOverlay() != overlayPicker {
		t.Fatalf("expected ctrl+x c to open context picker overlay, got %q", a.ui.currentOverlay())
	}
	typeString(a, "Deployment Runbook")
	pickFocused(a)
	if a.ui.currentOverlay() != overlayInput {
		t.Fatalf("expected closing context picker to return to Input modal, got %q", a.ui.currentOverlay())
	}
	ip, ok := a.over.activeInputPage()
	if !ok || !strings.Contains(ip.Text(), "Run scripts/deploy.sh --verify") {
		t.Fatalf("Input modal text after ctrl+x c = %q", ip.Text())
	}

	// 2. From Input modal in insert mode: ctrl+x f calls up File Picker modal (`overlayFiles`)!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+x"})
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if a.ui.currentOverlay() != overlayFiles {
		t.Fatalf("expected ctrl+x f to open File Picker modal (overlayFiles), got %q", a.ui.currentOverlay())
	}
	// Close File Picker -> returns cleanly to Input modal!
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.currentOverlay() != overlayInput {
		t.Fatalf("expected esc from File Picker to return to Input modal, got %q", a.ui.currentOverlay())
	}
	a.closeModal()
}

func TestVimRegistersAttachmentPasteInModalsAndMultiRegisterYankPaste(t *testing.T) {
	a, st := newClipboardTestApp(t, nil)
	ctx := context.Background()

	// 1. Capture an attachment outside any textbox -> saved in register "@ and ""!
	png := samplePNGBytes()
	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{
			Kind:     ClipboardImage,
			Data:     png,
			Filename: "bug-screen.png",
			MimeType: "image/png",
			Source:   "clipboard_image",
		}, nil
	})
	defer restore()

	recs, err := a.pasteClipboardAttachment()
	if err != nil || len(recs) != 1 {
		t.Fatalf("capture attachment: recs=%+v err=%v", recs, err)
	}
	attPath := recs[0].StringProp("path")
	attReg, ok := a.registerBank().Get(domain.RegAttachment)
	if !ok || attReg.Token != "@"+attPath {
		t.Fatalf(`"@ register = (%+v, %v), want @%s`, attReg, ok, attPath)
	}

	// 2. Open an Input modal in insert mode -> press `ctrl+r` then `@` -> inserts `@<attPath> `!
	a.openInput(input.Prompt{Title: "Bug Report", Text: "See"}, false, nil, nil)
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+r"})
	if !a.regs.isInsertPrompt() {
		t.Fatal("expected ctrl+r in non-filter Input modal to enter register insert prompt")
	}
	a.HandleKeyForTest(keymap.Key{Name: "@", Rune: '@'})
	ip, ok := a.over.activeInputPage()
	if !ok || ip.Text() != "See @"+attPath+" " {
		t.Fatalf("Input modal after ctrl+r @ = %q, want %q", ip.Text(), "See @"+attPath+" ")
	}

	// 3. In Input modal normal mode -> `ctrl+v` STILL pastes attachment (modals never block it!)
	a.HandleKeyForTest(keymap.Key{Name: "esc"}) // insert -> normal in Input modal
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+v"})
	if strings.Count(ip.Text(), "@"+attPath) != 2 {
		t.Fatalf("expected ctrl+v in Input modal normal mode to insert attachment, got %q", ip.Text())
	}
	a.closeModal()

	// 4. Form modal normal mode: `p` pastes register "@ directly into focused text field!
	taskRec, err := st.Create(ctx, "task", "tk-reg-1", map[string]any{"title": "Alpha Task", "body": "Notes"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	a.openFormDialog(form.Ask{
		Record: taskRec,
		Fields: []form.Field{{Name: "body", Label: "Body", Type: domain.PropString, Value: "Notes"}},
	}, false, nil)
	a.HandleKeyForTest(keymap.Key{Name: `"`, Rune: '"'})
	a.HandleKeyForTest(keymap.Key{Name: "@", Rune: '@'})
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	fp, ok := a.over.activeFormPage()
	if !ok {
		t.Fatal("expected form page open")
	}
	if got := domain.FormatValue(fp.Fields()[0].Value); !strings.Contains(got, "@"+attPath) {
		t.Fatalf(`Form field after "@p = %q, want @%s`, got, attPath)
	}
	a.closeModal()

	// 5. Multi-register yank/paste ("ayy, "byy, "ap, "bp) on Tasks + Feed!
	t1, _ := st.Create(ctx, "task", "tk-multi-1", map[string]any{"title": "Task One", "body": "Body One", "order": 10})
	t2, _ := st.Create(ctx, "task", "tk-multi-2", map[string]any{"title": "Task Two", "body": "Body Two", "order": 20})
	a.reloadCache()
	a.performYank("a", t1, true)
	a.performYank("b", t2, true)
	if ea, ok := a.registerBank().Get("a"); !ok || ea.Text != "Body One" {
		t.Fatalf(`"a = %+v, want Body One`, ea)
	}
	if eb, ok := a.registerBank().Get("b"); !ok || eb.Text != "Body Two" {
		t.Fatalf(`"b = %+v, want Body Two`, eb)
	}

	// Paste "a into Feed composer using `"ap`!
	a.ui.page = pageFeed
	a.composer.Clear()
	a.HandleKeyForTest(keymap.Key{Name: `"`, Rune: '"'})
	a.HandleKeyForTest(keymap.Key{Name: "a", Rune: 'a'})
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	if a.composer.Text() != "Body One" {
		t.Fatalf(`Feed composer after "ap = %q, want "Body One"`, a.composer.Text())
	}

	// 6. CLI / MCP register actions via Dispatcher
	if _, err := a.dispatcher.Execute(ctx, "register.set", map[string]any{"register": "z", "text": "Saved note", "kind": "text"}); err != nil {
		t.Fatalf("register.set: %v", err)
	}
	resShow, err := a.dispatcher.Execute(ctx, "register.show", map[string]any{"register": "z"})
	if err != nil || !strings.Contains(resShow.Message, "Saved note") {
		t.Fatalf("register.show = (%+v, %v)", resShow, err)
	}
	resList, err := a.dispatcher.Execute(ctx, "register.list", nil)
	if err != nil {
		t.Fatalf("register.list: %v", err)
	}
	if entries, ok := resList.Data.([]domain.RegisterEntry); !ok || len(entries) < 3 {
		t.Fatalf("register.list entries = %+v", resList.Data)
	}
}

func TestAYankIsKeptOnceAndClearedForGood(t *testing.T) {
	a, st := newClipboardTestApp(t, nil)
	ctx := context.Background()
	one, _ := st.Create(ctx, "task", "tk-1", map[string]any{"title": "One"})
	two, _ := st.Create(ctx, "task", "tk-2", map[string]any{"title": "Two"})
	a.reloadCache()
	a.performYank("a", one, true)
	a.performYank("A", two, true)
	if e, _ := a.registerBank().Get("a"); e.Text != "One\nTwo" {
		t.Fatalf(`"Ayy adds once, and "a is %q`, e.Text)
	}
	a.copyText(page.Copy{Text: "from a page", What: "a line"})
	if e, ok := a.resolveRegisterEntry(""); !ok || e.Text != "from a page" || e.Record != nil {
		t.Fatalf("what a page copies is the last yank: %+v", e)
	}
	if _, err := a.dispatcher.Execute(ctx, "register.clear", nil); err != nil {
		t.Fatal(err)
	}
	for _, reg := range []string{"0", "a", ""} {
		if e, ok := a.resolveRegisterEntry(reg); ok {
			t.Fatalf("register %q came back: %+v", reg, e)
		}
	}
}

func TestRegistersSwitchedOffLeaveOneSlot(t *testing.T) {
	a, st := newClipboardTestApp(t, nil)
	ctx := context.Background()
	if _, err := st.Upsert(ctx, "setting", domain.RegistersSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	one, _ := st.Create(ctx, "task", "tk-1", map[string]any{"title": "One"})
	two, _ := st.Create(ctx, "task", "tk-2", map[string]any{"title": "Two"})
	a.reloadCache()
	a.performYank("a", one, true)
	if _, err := a.dispatcher.Execute(ctx, "record.copy", map[string]any{"kind": "task", "id": two.ID, "register": "b"}); err != nil {
		t.Fatal(err)
	}
	if all := a.registerBank().List(); len(all) != 1 || all[0].Text != "Two" {
		t.Fatalf("one slot with the last yank, not %+v", all)
	}
	if e, ok := a.resolveRegisterEntry("a"); !ok || e.Text != "Two" {
		t.Fatalf("each name means the one slot: %+v", e)
	}
	copiedElsewhere(t, "Three")
	if clip := dispatch.ReadClipboard(); clip != "Three" {
		t.Fatalf("the clipboard has %q", clip)
	}
	res, err := a.dispatcher.Execute(ctx, "register.list", nil)
	if all, _ := res.Data.([]domain.RegisterEntry); err != nil || len(all) != 1 || all[0].Name != domain.RegUnnamed || all[0].Text != "Two" {
		t.Fatalf("the list has more than the one slot: %+v %v", res.Data, err)
	}
	res, err = a.dispatcher.Execute(ctx, "register.show", map[string]any{"register": "+"})
	if e, _ := res.Data.(domain.RegisterEntry); err != nil || e.Text != "Two" {
		t.Fatalf("+ is the one slot too: %+v %v", res.Data, err)
	}
	if e, ok := a.resolveRegisterEntry("+"); !ok || e.Text != "Two" {
		t.Fatalf("+ in the app: %+v", e)
	}
	a.openInput(input.Prompt{Title: "Note", Text: ""}, false, nil, nil)
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+r"})
	if ip, ok := a.over.activeInputPage(); !ok || strings.TrimSpace(ip.Text()) != "Two" {
		t.Fatalf("ctrl+r puts the one slot in, overlay %q", a.ui.currentOverlay())
	}
}

// copiedElsewhere puts a text on the clipboard that these tests read. The real one is not touched.
func copiedElsewhere(t *testing.T, text string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "pbpaste")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf %s '"+text+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// macOS checks a new program when it runs for the first time. On a busy machine that takes
	// longer than ReadClipboard waits, so the first run is here, where nothing waits.
	if out, err := exec.Command(script).Output(); err != nil || string(out) != text {
		t.Fatalf("the script of the clipboard gives %q: %v", out, err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("MABUCHII_NO_EXEC", "0")
}

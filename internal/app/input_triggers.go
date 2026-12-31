package app

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/files"
	"ofam.dev/mabuchii/internal/page/picker"
)

// inputTriggerState holds strictly encapsulated state for the universal ctrl+x
// insert/modal action sub-mode. Zero exported fields.
type inputTriggerState struct {
	submodeActive bool
}

func newInputTriggerState() *inputTriggerState { return &inputTriggerState{} }

func (t *inputTriggerState) active() bool { return t != nil && t.submodeActive }
func (t *inputTriggerState) enter()       { t.submodeActive = true }
func (t *inputTriggerState) exit()        { t.submodeActive = false }

func (t *inputTriggerState) badgeText() string {
	if !t.active() {
		return ""
	}
	return "INSERT-X: " + page.JoinHints(
		page.Hint("file picker", "f"),
		page.Hint("context", "c"),
		page.Hint("register", "r"),
		page.Hint("dictate", "d"),
		page.Hint("prompt/dictation", "p"),
		page.Hint("cmd output", "!"),
		"@ / $ #",
		page.Hint("menu", "?"),
		page.Hint("cancel", "esc"),
	)
}

func (a *App) inputSubmodeKey() string {
	return cmp.Or(a.actionKeyIn("input.submode", "insert", defaultInputSubmodeKey), defaultInputSubmodeKey)
}

// filesDialogSpec constructs a stacked dialog spec for the shared File Picker modal.
func (h *pageHost) filesDialogSpec() page.Spec {
	return h.modalSpec(overlayFiles)
}

func (a *App) enterInputSubmode() {
	if a.triggers == nil {
		a.triggers = newInputTriggerState()
	}
	a.closeInputPrefixPopup()
	a.triggers.enter()
}

// handleInputSubmodeKey handles the second key of the universal `ctrl+x` insert/modal
// sub-mode: f=file picker, c=insert from context, r=register picker, d=dictate, !=output of a shell command, @/$//# = sigil.
func (a *App) handleInputSubmodeKey(k keymap.Key) bool {
	if a.triggers == nil || !a.triggers.active() {
		return false
	}
	a.triggers.exit()
	switch k.Name {
	case "esc":
		a.ui.setStatus("Cancelled insert sub-mode", false)
		return true
	case "f", "ctrl+f":
		a.triggerInputFilePicker()
		return true
	case "c", "ctrl+c":
		a.triggerInputInsertContext()
		return true
	case "r", "ctrl+r":
		a.openRegisterPicker(true)
		return true
	case "d", "ctrl+d":
		a.openDictationModal(map[string]any{"route": domain.DictationRouteFocused})
		return true
	case "p", "ctrl+p":
		a.openPromptSendPicker(nil)
		return true
	case "!":
		a.askInputCommand()
		return true
	case "@":
		a.triggerInputPrefix(domain.PrefixPath)
		return true
	case "/":
		a.triggerInputPrefix(domain.PrefixCommand)
		return true
	case "$":
		a.triggerInputPrefix(domain.PrefixSkill)
		return true
	case "#":
		a.triggerInputPrefix(domain.PrefixTag)
		return true
	case "ctrl+x", "?", "space":
		a.openInputActionsMenu()
		return true
	default:
		a.ui.setStatus("Insert sub-mode: "+page.JoinHints(
			page.Hint("file picker", "f"),
			page.Hint("context", "c"),
			page.Hint("register", "r"),
			page.Hint("dictate", "d"),
			page.Hint("command output", "!"),
			"@ / $ # sigil",
		), false)
		return true
	}
}

func (a *App) openInputActionsMenu() {
	sub := a.inputSubmodeKey()
	items := []picker.Item{
		{ID: "file", Label: "▤ Pick File(s) from File Picker", Badge: sub + " f", Detail: "Open 5-view File Picker modal and insert @path mentions", Color: "cyan"},
		{ID: "context", Label: "◈ Insert from Context", Badge: sub + " c", Detail: "Insert a document, link, snippet, attachment, command, or context note", Color: "emerald"},
		{ID: "register", Label: "⎘ Insert from Register", Badge: sub + " r", Detail: "Pick from Vim registers (\"@ attachment, \"0 yank, \"1-9 history, \"a-z, \"+ clipboard)", Color: "violet"},
		{ID: "dictate", Label: "♪ Dictate Voice Text", Badge: sub + " d", Detail: "Open Phase-1 Dictation modal to record/transcribe and route to this textbox, a pane, or Bank", Color: "emerald"},
		{ID: "prompt", Label: "✦ Insert Saved Prompt or Dictation", Badge: sub + " p", Detail: "Pick any saved prompt or voice dictation from the bank and insert at cursor", Color: "violet"},
		{ID: "output", Label: "! Insert the Output of a Command", Badge: sub + " !", Detail: "Run a shell command and put what it writes at the cursor", Color: "amber"},
		{ID: "ref", Label: "/ref Insert a Reference", Badge: "/ref", Detail: "Choose a noun and a record; the reference shows as a pill that opens it", Color: "cyan"},
		{ID: "@", Label: "@ Path / Attachment Autocomplete", Badge: "@", Detail: "Inline autocomplete for workspace files, tracked files, and attachments", Color: "cyan"},
		{ID: "/", Label: "/ Command & Saved Prompt Autocomplete", Badge: "/", Detail: "Inline autocomplete for saved commands, prompts, and slash commands", Color: "amber"},
		{ID: "$", Label: "$ Skill Autocomplete", Badge: "$", Detail: "Inline autocomplete for installed AI CLI skills", Color: "violet"},
		{ID: "#", Label: "# Tag Autocomplete", Badge: "#", Detail: "Inline autocomplete for Mabuchii tags", Color: "emerald"},
	}
	nest := a.ui.hasOverlay()
	a.openPickerWith(picker.Ask{
		Title:  "Insert / Modal Actions (" + sub + ")",
		Hint:   "Choose an insert helper to run against the active textbox",
		Items:  items,
		Insert: true,
	}, nest, nest, func(it picker.Item) {
		switch it.ID {
		case "file":
			a.triggerInputFilePicker()
		case "context":
			a.triggerInputInsertContext()
		case "register":
			a.openRegisterPicker(true)
		case "dictate":
			a.openDictationModal(map[string]any{"route": domain.DictationRouteFocused})
		case "prompt":
			a.openPromptSendPicker(nil)
		case "output":
			a.askInputCommand()
		case "ref":
			a.openRefPicker(0, "")
		case "@":
			a.triggerInputPrefix(domain.PrefixPath)
		case "/":
			a.triggerInputPrefix(domain.PrefixCommand)
		case "$":
			a.triggerInputPrefix(domain.PrefixSkill)
		case "#":
			a.triggerInputPrefix(domain.PrefixTag)
		}
	})
}

// triggerInputFilePicker calls up the File Picker modal (`overlayFiles`) stacked cleanly
// over insert mode OR any open modal/textbox, inserting `@<abs_path> ` for all picked files.
func (a *App) triggerInputFilePicker() {
	target, hasTarget := a.activeTextTarget(true)
	nest := a.ui.hasOverlay()
	open := a.openDialog
	if nest {
		open = a.pushDialog
	}
	open(overlayFiles, a.hosted.filesDialogSpec(), func(answer any) {
		picked, ok := answer.(files.Picked)
		if !ok {
			return
		}
		paths := picked.Paths
		if len(paths) == 0 && picked.Path != "" {
			paths = []string{picked.Path}
		}
		if len(paths) == 0 {
			return
		}
		for _, p := range paths {
			clean := domain.CleanFSPath(p)
			if clean == "" {
				continue
			}
			a.storeRegister(domain.RegAttachment, domain.RegisterEntry{
				Kind:  domain.RegisterFile,
				Text:  clean,
				Token: "@" + clean,
				Label: filepath.Base(clean),
			})
			if hasTarget {
				target.insert(clean, true)
			}
		}
		if len(paths) == 1 {
			a.ui.setStatus("Inserted @"+paths[0], false)
		} else {
			a.ui.setStatus(fmt.Sprintf("Inserted %d file path(s)", len(paths)), false)
		}
	})
	a.tellOpenModal(page.Show{})
}

// triggerInputInsertContext opens a fuzzy context picker stacked over insert mode OR any
// open modal/textbox, inserting the selected context item's value/path/URL at the caret.
func (a *App) triggerInputInsertContext() {
	target, hasTarget := a.activeTextTarget(true)
	items, byID := a.lib.contextInsertPickerItems()
	if len(items) == 0 {
		a.ui.setStatus("No context items saved yet", false)
		return
	}
	nest := a.ui.hasOverlay()
	a.openPickerWith(picker.Ask{
		Title:  "Insert from Context (" + a.inputSubmodeKey() + " c)",
		Hint:   "Fuzzy search project/task context, docs, links, attachments, snippets & commands",
		Items:  items,
		Insert: true,
	}, nest, nest, func(chosen picker.Item) {
		rec, ok := byID[chosen.ID]
		if !ok {
			return
		}
		val, asAttach := formatContextInsertValue(rec)
		if val == "" {
			return
		}
		cloned := rec.Clone()
		rk := domain.RegisterText
		tok := ""
		if asAttach {
			rk = domain.RegisterAttachment
			tok = "@" + strings.TrimPrefix(val, "@")
		}
		a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{
			Kind:   rk,
			Text:   val,
			Token:  tok,
			Label:  rec.Title(),
			Record: &cloned,
		})
		if hasTarget {
			target.insert(val, asAttach)
			a.ui.setStatus("Inserted context: "+rec.Title(), false)
		} else {
			a.ui.setStatus("Copied context to register: "+rec.Title(), false)
		}
	})
}

func (l *library) contextInsertPickerItems() ([]picker.Item, map[string]domain.Record) {
	byID := map[string]domain.Record{}
	var items []picker.Item
	seen := map[domain.Ref]bool{}
	activeProj := l.ui.activeProjectID()

	addRec := func(rec domain.Record, scopeTag string) {
		if rec.Ref().IsZero() || seen[rec.Ref()] || rec.BoolProp("archived") {
			return
		}
		seen[rec.Ref()] = true
		id := rec.Ref().String()
		byID[id] = rec
		icon, _, col := l.ui.nounStyle(rec.Kind, l.ui.currentPalette())
		val, asAttach := formatContextInsertValue(rec)
		preview := strings.Join(strings.Fields(val), " ")
		if asAttach {
			preview = "@" + strings.TrimPrefix(preview, "@")
		}
		badge := rec.Kind
		if scopeTag != "" {
			badge = scopeTag + "·" + rec.Kind
		}
		if l.ui.isRecordStarred(rec) {
			badge = "★ " + badge
		}
		detail := cmp.Or(preview, rec.Kind)
		if !asAttach && !strings.HasPrefix(detail, "/") && !strings.HasPrefix(detail, "~/") && !strings.HasPrefix(detail, "http://") && !strings.HasPrefix(detail, "https://") {
			detail = truncateTitle(detail, 180)
		}
		items = append(items, picker.Item{
			ID:     id,
			Label:  icon + " " + rec.Title(),
			Badge:  badge,
			Detail: detail,
			Color:  col,
		})
	}

	kinds := []string{"context", "attachment", "document", "link", "snippet", "file", "dir", "command", "service", "pr", "page", "task", "decision", "question"}
	// Pass 1: Items belonging to the active project appear first!
	if activeProj != "" {
		for _, k := range kinds {
			for _, rec := range l.latestRecords(k, 80) {
				if rec.StringProp("projectId") == activeProj || l.recordInProject(rec.Ref(), activeProj) {
					addRec(rec, "proj")
				}
			}
		}
	}
	// Pass 2: All remaining non-archived context items
	for _, k := range kinds {
		for _, rec := range l.latestRecords(k, 80) {
			addRec(rec, "")
		}
	}
	return items, byID
}

func (l *library) recordInProject(ref domain.Ref, projID string) bool {
	for _, p := range l.projectsForRecord(ref) {
		if p.ID == projID {
			return true
		}
	}
	return false
}

// triggerInputPrefix ensures the requested sigil (@, /, $, #) is at the caret
// and immediately opens the sigil popup.
func (a *App) triggerInputPrefix(kind domain.InputPrefixKind) {
	tgt, ok := a.activeTextTarget(true)
	if !ok {
		a.ui.setStatus("Focus a textbox or modal input first", true)
		return
	}
	if !tgt.isInsert() {
		// If on Input modal in normal mode, enter insert mode at end/cursor automatically.
		if ip, okI := a.over.activeInputPage(); okI {
			a.do(ip, page.Caret{Key: "a", Count: 1})
			a.ui.setOverlayInsert(true)
		} else if a.ui.currentPage() == pageFeed && !a.ui.hasOverlay() {
			a.tell(pageFeed, page.Command{Name: "compose"})
		} else if a.ui.currentPage() == pageDashboard && !a.ui.hasOverlay() {
			a.tell(pageDashboard, page.Command{Name: "compose"})
		}
		if next, ok2 := a.activeTextTarget(false); ok2 {
			tgt = next
		}
	}
	if m, has := tgt.tokenPrefixBeforeCaret(); !has || m.Kind != kind {
		before := tgt.beforeCaret()
		ins := string(kind)
		if before != "" && !endsWithWhitespace(before) {
			ins = " " + ins
		}
		tgt.replaceToken(0, ins, false)
	}
	if a.prefixes != nil {
		a.prefixes.clearDismissed()
	}
	a.syncInputPrefixPopup()
	if a.prefixes == nil || !a.prefixes.isActive() {
		a.ui.setStatus(fmt.Sprintf("No %s autocomplete matches found", kind), false)
	}
}

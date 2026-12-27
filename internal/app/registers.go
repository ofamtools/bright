package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/picker"
)

// registerState holds strictly encapsulated Vim-like register interaction state.
// Zero exported fields.
type registerState struct {
	bank            *domain.RegisterBank
	awaitingReg     bool   // `"` pressed in normal/picker mode, awaiting register char
	selectedReg     string // register armed for next yy / p
	insertRegPrompt bool   // `ctrl+r` pressed in non-filter insert mode, awaiting register char
}

func newRegisterState(bank *domain.RegisterBank) *registerState {
	if bank == nil {
		bank = domain.NewRegisterBank()
	}
	return &registerState{bank: bank}
}

func (r *registerState) bankRef() *domain.RegisterBank {
	if r.bank == nil {
		r.bank = domain.NewRegisterBank()
	}
	return r.bank
}

func (r *registerState) isAwaiting() bool     { return r.awaitingReg }
func (r *registerState) startAwaiting()       { r.awaitingReg = true; r.insertRegPrompt = false }
func (r *registerState) isInsertPrompt() bool { return r.insertRegPrompt }
func (r *registerState) startInsertPrompt()   { r.insertRegPrompt = true; r.awaitingReg = false }
func (r *registerState) stopInsertPrompt()    { r.insertRegPrompt = false }
func (r *registerState) armed() string        { return r.selectedReg }
func (r *registerState) arm(reg string)       { r.awaitingReg = false; r.selectedReg = reg }

func (r *registerState) takeArmed() string {
	reg := r.selectedReg
	r.selectedReg = ""
	r.awaitingReg = false
	return reg
}

func (r *registerState) clearPending() {
	r.awaitingReg = false
	r.selectedReg = ""
	r.insertRegPrompt = false
}

func (r *registerState) hasPending() bool {
	return r.awaitingReg || r.selectedReg != "" || r.insertRegPrompt
}

func (r *registerState) badgeText() string {
	switch {
	case r.insertRegPrompt:
		return `REG-INSERT " _ (@ attach · 0-9 · a-z · + clip · ? picker · esc cancel)`
	case r.awaitingReg:
		return `REG " _ (a-z 0-9 @ attach + clip · ? picker · esc cancel)`
	case r.selectedReg != "":
		return fmt.Sprintf("REG %s … (yy copy · p paste)", domain.FormatRegisterName(r.selectedReg))
	default:
		return ""
	}
}

func (a *App) registersEnabled() bool {
	return a.settingBool("ui.registers_enabled", true)
}

func (a *App) registerBank() *domain.RegisterBank {
	if a.regs == nil {
		var bank *domain.RegisterBank
		if a.dispatcher != nil {
			bank = a.dispatcher.Registers()
		}
		a.regs = newRegisterState(bank)
	}
	return a.regs.bankRef()
}

func (a *App) storeRegister(target string, entry domain.RegisterEntry) domain.RegisterEntry {
	stored := a.registerBank().Store(target, entry)
	// Keep legacy uiState yank fields mirrored for existing callers/tests.
	if stored.Name != domain.RegBlackHole {
		a.ui.setYank(stored.Record, stored.Text)
	}
	return stored
}

func (a *App) recordAttachmentInRegisters(records []domain.Record) {
	if len(records) == 0 {
		return
	}
	for _, rec := range records {
		path := strings.TrimSpace(rec.StringProp("path"))
		if path == "" {
			continue
		}
		cloned := rec.Clone()
		label := cmp.Or(rec.StringProp("title"), rec.StringProp("filename"), path)
		a.storeRegister(domain.RegAttachment, domain.RegisterEntry{
			Kind:   domain.RegisterAttachment,
			Text:   path,
			Token:  "@" + path,
			Label:  label,
			Record: &cloned,
		})
	}
}

func (a *App) resolveRegisterEntry(raw string) (domain.RegisterEntry, bool) {
	slot, _, ok := domain.NormalizeRegisterName(raw)
	if !ok {
		return domain.RegisterEntry{}, false
	}
	if slot == domain.RegBlackHole {
		return domain.RegisterEntry{}, false
	}
	if slot == domain.RegClipboard {
		if entry, okC := a.readClipboardAsRegister(); okC {
			return entry, true
		}
		return domain.RegisterEntry{}, false
	}
	if entry, found := a.registerBank().Get(slot); found {
		return entry, true
	}
	// Backwards-compatible fallback when a test populated ui.yankRec / ui.yankText directly.
	if slot == domain.RegUnnamed || slot == domain.RegYank {
		if rec, txt := a.ui.yankSnapshot(); rec != nil || txt != "" {
			rk := domain.RegisterText
			tok := ""
			label := ""
			if rec != nil {
				rk = domain.RegisterRecord
				label = rec.Title()
				if rec.Kind == "attachment" {
					rk = domain.RegisterAttachment
					if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
						tok = "@" + p
					}
				} else if rec.Kind == "file" || rec.Kind == "dir" {
					rk = domain.RegisterFile
					if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
						tok = "@" + p
					}
				}
			}
			return domain.RegisterEntry{Name: slot, Kind: rk, Text: txt, Token: tok, Label: label, Record: rec}, true
		}
		if clip, okC := a.readClipboardAsRegister(); okC {
			return clip, true
		}
	}
	return domain.RegisterEntry{}, false
}

func (a *App) readClipboardAsRegister() (domain.RegisterEntry, bool) {
	txt := dispatch.ReadClipboard()
	if strings.TrimSpace(txt) == "" {
		return domain.RegisterEntry{}, false
	}
	if files := parseClipboardFilePaths(txt); len(files) > 0 {
		return domain.RegisterEntry{
			Name:  domain.RegClipboard,
			Kind:  domain.RegisterFile,
			Text:  files[0],
			Token: "@" + files[0],
			Label: "Clipboard file · " + files[0],
		}, true
	}
	return domain.RegisterEntry{
		Name:  domain.RegClipboard,
		Kind:  domain.RegisterText,
		Text:  txt,
		Label: "System clipboard",
	}, true
}

// handleRegisterPrefixKey intercepts Vim `"` register prefixes in normal/picker mode
// and `ctrl+r` single-key register insertion in non-filter insert mode.
func (a *App) handleRegisterPrefixKey(k keymap.Key) bool {
	if !a.registersEnabled() || a.regs == nil {
		return false
	}

	// 1. Insert-mode `ctrl+r` register insertion prompt
	if a.regs.isInsertPrompt() {
		a.regs.stopInsertPrompt()
		if k.Name == "esc" {
			a.setStatus("Cancelled register insert", false)
			return true
		}
		if k.Name == "ctrl+r" || k.Name == "?" || k.Name == "space" {
			a.openRegisterPicker(true)
			return true
		}
		regKey := registerKeyFromKey(k)
		if !domain.IsValidRegister(regKey) {
			a.setStatus("Unknown register "+k.Name+" (use @, 0-9, a-z, +, or ? for picker)", true)
			return true
		}
		a.insertRegisterIntoActiveTarget(regKey)
		return true
	}

	// 2. Normal/picker-mode `"` awaiting register char
	if a.regs.isAwaiting() {
		if k.Name == "esc" {
			a.regs.clearPending()
			return true
		}
		if k.Name == "?" || k.Name == "space" {
			a.regs.clearPending()
			a.openRegisterPicker(false)
			return true
		}
		regKey := registerKeyFromKey(k)
		if !domain.IsValidRegister(regKey) {
			a.regs.clearPending()
			a.setStatus("Unknown register "+k.Name, true)
			return true
		}
		a.regs.arm(regKey)
		return true
	}

	// 3. Start `"` prefix in normal or picker mode (outside live PTY / copy mode / pending chords)
	mode := a.inputMode()
	if k.Name == `"` && (mode == "normal" || mode == "picker") &&
		!a.sideTabsFocused() &&
		a.ui.currentOverlay() != overlayCopyMode &&
		a.ui.currentOverlay() != overlayAbout &&
		a.ui.currentOverlay() != overlayHelp &&
		a.keymap.Pending() == "" &&
		!a.ui.isWinPrefixPending() {
		a.regs.startAwaiting()
		return true
	}
	return false
}

func registerKeyFromKey(k keymap.Key) string {
	if len(k.Name) == 1 {
		return k.Name
	}
	if k.Rune != 0 && k.Rune < 128 {
		return string(k.Rune)
	}
	return ""
}

func (a *App) insertRegisterIntoActiveTarget(reg string) {
	entry, ok := a.resolveRegisterEntry(reg)
	if !ok {
		a.setStatus(fmt.Sprintf("Register %s is empty", domain.FormatRegisterName(reg)), false)
		return
	}
	tgt, okT := a.activeTextTarget(true)
	if !okT {
		a.setStatus("No active textbox for register insert", true)
		return
	}
	asAttach := entry.Kind == domain.RegisterAttachment || entry.Kind == domain.RegisterFile
	val := entry.Text
	if asAttach && entry.Token != "" {
		val = strings.TrimPrefix(entry.Token, "@")
	}
	tgt.insert(val, asAttach)
	a.setStatus(fmt.Sprintf("Inserted %s (%s): %s", domain.FormatRegisterName(reg), entry.Kind, entry.Preview()), false)
}

func (a *App) performYank(explicitReg string, rec domain.Record, hasFocus bool) {
	reg := strings.TrimSpace(explicitReg)
	if reg == "" && a.regs != nil {
		reg = a.regs.takeArmed()
	}

	// 1. Input dialog: yank the input buffer text directly.
	if ip, ok := a.activeInputPage(); ok {
		txt := ip.Text()
		if strings.TrimSpace(txt) == "" {
			a.setStatus("Input is empty", false)
			return
		}
		stored := a.storeRegister(reg, domain.RegisterEntry{
			Kind:  domain.RegisterText,
			Text:  txt,
			Label: ip.Title(),
		})
		if reg != domain.RegBlackHole {
			dispatch.CopyClipboard(txt)
		}
		a.setStatus(fmt.Sprintf("Yanked %s -> %s", ip.Title(), domain.FormatRegisterName(stored.Name)), false)
		return
	}

	// 2. Form modal: yank the focused field value (or active edit buffer).
	if fp, ok := a.activeFormPage(); ok {
		var label, txt string
		if fp.EditingText() {
			txt = fp.EditText()
			label = "Form field"
		} else {
			fields := fp.Fields()
			idx := fp.FieldIndex()
			if idx >= 0 && idx < len(fields) && !fields[idx].IsAddRow {
				fld := fields[idx]
				label = cmp.Or(fld.Label, fld.Name)
				txt = domain.FormatValue(fld.Value)
			}
		}
		if strings.TrimSpace(txt) == "" {
			a.setStatus("Field is empty", false)
			return
		}
		stored := a.storeRegister(reg, domain.RegisterEntry{
			Kind:  domain.RegisterText,
			Text:  txt,
			Label: label,
		})
		if reg != domain.RegBlackHole {
			dispatch.CopyClipboard(txt)
		}
		a.setStatus(fmt.Sprintf("Yanked field %s -> %s", label, domain.FormatRegisterName(stored.Name)), false)
		return
	}

	// 3. Focused record on any page (Tasks, Feed, Data, Files, Show, Attachments, etc.)
	if !hasFocus {
		a.setStatus("Nothing focused to copy", false)
		return
	}
	cloned := rec.Clone()
	copied := dispatch.RecordCopyText(rec)
	rk := domain.RegisterRecord
	tok := ""
	switch rec.Kind {
	case "attachment":
		rk = domain.RegisterAttachment
		if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
			tok = "@" + p
		}
	case "file", "dir":
		rk = domain.RegisterFile
		if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
			tok = "@" + p
		}
	}
	stored := a.storeRegister(reg, domain.RegisterEntry{
		Kind:   rk,
		Text:   copied,
		Token:  tok,
		Label:  rec.Title(),
		Record: &cloned,
	})
	if reg != domain.RegBlackHole {
		dispatch.CopyClipboard(copied)
	}
	// Persist/dispatch through store when record exists there; live/synthetic records succeed locally too.
	if a.store != nil {
		if _, err := a.store.Get(a.ctxBG(), rec.Ref()); err == nil {
			_ = a.runAction("record.copy", map[string]any{"kind": rec.Kind, "id": rec.ID, "register": reg})
		}
	}
	msg := fmt.Sprintf("Copied %s: %s", rec.Kind, rec.Title())
	if reg != "" && reg != domain.RegUnnamed {
		msg = fmt.Sprintf("Copied %s -> %s: %s", rec.Kind, domain.FormatRegisterName(stored.Name), rec.Title())
	} else if rk == domain.RegisterAttachment || rk == domain.RegisterFile {
		msg = fmt.Sprintf("Copied %s -> %s & \"@: %s", rec.Kind, domain.FormatRegisterName(stored.Name), rec.Title())
	}
	a.setStatus(msg, false)
}

func (a *App) performPaste(explicitReg string, rec domain.Record, hasFocus bool) {
	reg := strings.TrimSpace(explicitReg)
	if reg == "" && a.regs != nil {
		reg = a.regs.takeArmed()
	}

	entry, okE := a.resolveRegisterEntry(reg)
	if !okE {
		if reg != "" && reg != domain.RegUnnamed {
			a.setStatus(fmt.Sprintf("Register %s is empty", domain.FormatRegisterName(reg)), false)
		} else {
			a.setStatus("Nothing copied (use yy to copy first)", false)
		}
		return
	}

	asAttach := entry.Kind == domain.RegisterAttachment || entry.Kind == domain.RegisterFile
	insertVal := entry.Text
	if asAttach && entry.Token != "" {
		insertVal = strings.TrimPrefix(entry.Token, "@")
	}

	// 1. Any active textbox or modal text surface (Input, Form text field, Picker/Dropdown/Palette filter, Reply, Feed composer, active inline editor)
	if tgt, okT := a.activeTextTarget(true); okT {
		tgt.insert(insertVal, asAttach)
		if tgt.label() == "composer" {
			a.setStatus("Pasted into Feed composer", false)
		} else {
			a.setStatus(fmt.Sprintf("Pasted %s into %s", domain.FormatRegisterName(cmp.Or(reg, entry.Name)), tgt.label()), false)
		}
		return
	}

	// 2. Attachment record pasted onto a focused Task/Turn/Pane -> link attachment to target!
	if entry.Kind == domain.RegisterAttachment && entry.Record != nil && hasFocus && (rec.Kind == "task" || rec.Kind == "pane" || rec.Kind == "turn") && a.store != nil {
		patch := map[string]any{}
		switch rec.Kind {
		case "task":
			patch["taskId"] = rec.ID
		case "pane":
			patch["paneId"] = rec.ID
		case "turn":
			if pid := rec.StringProp("paneId"); pid != "" {
				patch["paneId"] = pid
			}
			if tid := rec.StringProp("taskId"); tid != "" {
				patch["taskId"] = tid
			}
		}
		if len(patch) > 0 {
			_, _ = a.store.Patch(a.ctxBG(), entry.Record.Ref(), patch)
		}
		_, _ = a.store.Relate(a.ctxBG(), entry.Record.Ref(), "attached_to", rec.Ref(), nil)
		a.reloadCache()
		a.setStatus(fmt.Sprintf("Attached %s to %s: %s", entry.Preview(), rec.Kind, rec.Title()), false)
		return
	}

	// 3. Structured record clone (e.g. cloning a task below the focused task)
	if entry.Record != nil && entry.Record.Kind != "pane" && entry.Record.Kind != "turn" && entry.Record.Kind != "attachment" {
		callArgs := map[string]any{
			"kind": entry.Record.Kind,
			"id":   entry.Record.ID,
		}
		if entry.Record.Kind == "task" && hasFocus && rec.Kind == "task" {
			callArgs["afterId"] = rec.ID
		}
		res, err := a.dispatcher.Execute(context.Background(), "record.paste", callArgs)
		if err != nil {
			a.setStatus(err.Error(), true)
			return
		}
		a.reloadCache()
		if pasted, okP := res.Data.(domain.Record); okP && pasted.Kind == "task" {
			a.finishPastedTask(pasted)
		}
		a.setStatus(res.Message, false)
		return
	}

	// 4. Plain text or path pasted on Tasks -> create a new task below focused task
	txt := strings.TrimSpace(entry.InsertText())
	if txt != "" && (a.ui.currentPage() == pageTasks || a.tasksModalOpen()) {
		callArgs := map[string]any{"kind": "task", "text": txt}
		if hasFocus && rec.Kind == "task" {
			callArgs["afterId"] = rec.ID
		}
		if activeProj := a.activeProjectID(); activeProj != "" {
			callArgs["projectId"] = activeProj
		}
		res, err := a.dispatcher.Execute(context.Background(), "record.paste", callArgs)
		if err != nil {
			a.setStatus(err.Error(), true)
			return
		}
		a.reloadCache()
		if pasted, okP := res.Data.(domain.Record); okP {
			a.finishPastedTask(pasted)
		}
		a.setStatus(res.Message, false)
		return
	}

	a.setStatus("Nothing to paste here (open a textbox or focus a list)", false)
}

func (a *App) finishPastedTask(pasted domain.Record) {
	if td := a.activeTodayFilterDate(); a.markNeeded(td, pasted.StringProp("parentId")) {
		_, _ = a.store.Patch(context.Background(), pasted.Ref(), map[string]any{
			"todayDate":    td,
			"todayHistory": []string{td},
		})
		a.reloadCache()
	}
	if a.tasksModalOpen() {
		a.tellModal(overlayTasks, page.Show{Record: pasted})
	} else {
		a.tell(pageTasks, page.Show{Record: pasted})
	}
}

func (a *App) openRegisterPicker(insertOnly bool) {
	target, hasTarget := a.activeTextTarget(true)
	rec, hasFocus := a.focusedRecord()

	entries := a.registerBank().List()
	if clip, ok := a.readClipboardAsRegister(); ok {
		entries = append(entries, clip)
	}
	if len(entries) == 0 {
		a.setStatus("All registers are empty — yank with yy or paste an attachment with ctrl+v", false)
		return
	}

	items := make([]picker.Item, 0, len(entries))
	for _, e := range entries {
		col := "cyan"
		switch {
		case e.Name == domain.RegAttachment || e.Kind == domain.RegisterAttachment:
			col = "emerald"
		case e.Name == domain.RegClipboard:
			col = "amber"
		case len(e.Name) == 1 && e.Name[0] >= 'a' && e.Name[0] <= 'z':
			col = "violet"
		case len(e.Name) == 1 && e.Name[0] >= '1' && e.Name[0] <= '9':
			col = "muted"
		}
		detail := domain.RegisterDescription(e.Name)
		if ins := strings.TrimSpace(e.InsertText()); ins != "" && ins != e.Preview() {
			detail += " · " + truncateTitle(strings.Join(strings.Fields(ins), " "), 48)
		}
		items = append(items, picker.Item{
			ID:     e.Name,
			Label:  fmt.Sprintf("%-3s %s", domain.FormatRegisterName(e.Name), e.Preview()),
			Badge:  string(e.Kind),
			Detail: detail,
			Color:  col,
		})
	}

	nest := a.ui.hasOverlay()
	title := "Registers · Paste or Insert"
	hint := "Enter pastes selected register (\"@ attachment · \"0 yank · \"1-9 history · \"a-z named · \"+ clipboard)"
	a.openPickerWith(picker.Ask{
		Title:  title,
		Hint:   hint,
		Items:  items,
		Insert: true,
	}, nest, nest, func(chosen picker.Item) {
		entry, ok := a.resolveRegisterEntry(chosen.ID)
		if !ok {
			return
		}
		if hasTarget {
			asAttach := entry.Kind == domain.RegisterAttachment || entry.Kind == domain.RegisterFile
			val := entry.Text
			if asAttach && entry.Token != "" {
				val = strings.TrimPrefix(entry.Token, "@")
			}
			target.insert(val, asAttach)
			a.setStatus(fmt.Sprintf("Inserted %s: %s", domain.FormatRegisterName(chosen.ID), entry.Preview()), false)
			return
		}
		if !insertOnly {
			a.performPaste(chosen.ID, rec, hasFocus)
		}
	})
}

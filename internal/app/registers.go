package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
)

// registerState holds strictly encapsulated Vim-like register interaction state.
// Zero exported fields.
type registerState struct {
	bank            *domain.RegisterBank
	awaitingReg     bool   // `"` pressed in normal/picker mode, awaiting register char
	selectedReg     string // register armed for next yy / p
	insertRegPrompt bool   // `ctrl+r` pressed in insert mode, awaiting register char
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

func (r *registerState) arm(reg string) { r.awaitingReg = false; r.selectedReg = reg }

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
		return `REG-INSERT " _ (` + page.JoinHints(page.Hint("attach", "@"), "0-9", "a-z", page.Hint("clip", "+"), page.Hint("picker", "?"), page.Hint("cancel", "esc")) + ")"
	case r.awaitingReg:
		return `REG " _ (` + page.JoinHints("a-z 0-9 @ attach + clip", page.Hint("picker", "?"), page.Hint("cancel", "esc")) + ")"
	case r.selectedReg != "":
		return fmt.Sprintf("REG %s … (%s)", domain.FormatRegisterName(r.selectedReg), page.JoinHints(page.Hint("copy", "yy"), page.Hint("paste", "p")))
	default:
		return ""
	}
}

func (u *uiState) registersEnabled() bool {
	return u.settingBool(domain.RegistersSetting, true)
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
	var stored domain.RegisterEntry
	if a.ui.registersEnabled() || strings.TrimSpace(target) == domain.RegBlackHole {
		stored = a.registerBank().Store(target, entry)
	} else {
		stored = a.registerBank().StoreOnly(entry)
	}
	if stored.Name != domain.RegBlackHole {
		a.ui.setYank(stored.Record, stored.Text)
	}
	return stored
}

func (a *App) recordAttachmentInRegisters(records []domain.Record) {
	if !a.ui.registersEnabled() {
		return // the one slot is for what was yanked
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
	if !a.ui.registersEnabled() {
		slot = domain.RegUnnamed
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
	if slot == domain.RegUnnamed { // nothing was copied in Mabuchii, so p takes what another app copied
		return a.readClipboardAsRegister()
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
// and `ctrl+r` single-key register insertion in insert mode.
func (a *App) handleRegisterPrefixKey(k keymap.Key) bool {
	if !a.ui.registersEnabled() || a.regs == nil {
		return false
	}

	// 1. Insert-mode `ctrl+r` register insertion prompt
	if a.regs.isInsertPrompt() {
		a.regs.stopInsertPrompt()
		if k.Name == "esc" {
			a.ui.setStatus("Cancelled register insert", false)
			return true
		}
		if k.Name == "ctrl+r" || k.Name == "?" || k.Name == "space" {
			a.openRegisterPicker(true)
			return true
		}
		regKey := registerKeyFromKey(k)
		if !domain.IsValidRegister(regKey) {
			a.ui.setStatus("Unknown register "+k.Name+" (use @, 0-9, a-z, +, or ? for picker)", true)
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
			a.ui.setStatus("Unknown register "+k.Name, true)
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
		a.ui.setStatus(fmt.Sprintf("Register %s is empty", domain.FormatRegisterName(reg)), false)
		return
	}
	tgt, okT := a.activeTextTarget(true)
	if !okT {
		a.ui.setStatus("No active textbox for register insert", true)
		return
	}
	asAttach := entry.Kind == domain.RegisterAttachment || entry.Kind == domain.RegisterFile
	val := entry.Text
	if asAttach && entry.Token != "" {
		val = strings.TrimPrefix(entry.Token, "@")
	}
	tgt.insert(val, asAttach)
	a.ui.setStatus(fmt.Sprintf("Inserted %s (%s): %s", domain.FormatRegisterName(reg), entry.Kind, entry.Preview()), false)
}

func (a *App) performYank(explicitReg string, rec domain.Record, hasFocus bool) {
	reg := strings.TrimSpace(explicitReg)
	if reg == "" && a.regs != nil {
		reg = a.regs.takeArmed()
	}

	// 1. Input dialog: yank the input buffer text directly.
	if ip, ok := a.over.activeInputPage(); ok {
		txt := ip.Text()
		if strings.TrimSpace(txt) == "" {
			a.ui.setStatus("Input is empty", false)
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
		a.ui.setStatus(fmt.Sprintf("Yanked %s -> %s", ip.Title(), domain.FormatRegisterName(stored.Name)), false)
		return
	}

	// 2. Form modal: yank the focused field value (or active edit buffer).
	if fp, ok := a.over.activeFormPage(); ok {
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
			a.ui.setStatus("Field is empty", false)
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
		a.ui.setStatus(fmt.Sprintf("Yanked field %s -> %s", label, domain.FormatRegisterName(stored.Name)), false)
		return
	}

	// 3. Focused record on any page (Tasks, Feed, Data, Files, Show, Attachments, etc.)
	if !hasFocus {
		a.ui.setStatus("Nothing focused to copy", false)
		return
	}
	cloned := rec.Clone()
	copied := dispatch.RecordCopyText(rec, a.ui.schemaFor(rec.Kind))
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
	msg := fmt.Sprintf("Copied %s: %s", rec.Kind, rec.Title())
	if reg != "" && reg != domain.RegUnnamed {
		msg = fmt.Sprintf("Copied %s -> %s: %s", rec.Kind, domain.FormatRegisterName(stored.Name), rec.Title())
	} else if rk == domain.RegisterAttachment || rk == domain.RegisterFile {
		msg = fmt.Sprintf("Copied %s -> %s & \"@: %s", rec.Kind, domain.FormatRegisterName(stored.Name), rec.Title())
	}
	a.ui.setStatus(msg, false)
}

func (a *App) performYankText(explicitReg, label, text string, rec domain.Record) {
	reg := strings.TrimSpace(explicitReg)
	if reg == "" && a.regs != nil {
		reg = a.regs.takeArmed()
	}
	if strings.TrimSpace(text) == "" {
		a.ui.setStatus("Nothing to copy", false)
		return
	}
	entry := domain.RegisterEntry{
		Kind:  domain.RegisterText,
		Text:  text,
		Label: cmp.Or(label, rec.Title()),
	}
	if !rec.Ref().IsZero() {
		cloned := rec.Clone()
		entry.Record = &cloned
	}
	stored := a.storeRegister(reg, entry)
	if reg != domain.RegBlackHole {
		dispatch.CopyClipboard(text)
	}
	msg := fmt.Sprintf("Copied %s: %s", cmp.Or(label, "text"), text)
	if reg != "" && reg != domain.RegUnnamed {
		msg = fmt.Sprintf("Copied %s -> %s: %s", cmp.Or(label, "text"), domain.FormatRegisterName(stored.Name), text)
	}
	a.ui.setStatus(msg, false)
}

func (a *App) handleYankAction(actionID string, args map[string]any, rec domain.Record, hasFocus bool) bool {
	switch actionID {
	case "record.copy":
		a.performYank(domain.FormatValue(args["register"]), rec, hasFocus)
		return true
	case "record.paste":
		a.performPaste(domain.FormatValue(args["register"]), rec, hasFocus)
		return true
	case "record.copy_title", "record.copy_id", "record.copy_ref", "record.copy_markdown", "record.copy_prop":
		if explicitID := strings.TrimSpace(domain.FormatValue(args["id"])); explicitID != "" && (!hasFocus || explicitID != rec.ID) {
			return false
		}
		a.performYankVariant(actionID, args, rec, hasFocus)
		return true
	case "place.copy_path", "place.copy_dirname", "branch.copy", "commit.copy_sha", "cmd.copy":
		if strings.TrimSpace(domain.FormatValue(args["register"])) == "" && a.regs != nil {
			if armed := a.regs.takeArmed(); armed != "" {
				args["register"] = armed
			}
		}
	}
	return false
}

func (a *App) performYankVariant(actionID string, args map[string]any, rec domain.Record, hasFocus bool) {
	if !hasFocus {
		a.ui.setStatus("Nothing focused to copy", false)
		return
	}
	reg := strings.TrimSpace(domain.FormatValue(args["register"]))
	switch actionID {
	case "record.copy_title":
		a.performYankText(reg, "title", rec.Title(), rec)
	case "record.copy_id":
		a.performYankText(reg, "ID", rec.ID, rec)
	case "record.copy_ref":
		a.performYankText(reg, "ref", rec.Ref().String(), rec)
	case "record.copy_markdown":
		webURL := ""
		if wp, ok := a.mux.(interface{ WebURL() string }); ok {
			webURL = strings.TrimSpace(wp.WebURL())
		}
		md := dispatch.RecordMarkdownLink(rec, a.ui.schemaFor(rec.Kind), webURL)
		a.performYankText(reg, "Markdown link", md, rec)
	case "record.copy_prop":
		prop := strings.TrimSpace(domain.FormatValue(args["prop"]))
		if prop == "" {
			if reg == "" && a.regs != nil {
				reg = a.regs.takeArmed()
			}
			a.openYankPropPicker(rec, reg)
			return
		}
		val, ok := rec.Prop(prop)
		if !ok {
			a.ui.setStatus(fmt.Sprintf("%s has no property %q", rec.Ref(), prop), true)
			return
		}
		a.performYankText(reg, prop, strings.TrimSpace(domain.FormatValue(val)), rec)
	}
}

func (a *App) openYankPropPicker(rec domain.Record, reg string) {
	sc := a.ui.schemaFor(rec.Kind)
	all := rec.AllProperties()
	items := make([]picker.Item, 0, len(all))
	values := make(map[string]string, len(all))
	for _, p := range all {
		raw := strings.TrimSpace(domain.FormatValue(p.Value))
		if raw == "" {
			continue
		}
		values[p.Name] = raw
		ps, declared := sc.PropertySpec(p.Name)
		label := p.Name
		if declared && strings.TrimSpace(ps.Label) != "" && ps.Label != p.Name {
			label = p.Name + " (" + ps.Label + ")"
		}
		badge := "extra"
		color := "muted"
		if domain.IsCoreProperty(p.Name) {
			badge = "core"
			color = "cyan"
		} else if declared && ps.Type != "" {
			badge = string(ps.Type)
			color = "sky"
			switch ps.Type {
			case domain.PropURL, domain.PropCommand:
				color = "amber"
			case domain.PropFile, domain.PropDir, domain.PropPath:
				color = "emerald"
			case domain.PropRef:
				color = "violet"
			}
		}
		preview := strings.NewReplacer("\r", " ", "\n", " ↵ ").Replace(raw)
		items = append(items, picker.Item{
			ID:     p.Name,
			Label:  label,
			Badge:  badge,
			Detail: preview,
			Color:  color,
		})
	}
	if len(items) == 0 {
		a.ui.setStatus("Focused record has no non-empty properties", false)
		return
	}
	title := fmt.Sprintf("Copy Property · %s (%s)", rec.Title(), rec.Kind)
	a.openPicker(title, "Pick any property value to copy to register & clipboard", items, func(it picker.Item) {
		a.performYankText(reg, it.ID, values[it.ID], rec)
	})
}

func (a *App) performPaste(explicitReg string, rec domain.Record, hasFocus bool) {
	reg := strings.TrimSpace(explicitReg)
	if reg == "" && a.regs != nil {
		reg = a.regs.takeArmed()
	}

	entry, okE := a.resolveRegisterEntry(reg)
	if !okE {
		if reg != "" && reg != domain.RegUnnamed {
			a.ui.setStatus(fmt.Sprintf("Register %s is empty", domain.FormatRegisterName(reg)), false)
		} else {
			a.ui.setStatus("Nothing copied (use yy to copy first)", false)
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
			a.ui.setStatus("Pasted into Feed composer", false)
		} else {
			a.ui.setStatus(fmt.Sprintf("Pasted %s into %s", domain.FormatRegisterName(cmp.Or(reg, entry.Name)), tgt.label()), false)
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
		ctx := a.writeOriginCtx()
		if len(patch) > 0 {
			_, _ = a.store.Patch(ctx, entry.Record.Ref(), patch)
		}
		_, _ = a.store.Relate(ctx, entry.Record.Ref(), "attached_to", rec.Ref(), nil)
		a.reloadCache()
		a.ui.setStatus(fmt.Sprintf("Attached %s to %s: %s", entry.Preview(), rec.Kind, rec.Title()), false)
		return
	}

	// 3. Structured record clone (e.g. cloning a task below the focused task)
	if entry.Record != nil && entry.Record.Kind != "pane" && entry.Record.Kind != "turn" && entry.Record.Kind != "attachment" {
		callArgs := map[string]any{
			"kind": entry.Record.Kind,
			"id":   entry.Record.ID,
		}
		if entry.Record.Kind == "task" && hasFocus && rec.Kind == "task" {
			param, id := a.pasteBeside(rec)
			callArgs[param] = id
		}
		res, err := a.execute(context.Background(), "record.paste", callArgs)
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.reloadCache()
		if pasted, okP := res.Data.(domain.Record); okP && pasted.Kind == "task" {
			a.finishPastedTask(pasted)
		}
		a.ui.setStatus(res.Message, false)
		return
	}

	// 4. Plain text or path pasted on Tasks -> create a new task below focused task
	txt := strings.TrimSpace(entry.InsertText())
	if txt != "" && (a.ui.currentPage() == pageTasks || a.ui.tasksModalOpen()) {
		callArgs := map[string]any{"kind": "task", "text": txt}
		if hasFocus && rec.Kind == "task" {
			param, id := a.pasteBeside(rec)
			callArgs[param] = id
		}
		if activeProj := a.ui.activeProjectID(); activeProj != "" {
			callArgs["projectId"] = activeProj
		}
		res, err := a.execute(context.Background(), "record.paste", callArgs)
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.reloadCache()
		if pasted, okP := res.Data.(domain.Record); okP {
			a.finishPastedTask(pasted)
		}
		a.ui.setStatus(res.Message, false)
		return
	}

	a.ui.setStatus("Nothing to paste here (open a textbox or focus a list)", false)
}

func (a *App) finishPastedTask(pasted domain.Record) {
	ctx := a.writeOriginCtx()
	if td := a.activeTodayFilterDate(); a.markNeeded(td, pasted.StringProp("parentId")) {
		_, _ = a.store.Patch(ctx, pasted.Ref(), map[string]any{
			"todayDate":    td,
			"todayHistory": []string{td},
		})
		a.reloadCache()
	}
	a.applyActiveScopeToTaskRecord(ctx, pasted, false)
	a.tellTasks(page.Show{Record: pasted})
}

func (a *App) openRegisterPicker(insertOnly bool) {
	if !a.ui.registersEnabled() { // there is only one to pick
		if insertOnly {
			a.insertRegisterIntoActiveTarget(domain.RegUnnamed)
			return
		}
		rec, ok := a.focusedRecord()
		a.performPaste("", rec, ok)
		return
	}
	target, hasTarget := a.activeTextTarget(true)
	rec, hasFocus := a.focusedRecord()

	entries := a.registerBank().List()
	if clip, ok := a.readClipboardAsRegister(); ok {
		entries = append(entries, clip)
	}
	if len(entries) == 0 {
		yankKey := strings.ReplaceAll(cmp.Or(a.actionKey("record.yank", "y y"), "y y"), " ", "")
		a.ui.setStatus("All registers are empty — yank with "+yankKey+" or paste an attachment with "+defaultAttachPasteKey, false)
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
			a.ui.setStatus(fmt.Sprintf("Inserted %s: %s", domain.FormatRegisterName(chosen.ID), entry.Preview()), false)
			return
		}
		if !insertOnly {
			a.performPaste(chosen.ID, rec, hasFocus)
		}
	})
}

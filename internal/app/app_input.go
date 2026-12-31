package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/bypane"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/promptbank"
)

func (a *App) handleKey(k keymap.Key) {
	a.refreshCacheIfNeeded()
	now := time.Now()
	a.noteUserKey(now)
	if k.Name == "paste_end" {
		// Guarantee paste_end always clears bracketed paste even if an early handler consumes it
		// (splash, panePaste, sandbox bind, or attached terminal).
		defer a.ui.endBracketedPaste()
	} else if k.Name != "paste_start" && k.Name != keymap.PasteText {
		timeout := time.Duration(a.ui.settingInt(domain.PasteTimeoutSetting, domain.DefaultPasteTimeoutMS)) * time.Millisecond
		a.ui.expireStalePaste(now, timeout)
	}
	if a.dismissSplash(k) {
		return
	}
	if a.pasteKey(k) {
		return
	}
	defer a.settlePaneQueue()
	defer a.notePageLook()
	defer a.settleSideTabs(a.ui.savedSideTabs(), a.shownPageKey())
	a.settleReply()
	if a.handleSandboxKey(k) {
		return
	}
	if k.IsMouse() {
		a.handleMouse(k)
		return
	}
	if a.strayKey(k) {
		return
	}
	if k.Name == "esc" && !a.ui.inPasteMode() && a.putSideRowBack() {
		return
	}
	a.steps.saw(k.Name, a.ui.typing())
	a.tellConfirm(k.Name)
	a.syncFocusedDots()

	// Global clipboard paste/attachment capture across live panes, insert textboxes, and normal mode.
	if a.handleClipboardAttach(k) {
		return
	}

	// Global action-history marker (`alt+k` by default) works from ANY mode/surface (even live PTY & insert).
	if k.Name != "" && !k.IsMouse() {
		if res := a.keymap.ActiveBindings(domain.Facts{MajorMode: "global"}); slices.ContainsFunc(res, func(b keymap.Binding) bool {
			return b.Mode == "global" && b.Action == "history.mark" && b.Key == k.Name
		}) {
			_, _ = a.history().Mark(map[string]any{"lastKey": k.Name}, "tui")
			return
		}
	}

	// 1. Live PTY passthrough mode (with universal ctrl+a leader mirroring outside keys!)
	if a.ui.inTerminal() {
		a.handleTerminalKey(k)
		return
	}

	// Track bracketed paste boundaries so pasted newlines never accidentally submit!
	if k.Name == "paste_start" {
		a.ui.beginBracketedPaste()
		a.closeInputPrefixPopup()
		return
	}
	if k.Name == "paste_end" {
		a.ui.endBracketedPaste()
		a.insertPasted()
		if a.ui.onPage(pageFeed) && a.ui.typing() {
			a.saveComposerDraft()
		}
		return
	}

	// Esc ALWAYS exits first-class mode:paste cleanly back to the prior mode.
	if k.Name == "esc" && a.ui.inPasteMode() {
		a.exitPasteModeWithFlush()
		return
	}

	if a.collectPasted(k) {
		return
	}

	// Universal ctrl+x insert/modal trigger sub-mode, Vim register prefix (`"` / insert `ctrl+r`),
	// and live `@ / $ #` prefix autocomplete popup controls.
	if !a.ui.isPasting() {
		if a.handleInputSubmodeKey(k) {
			return
		}
		if a.handleRegisterPrefixKey(k) {
			return
		}
	}
	if a.handleInputPrefixKey(k) {
		return
	}
	if a.leaveFilter(k) || a.stepKey(k) {
		return
	}

	if !a.over.dialogOpen() && a.modalKey(k.Name, "normal") {
		return
	}
	if a.dialogKeyFirst(k.Name) {
		return
	}
	switch a.ui.currentOverlay() {
	case overlayCopyMode:
		a.handleCopyModeKey(k)
		return
	case overlayAbout:
		a.handleAboutModalKey(k)
		return
	}

	mode := a.inputMode()
	if mode != "normal" {
		if k.Name == "esc" {
			cancel := mode == "picker" && (a.ui.currentVimCount() > 0 || a.keymap.Pending() != "" || (a.regs != nil && a.regs.hasPending()))
			a.resetPrefixes()
			if cancel {
				return
			}
		} else if a.ui.isPasting() {
			if a.resolvePasteAllowedKey(k) {
				return
			}
			if mode == "picker" && a.ui.isPasteManual() && !a.ui.isPasteBracketed() && a.resolveKey(k) {
				return
			}
		} else if a.resolveKey(k) {
			return
		}
		k = keymap.Typed(k)
		if a.ui.isPasting() && k.Name == "tab" && k.Rune == 0 {
			k.Rune = '\t'
		}
		if a.replyFocused() {
			a.replyKey(k)
			if !a.ui.isPasting() && k.Rune != 0 {
				a.syncInputPrefixPopup()
			}
			return
		}
		if mode == "insert" && k.Rune != 0 {
			if buf := a.inputBuffer(); buf != nil {
				// Only pass literal text. A disabled binding must stay disabled.
				if searchbox.TypeRune(buf, k.Rune) {
					a.ui.afterInput(buf)
				}
			} else {
				a.pageType(k.Rune)
			}
			if !a.ui.isPasting() {
				a.syncInputPrefixPopup()
			}
			return
		}
		if mode == domain.PasteModeID {
			return
		}
	}
	// 2. Overlay input mode
	if a.ui.hasOverlay() {
		a.handleOverlayKey(k)
		return
	}

	// 3. Inline search filter mode (full GNU Readline editing)
	if a.ui.isSearchEditing() {
		switch k.Name {
		case "esc":
			a.ui.setSearchEditing(false)
			a.clearSearch()
		case "enter": // typed, it has left the search already
			if a.ui.isPasting() {
				a.pasteSearch(" ")
			}
		}
		return
	}

	// 4. Inline text editing inside a hosted page
	if mode == "insert" && a.pageEditing() {
		a.pageKey(k.Name, mode)
		return
	}
	// 6. Normal mode Vim motions + data-driven keymap resolver
	a.handleNormalKey(k)
}

func (a *App) handleTerminalKey(k keymap.Key) {
	pane, found := a.resolveAttachedPane(a.ui.attachedPane())
	if !found || pane.Status == "exited" {
		a.detachLivePane()
		a.reconcileExitedPanes()
		return
	}

	leader := a.ui.muxLeader()
	if a.ui.isLeaderPending() {
		a.ui.setLeaderPending(false)
		if k.Name == leader {
			a.typeIntoPane(pane.ID, muxLeaderLiteralBytes(leader))
			return
		}
		if b, ok := a.matchLiveLeaderBinding(leader, k.Name); ok {
			a.runLivePaneAction(pane, leader, b)
			return
		}
		if k.Name == "esc" {
			a.detachLivePane()
			a.resetPrefixes()
			a.ui.setStatus("Detached from "+pane.Title, false)
			return
		}
		// Universal leader fallthrough: evaluate key as if in outside normal mode!
		a.detachLivePane()
		a.handleNormalKey(k)
		return
	}

	if k.Name == leader {
		a.ui.setLeaderPending(true)
		return
	}
	if b, ok := a.matchDirectLiveBinding(k.Name); ok {
		a.runLivePaneAction(pane, leader, b)
		return
	}
	if k.Name == "esc" && strings.TrimSpace(pane.Harness) != "" && !domain.IsShellHarness(pane.Harness) && a.ui.settingBool("terminal.guard_agent_escape", true) {
		a.askAgentEscape(pane)
		return
	}
	a.forwardTerminalKey(pane, k)
}

func (a *App) forwardTerminalKey(pane mux.PaneInfo, k keymap.Key) {
	if k.Name == "paste_start" {
		a.paste.begin(pane.ID)
	}
	a.typeIntoPane(pane.ID, k.Raw)
	a.trackLiveTerminalTurnInput(pane, k)
}

// Pause passthrough so the shared picker owns every key, including another
// Escape. Resume only the original pane, even if the selection has changed.
func (a *App) askAgentEscape(target mux.PaneInfo) {
	const name = "escape_to_running_agent"
	ref := domain.Ref{Kind: "picker", ID: "picker." + name}
	rec, _ := a.lib.storedRecord(ref)
	choice := func(id string) picker.Item {
		return picker.Item{ID: id, Label: cmp.Or(rec.StringProp(id+"Label"), domain.HumanName(id)), Detail: rec.StringProp(id + "Detail")}
	}
	ask := picker.Ask{
		PickerID: ref.ID, StartMode: rec.StringProp("startMode"),
		Title:  cmp.Or(rec.StringProp("title"), domain.HumanName(name)),
		Notice: rec.StringProp("description"),
		Items:  []picker.Item{choice("ok"), choice("detach"), choice("interruptAgent")},
	}
	ask.Insert = a.startsInFilter(ref.ID, false, len(ask.Items))
	under := a.ui.currentOverlay()
	a.detachLivePane()
	a.resetPrefixes()
	a.openDialog(overlayPicker, picker.Spec(ask), func(answer any) {
		picked, chosen := answer.(picker.Picked)
		if _, closed := answer.(picker.Closed); !chosen && !closed {
			return
		}
		a.closeModal()
		a.ui.setOverlay(under)
		if picked.Item.ID == "detach" {
			return
		}
		pane, ok := a.livePane(target.ID)
		if !ok || pane.Status == "exited" || !pane.StartedAt.Equal(target.StartedAt) {
			a.reconcileExitedPanes()
			return
		}
		a.ui.attachTerminal(target.ID)
		a.markLivePaneRead(target.ID)
		if picked.Item.ID == "interruptAgent" {
			a.forwardTerminalKey(pane, keymap.Key{Name: "esc", Raw: []byte{0x1b}})
		}
	})
}

// typeIntoPane sends keys, as Mabuchii's own terminal gave them, to the program in a pane.
func (a *App) typeIntoPane(paneID string, raw []byte) {
	send := mux.SendPlainKeys
	if a.ui.settingBool(domain.ProgramKeysSetting, true) {
		send = mux.SendKeys
	}
	a.sendPaneInput(paneID, raw, send)
}

func (a *App) sendPaneInput(paneID string, raw []byte, send func(mux.Backend, string, []byte) error) {
	err := a.input.Send(a.mux, paneID, raw, send, func(err error) {
		a.inputFailure.Store(&err)
		a.markDirty()
	})
	if err != nil {
		a.ui.setStatus(err.Error(), true)
	}
}

func (a *App) runLivePaneAction(pane mux.PaneInfo, leader string, b keymap.Binding) {
	switch b.Action {
	case "pane.detach":
		a.detachLivePane()
		a.resetPrefixes()
		a.ui.setStatus("Detached from "+pane.Title, false)
	case "pane.zoom":
		// Live pane zoom/unzoom toggle stays attached in live terminal mode!
		if a.ui.showsOverlay(overlayCard) {
			a.tellModal(overlayCard, feed.Zoom())
			a.ui.setStatus(fmt.Sprintf("Live modal zoom=%v (%s z toggle · %s d detach)", a.cardModalZoomed(), leader, leader), false)
		} else if a.ui.onPage(pageByPane) {
			a.tell(pageByPane, bypane.Zoom())
			f, _ := a.factsOf(pageByPane)
			a.ui.setStatus(fmt.Sprintf("Panes terminal zoom=%v (%s z toggle · %s d detach)", f.Extra["drawerZoom"] == "true", leader, leader), false)
		} else {
			a.ui.setStatus(fmt.Sprintf("Live pane zoom=%v (%s z toggle · %s d detach)", a.toggleAgentsZoom(), leader, leader), false)
		}
	case "pane.copy_mode":
		// Enter tmux/Vim terminal copy mode from live PTY (returns to live PTY on exit).
		a.openCopyMode(pane.ID, true, a.ui.showsOverlay(overlayCard))
	default:
		a.detachLivePane()
		a.resetPrefixes()
		a.executeBoundAction(b.Action, promptbank.LivePaneArgs(b.Action, b.Args, pane.ID))
	}
}

func (a *App) liveTerminalFacts() domain.Facts {
	facts := a.baseFacts()
	facts.MajorMode = "terminal"
	facts.LiveAttach = true
	facts.MinorModes = a.ui.minorModesForFacts(facts)
	return facts
}

func (a *App) matchLiveLeaderBinding(leader, keyName string) (keymap.Binding, bool) {
	if keyName == "" {
		return keymap.Binding{}, false
	}
	want := leader + " " + keyName
	facts := a.liveTerminalFacts()
	for _, b := range a.keymap.ActiveBindings(facts) {
		if b.Mode == "minor.pane.live" && b.Key == want {
			return b, true
		}
	}
	return keymap.Binding{}, false
}

// matchDirectLiveBinding checks whether keyName matches any enabled single-key
// (non-chord) binding in `minor.pane.live` (e.g., default `f14` or custom `f16`
// for `pane.detach`, or any custom single-key live binding).
func (a *App) matchDirectLiveBinding(keyName string) (keymap.Binding, bool) {
	if keyName == "" || strings.Contains(keyName, " ") {
		return keymap.Binding{}, false
	}
	facts := a.liveTerminalFacts()
	for _, b := range a.keymap.ActiveBindings(facts) {
		if b.Mode == "minor.pane.live" && !strings.Contains(b.Key, " ") && b.Key == keyName {
			return b, true
		}
	}
	return keymap.Binding{}, false
}

func (a *App) tryFocusedDotMinorKey(keyName string) bool {
	if !a.dots.HasFocus() || keyName == "" || keyName == "esc" || keyName == "enter" || keyName == "." || keyName == "," {
		return false
	}
	dotRec, ok := a.dotActionTarget()
	if !ok || dotRec.Kind == "" {
		return false
	}
	facts := a.baseFacts()
	facts.FocusedKind = dotRec.Kind
	facts.FocusedID = dotRec.ID
	facts.HasFocus = true
	facts.FocusedProps = nonEmptyProps(dotRec, true)
	facts.FocusedPropTypes = a.ui.nonEmptyPropTypes(dotRec, true)
	facts.Extra = a.ui.withPlace(maps.Clone(facts.Extra), dotRec, nil)
	facts.MinorModes = a.ui.minorModesForFacts(facts)
	for _, b := range a.keymap.ActiveBindings(facts) {
		if !strings.HasPrefix(b.Mode, "minor.") || b.Mode == "minor.pane.live" || keymap.IsPageMinorMode(b.Mode) {
			continue
		}
		if b.Key == keyName {
			a.ui.takeVimCount(0)
			a.executeActionForTarget(b.Action, b.Args, dotRec, true)
			return true
		}
	}
	return false
}

// trackLiveTerminalTurnInput mirrors submitted prompts/commands typed directly
// inside a live PTY into Feed turn records so Feed stays live even when the user
// interacts directly with the terminal instead of the Feed composer.
func (a *App) trackLiveTerminalTurnInput(pane mux.PaneInfo, k keymap.Key) {
	if a.store == nil || pane.ID == "" {
		return
	}
	// Discard any buffered keystrokes when the PTY entered or exited an alternate screen
	// (such as leaving vim via ZZ/:wq) or while a child foreground program owns the terminal.
	a.typed.syncAlt(pane.ID, pane.AltEpoch)
	if pane.ChildFront || pane.Shell == mux.ShellProgram {
		a.typed.clear(pane.ID)
		return
	}
	switch k.Name {
	case "enter":
		a.markLivePaneRead(pane.ID)
		submitted := a.typed.take(pane.ID)
		if len([]rune(submitted)) < 2 {
			return
		}
		harness := cmp.Or(pane.Harness, "shell")
		props := map[string]any{
			"title":       truncateTitle(submitted, 64),
			"prompt":      submitted,
			"status":      "working",
			"harness":     harness,
			"paneId":      pane.ID,
			"initiatedBy": domain.TurnInitiatedByOwner,
			"unread":      !domain.IsShellHarness(harness) && !a.livePaneAutoReadOn(),
		}
		if pane.TaskID != "" {
			props["taskId"] = pane.TaskID
		}
		if tr, err := a.store.Create(context.Background(), "turn", "", props); err == nil {
			a.tell(pageFeed, feed.ResetPaneTurn(pane.ID))
			if a.ui.showsOverlay(overlayCard) {
				a.tellModal(overlayCard, feed.UpdateModalTurn(tr.ID))
			}
		}
		return
	case "backspace":
		a.typed.rubOut(pane.ID)
		return
	case "ctrl+u", "ctrl+c", "esc", "ctrl+g", "ctrl+x", "ctrl+e", "ctrl+r":
		a.typed.clear(pane.ID)
		return
	case "ctrl+w":
		a.typed.rubOutWord(pane.ID)
		return
	}
	typed := k.Rune
	if k.NewLine() {
		typed = '\n'
	} else if strings.HasPrefix(k.Name, "ctrl+") || strings.HasPrefix(k.Name, "alt+") {
		typed = 0
	}
	if typed != 0 {
		a.typed.add(pane.ID, typed)
		return
	}
	if len(k.Raw) > 0 && k.Raw[0] >= 0x20 && !strings.ContainsRune(string(k.Raw), '\x1b') {
		for _, r := range string(k.Raw) {
			if r >= 0x20 && r != 0x7f {
				a.typed.add(pane.ID, r)
			}
		}
	}
}

func (a *App) handleNormalKey(k keymap.Key) {
	if a.sideTabsFocused() {
		a.sideTabsKey(k)
		return
	}
	// User-defined custom bindings always outrank page-local keys and hardcoded defaults.
	if k.Name != "esc" && !a.ui.isWinPrefixPending() && a.keymap.HasCustomMatch(k.Name, a.currentFacts()) {
		a.resolveKey(k)
		return
	}
	if a.pressPage(k) {
		return
	}
	if !a.ui.isWinPrefixPending() && a.keymap.Pending() == "" && a.hosted.keysFirst(a.ui.currentPage()) && a.pageKey(k.Name, "normal") {
		return
	}
	// Esc clears any in-progress count, window prefix, or chord prefix first;
	// if none were pending, it clears an active page-local `/` search filter.
	if k.Name == "esc" {
		hadPrefix := a.ui.currentVimCount() > 0 || a.ui.isWinPrefixPending() || a.keymap.Pending() != ""
		a.resetPrefixes()
		if !hadPrefix && a.dots.HasFocus() {
			a.dots.ClearFocus()
			a.ui.setStatus("Cleared dot focus", false)
			return
		}
		if !hadPrefix && a.searchBox().Text != "" {
			a.clearSearch()
			a.ui.setStatus("Cleared filter", false)
		} else if f, _ := a.hostedFacts(); !hadPrefix && (f.Extra["hubFocus"] == "true" || f.Extra["dockFocus"] == "true" || f.Extra["drawer"] == "open" || f.Extra["nestedNav"] == "true") {
			a.tellShown(page.Command{Name: "esc"})
		}
		return
	}

	// Vim window switching: ctrl+w w / ctrl+w h/j/k/l cycles Main <-> Split / Dock / Sidebars.
	if a.ui.isWinPrefixPending() {
		a.ui.setWinPrefix(false)
		switch k.Name {
		case "w", "ctrl+w":
			if a.ui.onPage(pageTasks) {
				f, _ := a.hostedFacts()
				if f.Extra["dockFocus"] == "true" {
					a.tellShown(page.Window{Step: -1, Vertical: true})
					return
				}
				if f.Extra["hubFocus"] != "true" && f.Extra["split"] == "true" {
					a.tellShown(page.Window{Step: 1})
					return
				}
				a.tellShown(page.Window{Step: -1})
			}
			if a.ui.onPage(pageAgents) {
				side := agents.Terminals()
				if a.agentTerminalsFocused() {
					side = agents.Sidebar()
				}
				a.tell(pageAgents, side)
			}
			a.ui.setStatus(a.ui.focusPaneLabel(), false)
			return
		case "h", "left":
			a.windowLeft()
			return
		case "l", "right":
			a.tellShown(page.Window{Step: 1})
			return
		case "j", "down":
			a.tellShown(page.Window{Step: 1, Vertical: true})
			return
		case "k", "up":
			a.tellShown(page.Window{Step: -1, Vertical: true})
			return
		}
		return
	}
	if k.Name == "ctrl+w" {
		a.ui.setVimCount(0)
		a.ui.setWinPrefix(true)
		return
	}
	// The end of a chord goes to the dot and the page first, as a single key does.
	if chord := a.keymap.Pending() + " " + k.Name; a.keymap.Pending() != "" && (a.tryFocusedDotMinorKey(chord) || a.pageKey(chord, "normal")) {
		a.keymap.Reset()
		return
	}
	if k.Name == "backtab" && a.ui.onPage(pageTasks) && a.tasksFacts().Extra["hubFocus"] != "true" && a.tasksFacts().Extra["dockFocus"] != "true" && a.pageKey(k.Name, "normal") {
		return
	}

	if a.keymap.Pending() == "" {
		if a.dots.HasFocus() {
			if k.Name == "enter" {
				a.resolveKey(k)
				return
			}
			if a.tryFocusedDotMinorKey(k.Name) {
				return
			}
		}

		if a.pageKey(k.Name, "normal") {
			return
		}

		switch k.Name {
		case "w":
			if a.pageBinds(k.Name) {
				break // minor.page.<id> has it, so the keymap runs it
			}
			a.moveCursor(a.ui.takeVimCount(1) * 3)
			return
		case "b":
			if a.pageBinds(k.Name) {
				break // minor.page.<id> has it, so the keymap runs it
			}
			a.moveCursor(-a.ui.takeVimCount(1) * 3)
			return
		case "tab":
			if a.pageBinds(k.Name) {
				break // minor.page.<id> has it, so the keymap runs it
			}
			a.ui.setVimCount(0)
			if a.ui.onPage(pageAgents) {
				a.moveCursor(1)
			}
			return
		case "backspace", "ctrl+o", "alt+o", "ctrl+shift+o":
			a.ui.setVimCount(0)
			if k.Name != "backspace" {
				a.navBack()
				return
			}
		case "ctrl+i", "alt+i", "ctrl+shift+i":
			a.ui.setVimCount(0)
			a.navForward()
			return
		case "enter":
			a.ui.setVimCount(0)
		}
	}

	a.resolveKey(k)
}

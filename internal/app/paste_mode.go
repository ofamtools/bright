package app

import (
	"cmp"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

func (u *uiState) pasteModeEnabled() bool {
	return u.settingBool(domain.PasteModeSetting, true)
}

// isPasting reports whether pasted text routing is active (either via bracketed
// paste_start..paste_end or via manual mode:paste when ui.paste_mode is enabled).
func (u *uiState) isPasting() bool {
	return u.pasteBracketed || (u.pasteManual && u.pasteModeEnabled())
}

// inPasteMode reports whether first-class visible mode:paste is currently active.
// Returns false when ui.paste_mode is opted out.
func (u *uiState) inPasteMode() bool {
	return u.pasteModeEnabled() && (u.pasteBracketed || u.pasteManual)
}

func (u *uiState) isPasteManual() bool {
	return u.pasteModeEnabled() && u.pasteManual
}

func (u *uiState) isPasteBracketed() bool {
	return u.pasteBracketed
}

func (u *uiState) pastePrior() string {
	return cmp.Or(u.pastePriorMode, "normal")
}

func (u *uiState) pasteBadgeText() string {
	if !u.inPasteMode() {
		return ""
	}
	if u.pasteManual {
		return "PASTE (manual)"
	}
	return "PASTE"
}

func (u *uiState) beginBracketedPaste() {
	u.pasteBracketed = true
	u.pastingAt = time.Now()
	if u.pasteModeEnabled() && u.majorMode != "terminal" {
		if u.majorMode != domain.PasteModeID {
			u.pastePriorMode = u.majorMode
		}
		u.majorMode = domain.PasteModeID
	}
}

func (u *uiState) endBracketedPaste() {
	u.pasteBracketed = false
	u.pastingAt = time.Time{}
	if !u.pasteManual || !u.pasteModeEnabled() {
		if u.majorMode == domain.PasteModeID {
			u.majorMode = u.pastePrior()
		}
		if !u.pasteManual {
			u.pastePriorMode = ""
		}
	}
}

func (u *uiState) enterManualPasteMode() bool {
	if !u.pasteModeEnabled() {
		return false
	}
	if u.majorMode != "terminal" {
		if u.majorMode != domain.PasteModeID {
			u.pastePriorMode = u.majorMode
		}
		u.majorMode = domain.PasteModeID
	}
	u.pasteManual = true
	return true
}

func (u *uiState) exitPasteMode() {
	u.pasteBracketed = false
	u.pasteManual = false
	u.pastingAt = time.Time{}
	if u.majorMode == domain.PasteModeID {
		u.majorMode = u.pastePrior()
	}
	u.pastePriorMode = ""
}

// expireStalePaste clears a stuck bracketed paste after maxAge. Manual paste mode
// is never expired by this timeout.
func (u *uiState) expireStalePaste(now time.Time, maxAge time.Duration) {
	if u.pasteBracketed && maxAge > 0 && !u.pastingAt.IsZero() && now.Sub(u.pastingAt) > maxAge {
		u.endBracketedPaste()
	}
}

func (a *App) exitPasteModeWithFlush() {
	wasManual := a.ui.isPasteManual()
	a.closeInputPrefixPopup()
	if wasManual {
		a.insertPasted()
	} else {
		_ = a.keysOf.takePaste()
	}
	a.ui.exitPasteMode()
	a.resetPrefixes()
	a.ui.setStatus("Exited PASTE mode", false)
}

func (a *App) togglePasteModeAction(args map[string]any) dispatch.Result {
	if !a.ui.pasteModeEnabled() {
		return dispatch.Result{Message: "Paste mode is disabled (enable setting ui.paste_mode)"}
	}
	want := !a.ui.inPasteMode()
	if raw, has := args["enabled"]; has && raw != nil {
		want = domain.Truthy(raw)
	}
	if want {
		a.ui.enterManualPasteMode()
		a.closeInputPrefixPopup()
		return dispatch.Result{Message: "PASTE mode on"}
	}
	a.insertPasted()
	a.ui.exitPasteMode()
	a.resetPrefixes()
	return dispatch.Result{Message: "PASTE mode off"}
}

// resolvePasteAllowedKey resolves only keys explicitly permitted during paste mode:
// bindings defined on mode:paste or ui.paste_mode.toggle, plus basic Readline
// editing keys while in manual paste mode (never during a bracketed paste burst).
func (a *App) resolvePasteAllowedKey(k keymap.Key) bool {
	if k.Name == "" || k.Rune != 0 {
		return false
	}
	facts := a.currentFacts()
	pasteFacts := facts
	pasteFacts.MajorMode = domain.PasteModeID
	for _, b := range a.keymap.ActiveBindings(pasteFacts) {
		if b.Key == k.Name && b.Mode == domain.PasteModeID {
			a.executeBoundAction(b.Action, b.Args)
			return true
		}
	}
	for _, b := range a.keymap.ActiveBindings(facts) {
		if b.Key != k.Name {
			continue
		}
		if b.Mode == domain.PasteModeID || b.Action == "ui.paste_mode.toggle" {
			a.executeBoundAction(b.Action, b.Args)
			return true
		}
		if a.ui.isPasteManual() && !a.ui.isPasteBracketed() && b.Action == "ui.readline" {
			switch op, _ := b.Args["operation"].(string); op {
			case "backspace", "delete", "left", "right", "start", "end", "newline":
				a.executeBoundAction(b.Action, b.Args)
				return true
			}
		}
	}
	return false
}

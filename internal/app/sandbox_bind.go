package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/sandbox"
	"ofam.dev/mabuchii/internal/render"
)

const (
	pageSandbox             pageID = "sandbox"
	sandboxStartViewSetting        = "ui.sandbox_start_view"
)

func (a *App) sandboxStartView() string {
	return cmp.Or(strings.ToLower(strings.TrimSpace(a.ui.settingValue(sandboxStartViewSetting, "keyboxes"))), "keyboxes")
}

func (a *App) sandboxOpenStatus(startView string) string {
	switch startView {
	case "capture":
		return "Page -> Binding Sandbox (" + page.JoinHints("press ANY key", page.HintWith(" / ", "browse", "esc esc", defaultLiveEscapeKey)) + ")"
	case "actions":
		return "Page -> Action View"
	case "base":
		return "Page -> Base Bindings (0 Minor)"
	case "minor":
		return "Page -> Minor Modes & Overlaps"
	default:
		return "Page -> Key Boxes"
	}
}

// openSandboxPage switches to the Binding Sandbox page on its configured start view
// (Key Boxes card grid by default; opt-out via ui.sandbox_start_view).
func (a *App) openSandboxPage() {
	startView := a.sandboxStartView()
	a.switchPage(pageSandbox)
	a.tell(pageSandbox, sandbox.OpenView(startView))
}

// handleSandboxKey intercepts raw terminal key & mouse events while the Binding
// Sandbox is active in Capture mode so ANY key (including F14, insert,
// ctrl+shift+o, alt+enter, esc, ctrl+a, unknown csi:..., etc.) is inspected and
// recorded without running outside shortcuts.
func (a *App) handleSandboxKey(k keymap.Key) bool {
	if !a.ui.onPage(pageSandbox) || a.ui.hasOverlay() || a.ui.isSearchEditing() || a.replyFocused() {
		return false
	}
	f, ok := a.factsOf(pageSandbox)
	if !ok || f.Extra["capturing"] != "true" {
		return false
	}
	// Ignore terminal framing & mouse release/motion noise so clicks stay visible.
	switch k.Name {
	case "paste_start", "paste_end", "focus_in", "focus_out":
		return true
	}
	if k.IsMouse() && k.Mouse.Kind == keymap.MouseRelease {
		return true
	}
	if a.clicksSandboxTab(k) {
		return false
	}
	a.tell(pageSandbox, sandbox.RecordKey(sandboxKeyEvent(k)))
	return true
}

// clicksSandboxTab reports a left click on one of the view tabs. It works in Capture mode
// too; every other click there is recorded.
func (a *App) clicksSandboxTab(k keymap.Key) bool {
	if !k.IsMouse() || k.Mouse.Kind != keymap.MousePress || k.Mouse.Button != 0 {
		return false
	}
	return slices.ContainsFunc(a.screen.HitsAt(k.Mouse.X, k.Mouse.Y), func(z render.HitZone) bool {
		return z.Scope == "page" && z.Kind == "sandbox_tab"
	})
}

// handleSandboxAction dispatches Binding Sandbox UI actions (`ui.sandbox.open`
// and `ui.sandbox.bind`).
func (a *App) handleSandboxAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	switch actionID {
	case "ui.sandbox.open":
		startView := a.sandboxStartView()
		a.openSandboxPage()
		return dispatch.Result{Message: a.sandboxOpenStatus(startView)}, true, nil
	case sandbox.BindAction:
		key := strings.TrimSpace(domain.FormatValue(args["key"]))
		mode := strings.TrimSpace(domain.FormatValue(args["mode"]))
		action := strings.TrimSpace(domain.FormatValue(args["action"]))
		if key != "" && mode != "" && action != "" {
			rec, warnings, err := a.upsertSandboxBinding(key, mode, action)
			if err != nil {
				return dispatch.Result{}, true, err
			}
			return dispatch.Result{
				Message:  fmt.Sprintf("Bound %s in %s -> %s", key, mode, action),
				Data:     rec,
				Warnings: warnings,
			}, true, nil
		}
		if key == "" && action != "" {
			chosenMode := cmp.Or(mode, "normal")
			a.openInputDialog(
				fmt.Sprintf("Bind %s (%s)", action, chosenMode),
				page.JoinHints(
					"Type key or chord (e.g. "+page.JoinKeys(", ", page.WinKey("s"), a.pageKeyBadge(pageSandbox), defaultAltExampleKey)+")",
					page.Hint("saves", "enter"),
				),
				"",
				func(val string) {
					if k := strings.TrimSpace(val); k != "" {
						_, _, _ = a.upsertSandboxBinding(k, chosenMode, action)
					}
				},
			)
			return dispatch.Result{Message: "Enter key to bind " + action}, true, nil
		}
		if key != "" && mode != "" && action == "" {
			a.openSandboxActionPicker(key, mode)
			return dispatch.Result{Message: "Select action for " + key + " in " + mode}, true, nil
		}
		a.openSandboxBindFlow(key)
		return dispatch.Result{Message: "Select mode & action for " + key}, true, nil
	}
	return dispatch.Result{}, false, nil
}

// sandboxKeyEvent converts a decoded keymap.Key (including exact raw bytes and
// mouse metadata) into a sandbox.KeyEvent value object.
func sandboxKeyEvent(k keymap.Key) sandbox.KeyEvent {
	ev := sandbox.KeyEvent{
		Name:    k.Name,
		Rune:    k.Rune,
		Raw:     append([]byte(nil), k.Raw...),
		IsMouse: k.IsMouse(),
	}
	if k.IsMouse() {
		ev.MouseKind = sandboxMouseKind(k.Mouse.Kind)
		ev.MouseBtn = k.Mouse.Button
		ev.MouseX = k.Mouse.X
		ev.MouseY = k.Mouse.Y
		ev.MouseShift = k.Mouse.Shift
		ev.MouseAlt = k.Mouse.Alt
		ev.MouseCtrl = k.Mouse.Ctrl
	}
	return ev
}

func sandboxMouseKind(k keymap.MouseKind) string {
	switch k {
	case keymap.MousePress:
		return "press"
	case keymap.MouseRelease:
		return "release"
	case keymap.MouseWheelUp:
		return "wheel_up"
	case keymap.MouseWheelDown:
		return "wheel_down"
	default:
		return ""
	}
}

func (a *App) termkeyWarningsFor(key string) []string {
	if !a.ui.settingBool(domain.BindingsTermkeyWarningsSetting, true) {
		return nil
	}
	if warn := keymap.TermKeyWarning(key, keymap.ReservedTermKeys()); warn != "" {
		return []string{warn}
	}
	return nil
}

func (a *App) termkeyHintFor(key string) string {
	if !a.ui.settingBool(domain.BindingsTermkeyWarningsSetting, true) {
		return ""
	}
	if res, ok := keymap.CheckTermKey(key, keymap.ReservedTermKeys()); ok {
		return " · ⚠ " + keymap.TermKeyReason(res)
	}
	return ""
}

// openSandboxBindFlow launches the 2-step Mode Picker -> Action Picker for a
// captured keypress from the Binding Sandbox history.
func (a *App) openSandboxBindFlow(capturedKey string) {
	key := strings.Join(strings.Fields(strings.TrimSpace(capturedKey)), " ")
	if key == "" {
		a.ui.setStatus("No captured key selected to bind", true)
		return
	}
	a.refreshCacheIfNeeded()
	modes := a.lib.loadSandboxModeRecords()
	items := sandboxModePickerItems(modes)
	a.openPicker(
		fmt.Sprintf("Bind %s (1/2) · Pick Mode", key),
		"Choose major or minor mode for this keybinding"+a.termkeyHintFor(key),
		items,
		func(it picker.Item) {
			a.openSandboxActionPicker(key, it.ID)
		},
	)
}

func (a *App) openSandboxActionPicker(capturedKey, chosenMode string) {
	var specs []catalog.ActionSpec
	if a.dispatcher != nil {
		specs = a.dispatcher.AllActionSpecs(context.Background())
	} else if a.catalog != nil {
		specs = a.catalog.All()
	}
	items := sandboxActionPickerItems(specs, chosenMode)
	a.openPicker(
		fmt.Sprintf("Bind %s in %s (2/2) · Pick Action", capturedKey, chosenMode),
		"Pick catalog action to bind (fuzzy search across all actions)"+a.termkeyHintFor(capturedKey),
		items,
		func(it picker.Item) {
			_, _, _ = a.upsertSandboxBinding(capturedKey, chosenMode, it.ID)
		},
	)
}

// upsertSandboxBinding creates or updates a first-class `binding` record in SQLite
// and immediately reloads the live keymap resolver.
func (a *App) upsertSandboxBinding(capturedKey, chosenMode, chosenAction string) (domain.Record, []string, error) {
	key := strings.Join(strings.Fields(strings.TrimSpace(capturedKey)), " ")
	mode := strings.TrimSpace(chosenMode)
	action := strings.TrimSpace(chosenAction)
	if key == "" {
		err := fmt.Errorf("binding key is required")
		a.ui.setStatus(err.Error(), true)
		return domain.Record{}, nil, err
	}
	if mode == "" {
		mode = "normal"
	}
	if action == "" {
		err := fmt.Errorf("binding action is required")
		a.ui.setStatus(err.Error(), true)
		return domain.Record{}, nil, err
	}

	label := action
	if a.catalog != nil {
		if sp, ok := a.catalog.Get(action); ok {
			label = cmp.Or(strings.TrimSpace(sp.ShortLabel), strings.TrimSpace(sp.Title), action)
		}
	}

	id := sandboxBindingID(mode, key)
	props := map[string]any{
		"key":      key,
		"mode":     mode,
		"action":   action,
		"label":    label,
		"enabled":  true,
		"builtin":  false,
		"priority": 100,
		"archived": false,
	}
	rec, err := a.store.Upsert(context.Background(), "binding", id, props)
	if err != nil {
		a.ui.setStatus("Bind failed: "+err.Error(), true)
		return domain.Record{}, nil, err
	}
	a.reloadCache()
	warnings := a.termkeyWarningsFor(key)
	status := fmt.Sprintf("Bound %s in %s -> %s", key, mode, action)
	if len(warnings) > 0 {
		status += " · " + warnings[0]
	}
	a.ui.setStatus(status, false)
	return rec, warnings, nil
}

func (l *library) loadSandboxModeRecords() []domain.Record {
	if l.store == nil {
		return nil
	}
	recs, _ := l.store.List(context.Background(), domain.Query{Kind: "mode", SortBy: "id"})
	return recs
}

func sandboxModePickerItems(modeRecords []domain.Record) []picker.Item {
	core := []struct {
		id, label, badge, detail, color string
	}{
		{"normal", "normal", "major", "Default Vim normal-mode navigation & commands", "cyan"},
		{"insert", "insert", "major", "Inline text editing & prompt input mode", "emerald"},
		{"terminal", "terminal", "major", "Attached live PTY terminal passthrough mode", "amber"},
		{"picker", "picker", "major", "Modal picker & dropdown navigation mode", "violet"},
		{"live", "live", "major", "Interactive stage keyboard passthrough on Prototypes page", "amber"},
		{"global", "global", "global", "Active across every major and minor mode", "blue"},
	}
	seen := map[string]bool{}
	items := make([]picker.Item, 0, len(core)+len(modeRecords))
	for _, m := range core {
		seen[m.id] = true
		items = append(items, picker.Item{
			ID:     m.id,
			Label:  m.label,
			Badge:  m.badge,
			Detail: m.detail,
			Color:  m.color,
		})
	}

	sorted := append([]domain.Record(nil), modeRecords...)
	slices.SortFunc(sorted, func(a, b domain.Record) int {
		aEn := !isExplicitlyDisabled(a)
		bEn := !isExplicitlyDisabled(b)
		if aEn != bEn {
			if aEn {
				return -1
			}
			return 1
		}
		if pa, pb := a.IntProp("priority"), b.IntProp("priority"); pa != pb {
			return cmp.Compare(pb, pa)
		}
		return cmp.Compare(a.ID, b.ID)
	})

	for _, rec := range sorted {
		if rec.ID == "" || seen[rec.ID] {
			continue
		}
		seen[rec.ID] = true
		badge := "minor"
		color := "amber"
		if isExplicitlyDisabled(rec) {
			badge = "OFF"
			color = "rose"
		} else if keymap.IsPageMinorMode(rec.ID) {
			badge = "page"
			color = "cyan"
		} else if !strings.HasPrefix(rec.ID, "minor.") {
			badge = "mode"
			color = "cyan"
		}
		detail := strings.TrimSpace(rec.StringProp("description"))
		if title := strings.TrimSpace(rec.Title()); title != "" && title != rec.ID {
			if detail != "" {
				detail = title + " · " + detail
			} else {
				detail = title
			}
		}
		items = append(items, picker.Item{
			ID:     rec.ID,
			Label:  rec.ID,
			Badge:  badge,
			Detail: truncateTitle(detail, 60),
			Color:  color,
		})
	}
	return items
}

func sandboxActionPickerItems(specs []catalog.ActionSpec, chosenMode string) []picker.Item {
	sorted := append([]catalog.ActionSpec(nil), specs...)
	slices.SortFunc(sorted, func(a, b catalog.ActionSpec) int {
		aMatch := a.Mode == chosenMode
		bMatch := b.Mode == chosenMode
		if aMatch != bMatch {
			if aMatch {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})

	items := make([]picker.Item, 0, len(sorted))
	for _, sp := range sorted {
		badge := cmp.Or(sp.Mode, sp.Noun, "action")
		if dk := strings.TrimSpace(sp.DefaultKey); dk != "" {
			badge = fmt.Sprintf("%s · %s", badge, dk)
		}
		col := "cyan"
		if sp.Mode == chosenMode {
			col = "emerald"
		} else if strings.HasPrefix(sp.Mode, "minor.") {
			col = "amber"
		}
		items = append(items, picker.Item{
			ID:     sp.ID,
			Label:  sp.ID,
			Badge:  badge,
			Detail: truncateTitle(cmp.Or(sp.Title, sp.Description), 60),
			Color:  col,
		})
	}
	return items
}

func isExplicitlyDisabled(rec domain.Record) bool {
	en, ok := rec.Props["enabled"].(bool)
	return ok && !en
}

// sandboxBindingID builds a deterministic, collision-free, human-readable ID for a
// sandbox-bound (mode, key) pair.
func sandboxBindingID(mode, key string) string {
	return "sandbox." + encodeBindingSlug(mode) + "." + encodeBindingSlug(key)
}

func encodeBindingSlug(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '-':
			b.WriteByte(ch)
		case ch >= 'A' && ch <= 'Z':
			b.WriteString("_u")
			b.WriteByte(ch + ('a' - 'A'))
		case ch == '+':
			b.WriteString("_p_")
		case ch == ':':
			b.WriteString("_c_")
		case ch == ' ':
			b.WriteString("_s_")
		case ch == '_':
			b.WriteString("__")
		default:
			fmt.Fprintf(&b, "_x%02x_", ch)
		}
	}
	if b.Len() == 0 {
		return "empty"
	}
	return b.String()
}

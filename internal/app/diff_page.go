package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/store"
	"bright/internal/vt"
)

const pageDiff pageID = "diff"

type diffPageState struct {
	changeSet   store.ChangeSet
	selectedIdx int
	returnPage  pageID
	returnRef   domain.Ref
}

var (
	diffStateMu sync.RWMutex
	diffStates  = map[*App]*diffPageState{}
)

func (a *App) diffState() *diffPageState {
	diffStateMu.RLock()
	st := diffStates[a]
	diffStateMu.RUnlock()
	if st != nil {
		return st
	}
	diffStateMu.Lock()
	defer diffStateMu.Unlock()
	if st = diffStates[a]; st == nil {
		st = &diffPageState{}
		diffStates[a] = st
	}
	return st
}

// openDiffPage navigates to the dedicated Change Set Diff Page for cs.
func (a *App) openDiffPage(cs store.ChangeSet) {
	a.pushNavHistory()
	st := a.diffState()
	st.returnPage = a.ui.page
	st.returnRef = a.ui.showRef
	st.changeSet = cs
	st.selectedIdx = 0
	a.ui.page = pageDiff
	if a.tasksModalOpen() {
		a.closeTasksModal()
	}
	a.setStatus(fmt.Sprintf("Diff #%d (%s) · %d change(s) · u undo field · e edit old value · U undo all · esc back", cs.Seq, cs.Ref, len(cs.Changes)), false)
}

func (a *App) diffFocusedRecord() (domain.Record, bool) {
	st := a.diffState()
	cs := st.changeSet
	if cs.Ref.IsZero() {
		return domain.Record{}, false
	}
	if rec, ok := a.ui.cache.dotRecords[cs.Ref]; ok {
		return rec, true
	}
	if cs.After.ID != "" {
		return cs.After, true
	}
	if cs.Before.ID != "" {
		return cs.Before, true
	}
	return domain.Record{}, false
}

// drawDiffPage renders the dedicated Change Set Diff Page with per-field before/after values
// and action hints for single-field undo, edit-old-and-apply, and full change set undo.
func (a *App) drawDiffPage(r render.Rect, pal render.Palette) {
	if r.W < 24 || r.H < 10 {
		return
	}
	st := a.diffState()
	cs := st.changeSet

	padX := r.X + 4
	contentW := r.W - 8
	if contentW > 104 {
		padX = r.X + (r.W-104)/2
		contentW = 104
	}
	y := r.Y + 1

	recTitle := a.diffRecordTitle(cs)
	crumb := fmt.Sprintf("← esc / backspace back  ·  show › %s › change set #%d", recTitle, cs.Seq)
	a.screen.DrawTruncated(padX, y, contentW, crumb, pal.Muted, pal.Bg, vt.AttrItalic)
	y++

	// Header: DIFF · Change Set #<seq> · <ref> (<record title>) · <timestamp> · <N> field change(s) [+ UNDONE]
	tsStr := formatHistoryTime(cs.Timestamp)
	head := fmt.Sprintf("DIFF · Change Set #%d · %s (%s) · %s · %d field change(s)",
		cs.Seq, cs.Ref.String(), recTitle, tsStr, len(cs.Changes))
	hx := a.screen.DrawTruncated(padX, y, max(12, contentW-12), head, pal.Text, pal.Bg, vt.AttrBold) + 1
	if cs.Undone {
		a.screen.DrawBadge(hx, y, padX+contentW, "UNDONE", pal.Bg, pal.Muted, true)
	}
	y++

	// Action hints in header
	hints := "u/enter undo field · e edit old value & apply · E edit all old values · U undo change set · esc back"
	a.screen.DrawTruncated(padX, y, contentW, hints, pal.Cyan, pal.Bg, 0)
	y++
	a.screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
	y++

	footerY := r.Y + r.H - 2
	if len(cs.Changes) == 0 {
		a.screen.DrawText(padX, y, contentW, "No property changes recorded in this change set.", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		curIdx := clampIdx(st.selectedIdx, len(cs.Changes))
		st.selectedIdx = curIdx

		const linesPerItem = 4
		availLines := max(linesPerItem, footerY-y)
		visItems := max(1, availLines/linesPerItem)
		start := 0
		if curIdx >= visItems {
			start = curIdx - visItems + 1
		}
		rendered := 0
		for i := start; i < len(cs.Changes); i++ {
			if y+3 > footerY {
				break
			}
			fc := cs.Changes[i]
			selected := !a.tasksModalOpen() && i == curIdx
			rowBG := pal.Bg
			if selected {
				rowBG = pal.FocusBg
			}

			// Line 1: Field name (bold) + change badge
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 3}, ' ', pal.Text, rowBG, 0)
			if selected {
				for dy := 0; dy < 3; dy++ {
					a.screen.SetCell(padX-1, y+dy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
				}
			}
			fx := a.screen.DrawTruncated(padX+1, y, max(12, contentW-16), fc.Field, pal.Text, rowBG, vt.AttrBold) + 2
			badgeText, badgeCol := "CHANGED", pal.Amber
			if fc.Added {
				badgeText, badgeCol = "ADDED", pal.Emerald
			} else if fc.Removed {
				badgeText, badgeCol = "REMOVED", pal.Rose
			}
			a.screen.DrawBadge(fx, y, padX+contentW, badgeText, pal.Bg, badgeCol, true)
			y++

			// Line 2: - old: <Before> in pal.Rose
			oldLine := "- old: " + formatDiffValue(fc.Before)
			a.screen.DrawTruncated(padX+2, y, contentW-3, oldLine, pal.Rose, rowBG, 0)
			y++

			// Line 3: + new: <After> in pal.Emerald
			newLine := "+ new: " + formatDiffValue(fc.After)
			a.screen.DrawTruncated(padX+2, y, contentW-3, newLine, pal.Emerald, rowBG, 0)
			y++

			// Spacer line
			if y < footerY {
				y++
			}
			rendered++
		}
		a.drawScrollBadge(padX+contentW, r.Y+1, start, rendered, len(cs.Changes), pal, pal.Bg)
	}

	// Footer with clear action hints
	if footerY > r.Y+3 {
		a.screen.DrawHLine(padX, footerY, contentW, pal.Border, pal.Bg)
		foot := "j/k select field · u/enter undo this field · e edit old & apply · E edit all old · U undo set · esc/backspace back"
		a.screen.DrawTruncated(padX, footerY+1, contentW, foot, pal.Muted, pal.Bg, 0)
	}
}

// handleDiffPageKey processes keyboard input when a.ui.page == pageDiff.
func (a *App) handleDiffPageKey(k keymap.Key) bool {
	if a.ui.page != pageDiff {
		return false
	}
	st := a.diffState()
	cs := st.changeSet
	n := len(cs.Changes)

	switch k.Name {
	case "j", "down":
		if n > 0 {
			st.selectedIdx = clampIdx(st.selectedIdx+1, n)
		}
		return true
	case "k", "up":
		if n > 0 {
			st.selectedIdx = clampIdx(st.selectedIdx-1, n)
		}
		return true
	case "g":
		st.selectedIdx = 0
		return true
	case "G":
		if n > 0 {
			st.selectedIdx = n - 1
		}
		return true
	case "u", "enter":
		if n == 0 {
			a.setStatus("No field changes to undo", true)
			return true
		}
		fc := cs.Changes[clampIdx(st.selectedIdx, n)]
		updated, err := a.store.UndoFieldChange(context.Background(), cs.Ref, cs.Seq, fc.Field)
		if err != nil {
			a.setStatus(err.Error(), true)
			return true
		}
		a.ui.cache.showLoaded = false
		a.refreshCacheIfNeeded()
		a.setStatus(fmt.Sprintf("Undid %s on %s -> %s", fc.Field, updated.Ref(), formatDiffValue(fc.Before)), false)
		return true
	case "U":
		updated, err := a.store.UndoChangeSet(context.Background(), cs.Ref, cs.Seq)
		if err != nil {
			a.setStatus(err.Error(), true)
			return true
		}
		a.ui.cache.showLoaded = false
		a.refreshCacheIfNeeded()
		target := cs.Ref.String()
		if updated.ID != "" {
			target = updated.Ref().String()
		}
		a.setStatus(fmt.Sprintf("Undid change set #%d (%d field(s)) on %s", cs.Seq, len(cs.Changes), target), false)
		return true
	case "e":
		if n == 0 {
			a.setStatus("No field changes to edit", true)
			return true
		}
		fc := cs.Changes[clampIdx(st.selectedIdx, n)]
		cur := a.currentRecordForDiff(cs)
		a.openEditFormFromChange(cur, map[string]any{fc.Field: fc.Before}, fc.Field)
		return true
	case "E":
		if n == 0 {
			a.setStatus("No field changes to edit", true)
			return true
		}
		cur := a.currentRecordForDiff(cs)
		oldValues := make(map[string]any, len(cs.Changes))
		for _, fc := range cs.Changes {
			oldValues[fc.Field] = fc.Before
		}
		focusField := cs.Changes[clampIdx(st.selectedIdx, n)].Field
		a.openEditFormFromChange(cur, oldValues, focusField)
		return true
	case "esc", "backspace", "ctrl+o":
		a.leaveDiffPage()
		return true
	}
	return false
}

func (a *App) leaveDiffPage() {
	st := a.diffState()
	cs := st.changeSet
	if a.navBack() {
		if a.ui.page == pageShow {
			a.ui.cache.showLoaded = false
			a.refreshShowGraph()
		}
		return
	}
	if st.returnPage != "" && st.returnPage != pageDiff {
		a.ui.page = st.returnPage
		if st.returnPage == pageShow && !st.returnRef.IsZero() {
			a.ui.showRef = st.returnRef
			a.ui.cache.showLoaded = false
			a.refreshShowGraph()
		}
		a.setStatus("Returned to "+string(a.ui.page), false)
		return
	}
	a.ui.page = pageShow
	if !cs.Ref.IsZero() {
		a.ui.showRef = cs.Ref
	}
	a.ui.cache.showLoaded = false
	a.refreshShowGraph()
	a.setStatus("Returned to show", false)
}

func (a *App) currentRecordForDiff(cs store.ChangeSet) domain.Record {
	if rec, err := a.store.Get(context.Background(), cs.Ref); err == nil {
		return rec
	}
	if cs.Before.ID != "" {
		return cs.Before.Clone()
	}
	if cs.After.ID != "" {
		return cs.After.Clone()
	}
	return domain.Record{Kind: cs.Ref.Kind, ID: cs.Ref.ID, Props: map[string]any{}}
}

// openEditFormFromChange clones current, overlays oldValues onto its Props so the Edit Form
// displays the exact old values that undo would revert to, opens the standard overlayForm
// focused on focusField, and on submit applies the tweaked values as a brand-new Patch change.
func (a *App) openEditFormFromChange(current domain.Record, oldValues map[string]any, focusField string) {
	preview := current.Clone()
	if preview.Props == nil {
		preview.Props = map[string]any{}
	}
	oldCopy := make(map[string]any, len(oldValues))
	for k, v := range oldValues {
		oldCopy[k] = v
		switch k {
		case "id":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				preview.ID = strings.TrimSpace(s)
			}
		case "kind":
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				preview.Kind = strings.TrimSpace(s)
			}
		default:
			preview.Props[k] = v
		}
	}

	var schema domain.NounSchema
	hasSchema := false
	for _, sc := range a.ui.cache.schemas {
		if sc.Kind == preview.Kind {
			schema = sc
			hasSchema = true
			break
		}
	}

	resolveSettingValueSpec := func(base domain.PropertySpec) domain.PropertySpec {
		if preview.Kind != "setting" || base.Name != "value" {
			return base
		}
		if vt := strings.TrimSpace(preview.StringProp("valueType")); vt != "" {
			base.Type = domain.PropertyType(vt)
		}
		if tk := strings.TrimSpace(preview.StringProp("targetKind")); tk != "" {
			base.TargetKind = tk
		}
		if opts := extractStringSlice(preview.Props["options"]); len(opts) > 0 {
			base.Options = opts
		}
		return base
	}

	fields := make([]formField, 0, len(schema.Properties)+len(preview.Props)+3)
	seen := map[string]bool{}

	if hasSchema {
		for _, ps := range schema.Properties {
			ps = resolveSettingValueSpec(ps)
			val, exists := preview.Props[ps.Name]
			if !exists {
				val, _ = preview.Prop(ps.Name)
			}
			if _, inOld := oldCopy[ps.Name]; !inOld && val == nil && ps.Default != nil {
				val = ps.Default
			}
			label := ps.Label
			if label == "" {
				label = ps.Name
			}
			fields = append(fields, formField{
				name:       ps.Name,
				label:      label,
				propType:   effectiveFieldType(ps, val),
				options:    ps.Options,
				targetKind: ps.TargetKind,
				value:      val,
			})
			seen[ps.Name] = true
		}
	}

	extraKeys := make([]string, 0, len(preview.Props))
	for k := range preview.Props {
		if !seen[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		val := preview.Props[k]
		ps := resolveSettingValueSpec(domain.PropertySpec{Name: k})
		fields = append(fields, formField{
			name:       k,
			label:      k,
			propType:   effectiveFieldType(ps, val),
			options:    ps.Options,
			targetKind: ps.TargetKind,
			value:      val,
		})
		seen[k] = true
	}

	for _, coreKey := range []string{"id", "kind"} {
		if !seen[coreKey] {
			val, _ := preview.Prop(coreKey)
			fields = append(fields, formField{
				name:     coreKey,
				label:    coreKey,
				propType: domain.PropString,
				value:    val,
			})
			seen[coreKey] = true
		}
	}

	focusIdx := 0
	if focusField != "" {
		for i, fld := range fields {
			if fld.name == focusField {
				focusIdx = i
				break
			}
		}
	}

	initialValues := make(map[string]any, len(fields))
	for _, fld := range fields {
		initialValues[fld.name] = fld.value
	}

	origRef := current.Ref()
	draft := &formDraft{
		required: map[string]bool{},
		depends:  map[string]string{},
		submit: func(values map[string]any) {
			patch := map[string]any{}
			for k, oldVal := range oldCopy {
				if val, ok := values[k]; ok {
					patch[k] = val
				} else if oldVal == nil {
					patch[k] = nil
				}
			}
			for k, v := range values {
				if _, inOld := oldCopy[k]; inOld {
					continue
				}
				if k == "id" && domain.FormatValue(v) == current.ID {
					continue
				}
				if k == "kind" && domain.FormatValue(v) == current.Kind {
					continue
				}
				if !diffValuesEqual(initialValues[k], v) {
					patch[k] = v
				}
			}
			if len(patch) == 0 {
				a.setStatus("No changes to apply", false)
				return
			}
			updated, err := a.store.Patch(context.Background(), origRef, patch)
			if err != nil && errors.Is(err, store.ErrNotFound) {
				merged := preview.Clone()
				for pk, pv := range patch {
					if pk == "id" || pk == "kind" {
						continue
					}
					if pv == nil {
						delete(merged.Props, pk)
					} else {
						merged.Props[pk] = pv
					}
				}
				updated, err = a.store.Create(context.Background(), origRef.Kind, origRef.ID, merged.Props)
			}
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			a.ui.cache.showLoaded = false
			a.refreshCacheIfNeeded()
			a.setStatus(fmt.Sprintf("Applied edited change to %s (%d field(s))", updated.Ref(), len(patch)), false)
		},
	}

	a.beginDraft("Edit & Apply · "+current.Title(), fields, draft)
	a.ui.form.rec = preview
	a.ui.form.fieldIdx = clampIdx(focusIdx, len(a.ui.form.fields))
}

func (a *App) diffRecordTitle(cs store.ChangeSet) string {
	if !cs.Ref.IsZero() {
		if lbl := a.labelForRef(cs.Ref); lbl != "" && lbl != cs.Ref.ID {
			return lbl
		}
	}
	if t := cs.After.Title(); t != "" {
		return t
	}
	if t := cs.Before.Title(); t != "" {
		return t
	}
	return cs.Ref.ID
}

func formatDiffValue(v any) string {
	if v == nil {
		return "(none)"
	}
	s := domain.FormatValue(v)
	if s == "" {
		return "(empty)"
	}
	return strings.ReplaceAll(s, "\n", " ↵ ")
}

func formatHistoryTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("15:04:05")
}

func diffValuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	ba, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	if errA == nil && errB == nil {
		return bytes.Equal(ba, bb)
	}
	return reflect.DeepEqual(a, b)
}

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

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/store"
)

// openDiffPage opens the Diff page for a change set.
func (a *App) openDiffPage(cs domain.ChangeSet) {
	a.pushNavHistory()
	a.ui.page = pageDiff
	if a.tasksModalOpen() {
		a.closeTasksModal()
	}
	a.tellShown(page.ShowChange{Change: cs})
}

// undoChange carries out a page's Undo.
func (a *App) undoChange(u page.Undo) page.Undone {
	var rec domain.Record
	var err error
	if u.All {
		rec, err = a.store.UndoChangeSet(context.Background(), u.Ref, u.Seq)
	} else {
		rec, err = a.store.UndoFieldChange(context.Background(), u.Ref, u.Seq, u.Field)
	}
	if err == nil {
		a.ui.cache.showLoaded = false
		a.refreshCacheIfNeeded()
	}
	return page.Undone{Undo: u, Record: rec, Err: err}
}

// goBack returns to the previous page in the history, or to the Show page of ref.
func (a *App) goBack(ref domain.Ref) {
	if a.navBack() {
		if a.ui.page == pageShow {
			a.ui.cache.showLoaded = false
			a.refreshShowGraph()
		}
		return
	}
	a.ui.page = pageShow
	if !ref.IsZero() {
		a.ui.showRef = ref
	}
	a.ui.cache.showLoaded = false
	a.refreshShowGraph()
	a.setStatus("Returned to show", false)
}

func (a *App) currentRecordForDiff(cs domain.ChangeSet) domain.Record {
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

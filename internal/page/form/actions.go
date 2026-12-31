package form

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/formnav"
)

// SameTitleWriteError is shown when an unforced :w runs on an edit form whose title did not change.
const SameTitleWriteError = "Title unchanged — change the title to save as new, or use :w! / Update to overwrite"

// UpdateRequested is emitted when an edit form asks to update an existing record in place.
type UpdateRequested struct {
	Record       domain.Record
	Values       map[string]any
	Changed      map[string]any
	NeedsConfirm bool
	Title        string
}

// SaveAsNewRequested is emitted when an edit form asks to save the current form values as a brand-new record.
type SaveAsNewRequested struct {
	Kind   string
	Values map[string]any
}

// IsEditing reports whether this form is editing an existing record.
func (p *Page) IsEditing() bool { return p.editing }

// FocusedAction returns the focused action button ID (from formnav) when focus is on the action bar.
func (p *Page) FocusedAction() (string, bool) {
	if p.nav == nil {
		return "", false
	}
	return p.nav.AtAction()
}

// Actions returns the current ordered action button IDs in the focus ring.
func (p *Page) Actions() []string {
	if p.nav == nil {
		return nil
	}
	return p.nav.Actions()
}

// ExMode reports whether the inline Vim :w / :w! command line is active.
func (p *Page) ExMode() bool { return p.exMode }

// ExText returns the current text typed in the inline Vim command line.
func (p *Page) ExText() string {
	if p.exBuf == nil {
		return ""
	}
	return p.exBuf.String()
}

func (p *Page) hasActions() bool {
	return !p.flip && (p.draft || p.editing)
}

// SaveState computes the current formnav.SaveState, including live edits in the active text buffer.
func (p *Page) SaveState() formnav.SaveState {
	if !p.editing {
		return formnav.SaveState{Editing: false}
	}
	titleChanged := false
	otherChanged := false
	editIdx := -1
	if p.editingText {
		editIdx = clamp(p.fieldIdx, len(p.fields))
	}
	for i, f := range p.fields {
		if f.IsAddRow {
			continue
		}
		curVal := f.Value
		if i == editIdx {
			curVal = p.editBuf.String()
		}
		if fieldValuesEqual(p.origValues[f.Name], curVal, f.Type) {
			continue
		}
		if f.Name == p.labelProp {
			titleChanged = true
		} else {
			otherChanged = true
		}
	}
	return formnav.SaveState{
		Editing:      true,
		TitleChanged: titleChanged,
		OtherChanged: otherChanged,
	}
}

func (p *Page) syncNav() {
	if p.nav == nil {
		p.nav = formnav.New(0, nil)
	}
	var actions []string
	if p.hasActions() {
		actions = p.SaveState().Actions()
	}
	p.nav.Sync(p.shown.Count(), actions)
}

func (p *Page) applyNavFocus(s page.Snapshot) {
	if p.nav == nil {
		return
	}
	if visIdx, ok := p.nav.AtField(); ok {
		p.fieldIdx = p.shown.Index(visIdx)
		p.settle(s)
	}
}

func (p *Page) focusFieldInNav(fieldIdx int) {
	if p.nav == nil {
		return
	}
	p.syncNav()
	if p.shown.Count() > 0 {
		p.nav.FocusField(p.shown.At(clamp(fieldIdx, len(p.fields))))
	}
}

func (p *Page) stepNav(delta int, s page.Snapshot) {
	p.syncNav()
	if delta >= 0 {
		p.nav.Next()
	} else {
		p.nav.Prev()
	}
	p.applyNavFocus(s)
}

func guardEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag(domain.FormSaveAsNewGuardSetting, true)
}

func (p *Page) commitActiveEditLocal() {
	if !p.editingText || len(p.fields) == 0 {
		p.editingText = false
		return
	}
	idx := clamp(p.fieldIdx, len(p.fields))
	fld := p.fields[idx]
	raw := p.editBuf.String()
	p.editingText = false
	if p.draft {
		p.setLocalValue(idx, raw)
		return
	}
	var val any = raw
	if fld.Type == domain.PropInt {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			val = n
		}
	}
	p.fields[idx].Value = val
	p.syncNav()
}

func (p *Page) collectValidatedValues() (all map[string]any, changed map[string]any, errEff []page.Effect) {
	all = map[string]any{}
	changed = map[string]any{}
	for i, field := range p.fields {
		if field.IsAddRow {
			continue
		}
		val := field.Value
		s := strings.TrimSpace(domain.FormatValue(val))
		if s == "" {
			if p.required[field.Name] {
				p.errMsg = field.Name + " is required"
				p.goTo(i)
				return nil, nil, []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
			}
			if val == nil && !p.editing {
				continue
			}
		} else if field.Type == domain.PropInt {
			n, err := strconv.Atoi(s)
			if err != nil {
				p.errMsg = field.Name + " must be an integer"
				p.goTo(i)
				return nil, nil, []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
			}
			val = n
		}
		all[field.Name] = val
		if p.editing && !fieldValuesEqual(p.origValues[field.Name], val, field.Type) {
			changed[field.Name] = val
		}
	}
	p.errMsg = ""
	return all, changed, nil
}

func (p *Page) currentTitle(values map[string]any) string {
	if v, ok := values[p.labelProp]; ok {
		if s := strings.TrimSpace(domain.FormatValue(v)); s != "" {
			return s
		}
	}
	return cmp.Or(strings.TrimSpace(domain.FormatValue(p.origValues[p.labelProp])), p.rec.Title())
}

func (p *Page) emitUpdate(needsConfirm bool) []page.Effect {
	all, changed, errEff := p.collectValidatedValues()
	if errEff != nil {
		return errEff
	}
	return []page.Effect{
		page.Status{Text: "", IsErr: false},
		page.Result{Value: UpdateRequested{
			Record:       p.rec.Clone(),
			Values:       all,
			Changed:      changed,
			NeedsConfirm: needsConfirm,
			Title:        p.currentTitle(all),
		}},
	}
}

func (p *Page) emitSaveAsNew() []page.Effect {
	all, _, errEff := p.collectValidatedValues()
	if errEff != nil {
		return errEff
	}
	return []page.Effect{
		page.Status{Text: "", IsErr: false},
		page.Result{Value: SaveAsNewRequested{
			Kind:   p.rec.Kind,
			Values: all,
		}},
	}
}

func (p *Page) activateAction(id string, s page.Snapshot) []page.Effect {
	p.commitActiveEditLocal()
	switch id {
	case formnav.ActionCancel:
		if p.draft {
			return []page.Effect{page.Close{}, page.Status{Text: "", IsErr: false}}
		}
		return []page.Effect{page.Close{}}
	case formnav.ActionCreate:
		return p.submitDraft()
	case formnav.ActionUpdate:
		dec := formnav.EvaluatePrimaryClick(p.SaveState(), guardEnabled(s))
		return p.emitUpdate(dec.NeedsConfirm)
	case formnav.ActionSaveAsNew:
		return p.emitSaveAsNew()
	}
	return nil
}

func (p *Page) submitForm(s page.Snapshot) []page.Effect {
	p.commitActiveEditLocal()
	p.syncNav()
	if actionID, ok := p.nav.AtAction(); ok {
		return p.activateAction(actionID, s)
	}
	if p.draft {
		return p.submitDraft()
	}
	if p.editing {
		dec := formnav.EvaluatePrimaryClick(p.SaveState(), guardEnabled(s))
		return p.emitUpdate(dec.NeedsConfirm)
	}
	return nil
}

func (p *Page) writeForm(force bool, s page.Snapshot) []page.Effect {
	p.commitActiveEditLocal()
	p.syncNav()
	dec := formnav.EvaluateWrite(p.SaveState(), force, guardEnabled(s))
	switch dec.Kind {
	case formnav.WriteCreate:
		return p.submitDraft()
	case formnav.WriteUpdate:
		return p.emitUpdate(false)
	case formnav.WriteSaveAsNew:
		return p.emitSaveAsNew()
	case formnav.WriteRejectSameTitle:
		p.errMsg = SameTitleWriteError
		return []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
	}
	return nil
}

func (p *Page) runExCommand(raw string, s page.Snapshot) []page.Effect {
	cmd := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), ":"))
	switch cmd {
	case "":
		return nil
	case "w", "write", "wq":
		return p.writeForm(false, s)
	case "w!", "write!", "wq!":
		return p.writeForm(true, s)
	case "q", "q!":
		return []page.Effect{page.Close{}}
	case "set paste":
		return []page.Effect{page.Bound{Action: "ui.paste_mode.toggle", Args: map[string]any{"enabled": true}}}
	case "set nopaste":
		return []page.Effect{page.Bound{Action: "ui.paste_mode.toggle", Args: map[string]any{"enabled": false}}}
	case "set paste!":
		return []page.Effect{page.Bound{Action: "ui.paste_mode.toggle"}}
	default:
		p.errMsg = "Unknown form command: :" + cmd
		return []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
	}
}

func actionButtonLabel(id string) string {
	switch id {
	case formnav.ActionCreate:
		return "[ Create ]"
	case formnav.ActionUpdate:
		return "[ Update ]"
	case formnav.ActionSaveAsNew:
		return "[ + Save as New ]"
	case formnav.ActionCancel:
		return "[ Cancel ]"
	default:
		return "[ " + id + " ]"
	}
}

func (p *Page) drawActions(at declarative.Place) {
	if !p.hasActions() || at.Rect.H < 1 {
		return
	}
	p.syncNav()
	actions := p.nav.Actions()
	if len(actions) == 0 {
		return
	}
	focusedID, hasFocus := p.nav.AtAction()
	sc, pal := at.Canvas.Screen, at.Canvas.Palette
	x, y, maxX := at.Rect.X, at.Rect.Y, at.Rect.X+at.Rect.W
	for i, id := range actions {
		if x >= maxX {
			break
		}
		label := actionButtonLabel(id)
		focused := hasFocus && focusedID == id
		fg, bg := pal.Text, pal.SurfaceHi
		bold := true
		if focused {
			fg, bg = pal.Bg, pal.Focus
		} else {
			switch id {
			case formnav.ActionCreate, formnav.ActionUpdate:
				fg = pal.Cyan
			case formnav.ActionSaveAsNew:
				fg = pal.Emerald
			case formnav.ActionCancel:
				fg, bold = pal.Muted, false
			}
		}
		nextX := sc.DrawBadge(x, y, maxX, label, fg, bg, bold)
		if nextX > x {
			clickableRect(at, render.Rect{X: x, Y: y, W: nextX - x, H: 1}, "action", id, i)
		}
		x = nextX + 2
	}
}

func snapshotFieldValues(fields []Field) map[string]any {
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if f.IsAddRow {
			continue
		}
		out[f.Name] = cloneFieldValue(f.Value)
	}
	return out
}

func cloneFieldValue(v any) any {
	switch x := v.(type) {
	case []string:
		return slices.Clone(x)
	case []any:
		cp := make([]any, len(x))
		for i := range x {
			cp[i] = cloneFieldValue(x[i])
		}
		return cp
	case map[string]any:
		cp := make(map[string]any, len(x))
		for k, val := range x {
			cp[k] = cloneFieldValue(val)
		}
		return cp
	default:
		return v
	}
}

func fieldValuesEqual(orig, cur any, typ domain.PropertyType) bool {
	switch typ {
	case domain.PropBool:
		return domain.Truthy(orig) == domain.Truthy(cur)
	case domain.PropInt:
		os := strings.TrimSpace(domain.FormatValue(orig))
		cs := strings.TrimSpace(domain.FormatValue(cur))
		if os == "" && cs == "" {
			return true
		}
		on, oerr := strconv.Atoi(os)
		cn, cerr := strconv.Atoi(cs)
		if oerr == nil && cerr == nil {
			return on == cn
		}
		return os == cs
	case domain.PropMultiEnum, domain.PropTags:
		return slices.Equal(domain.Strings(orig), domain.Strings(cur))
	case domain.PropJSON:
		return reflect.DeepEqual(orig, cur)
	}
	if _, ok := orig.(map[string]any); ok {
		return reflect.DeepEqual(orig, cur)
	}
	if _, ok := cur.(map[string]any); ok {
		return reflect.DeepEqual(orig, cur)
	}
	if _, ok := orig.([]any); ok {
		return reflect.DeepEqual(orig, cur)
	}
	if _, ok := cur.([]any); ok {
		return reflect.DeepEqual(orig, cur)
	}
	return domain.FormatValue(orig) == domain.FormatValue(cur)
}

// clonePropsMap creates a shallow copy of props without core system identity/timestamp keys for Save as New.
func SaveAsNewProps(values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	maps.Copy(out, values)
	delete(out, "id")
	delete(out, "kind")
	delete(out, "createdAt")
	delete(out, "updatedAt")
	return out
}

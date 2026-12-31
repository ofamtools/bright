// Package form is the schema-driven typed record form, draft form and nested dropdown modal.
package form

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/form/fieldrule"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/formnav"
)

// ExpandMode controls when a multi-line text field expands beyond 1 compact line.
const (
	ExpandInsert = "insert" // stay 1 line in normal mode (even focused); expand in insert mode (default)
	ExpandFocus  = "focus"  // stay 1 line when unfocused; expand when focused (normal or insert)
	ExpandAlways = "always" // expand whenever content spans multiple lines (still 1 line if single-line/empty)
)

// Field is one editable row of a form.
type Field struct {
	Name       string
	Label      string
	Type       domain.PropertyType
	Options    []string
	TargetKind string
	ListOf     string // what the entries of a list are, as in the schema
	Value      any
	IsAddRow   bool
	Preset     bool
	ExpandMode string // "insert" (default), "focus", or "always"
	Of         string // the noun whose properties the value describes, if it does

	// FieldVisibility says when the field is shown at first (see domain.PropertySpec).
	FieldVisibility []map[string]any
}

// Ask configures a live record form or a local draft form.
type Ask struct {
	Record             domain.Record
	Fields             []Field
	StartIdx           int
	Draft              bool
	LabelProp          string // schema label property name (defaults to "title")
	Required           map[string]bool
	Depends            map[string]string
	ExpandMode         string // default ExpandMode for text fields when Field.ExpandMode is empty
	Flip               bool   // the one field is drawn where it stands on a page, and closes when it is saved
	Notice, NoticeTone string
}

// Results emitted by Page via page.Result.
type (
	CommitField struct {
		Index int
		Name  string
		Value any
	}
	Submitted struct {
		Values map[string]any
	}
	OpenDropdown struct {
		FieldIdx int
		Field    Field
		Multi    bool
	}
	PickField struct {
		FieldIdx     int
		Field        Field
		DependsField string
		Required     bool
	}
	EditEntries struct {
		FieldIdx int
		Field    Field
	}
	CustomProperty struct{}
	// PickPlace asks for the file picker: the field holds a file or a folder.
	PickPlace struct {
		FieldIdx int
		Field    Field
	}
)

// Typed commands delivered to Page via page.Update.
type (
	FormSet struct {
		Index int
		Value any
	}
	FormErr struct {
		Msg string
	}
)

// SetField updates a field's value (index < 0 targets the focused field) and clears
// dependent reference fields when a draft form's kind changes.
func SetField(index int, value any) page.Update {
	return page.Update{Value: FormSet{Index: index, Value: value}}
}

// SyncRecord updates the form's backing record after a live field commit.
func SyncRecord(rec domain.Record) page.Show {
	return page.Show{Record: rec}
}

// SetError sets or clears the footer error message of a draft form.
func SetError(msg string) page.Update {
	return page.Update{Value: FormErr{Msg: msg}}
}

type Page struct {
	rec                domain.Record
	fields             []Field
	fieldIdx           int
	scroll             int
	lastW              int
	lastH              int
	flip               bool
	editing            bool
	labelProp          string
	origValues         map[string]any
	nav                *formnav.Nav
	editingText        bool
	editBuf            *textedit.Buffer
	exMode             bool
	exBuf              *textedit.Buffer
	draft              bool
	required           map[string]bool
	depends            map[string]string
	errMsg             string
	notice, noticeTone string
	expandMode         string
	host               *declarative.Host
	area               render.Rect // where it is drawn
	shown              fieldrule.Shown
}

func Spec(ask Ask) page.Spec {
	return page.Spec{
		New: func() page.Page {
			fields := slices.Clone(ask.Fields)
			for i := range fields {
				fields[i].Options = slices.Clone(fields[i].Options)
			}
			editing := !ask.Draft && !ask.Flip && !ask.Record.Ref().IsZero()
			p := (&Page{
				rec:        ask.Record.Clone(),
				fields:     fields,
				fieldIdx:   0,
				editing:    editing,
				labelProp:  cmp.Or(strings.TrimSpace(ask.LabelProp), "title"),
				origValues: snapshotFieldValues(fields),
				nav:        formnav.New(0, nil),
				editBuf:    textedit.New(""),
				exBuf:      textedit.New(""),
				draft:      ask.Draft,
				required:   maps.Clone(ask.Required),
				depends:    maps.Clone(ask.Depends),
				notice:     ask.Notice, noticeTone: ask.NoticeTone,
				expandMode: ask.ExpandMode,
				flip:       ask.Flip,
			}).withHost()
			p.readRules(nil)
			p.initFocus(ask.StartIdx)
			return p
		},
		Keys: keys(),
	}
}

func (p *Page) initFocus(startIdx int) {
	p.syncNav()
	p.nav.FocusFirst()
	p.applyNavFocus(nil)
	if startIdx > 0 {
		p.goTo(clamp(startIdx, len(p.fields))) // the field that was asked for is in sight
		p.focusFieldInNav(p.fieldIdx)
	}
	p.settle(nil)
}

func keys() []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	rows := []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("stop_edit")},
		{Name: "enter", Mode: "insert", When: "pasting", Intent: cmd("newline")},
		{Name: "enter", Mode: "insert", When: "!pasting", Intent: cmd("save_edit")},
		{Name: "tab", Mode: "insert", When: "pasting", Intent: page.Type{Rune: '\t'}},
		{Name: "tab", Mode: "insert", When: "!exMode && !pasting", Intent: cmd("save_and_next")},
		{Name: "backtab", Mode: "insert", When: "!exMode", Intent: cmd("save_and_prev")},
		{Name: "ctrl+s", Mode: "insert", When: "!exMode", Intent: cmd("save_and_submit")},
		{Name: "esc", Mode: "normal", Intent: cmd("close")},
		{Name: "q", Mode: "normal", Intent: cmd("close")},
		{Name: ":", Mode: "normal", Intent: cmd("ex_open")},
		{Name: "g", Mode: "normal", Intent: cmd("first")},
		{Name: "G", Mode: "normal", Intent: cmd("last")},
		{Name: "-", Mode: "normal", Intent: cmd("dec")},
		{Name: "+", Mode: "normal", Intent: cmd("inc")},
		{Name: "=", Mode: "normal", Intent: cmd("inc")},
	}
	for _, name := range []string{"enter", "space", "i", "a", "A", "e"} {
		rows = append(rows, page.Key{Name: name, Mode: "normal", Intent: cmd("act:" + name)})
	}
	rows = append(rows, page.Key{Name: "alt+v", Mode: "normal", Intent: cmd("layout")},
		page.Key{Name: "alt+a", Mode: "normal", Intent: cmd("all_fields")})
	return append(rows, page.Key{Name: "f", Mode: "normal", When: "placeField", Intent: cmd("pick_place")})
}

func (p *Page) Record() domain.Record { return p.rec }
func (p *Page) Fields() []Field       { return slices.Clone(p.fields) }
func (p *Page) FieldIndex() int       { return clamp(p.fieldIdx, len(p.fields)) }
func (p *Page) IsDraft() bool         { return p.draft }
func (p *Page) EditingText() bool     { return p.editingText }
func (p *Page) EditText() string      { return p.editBuf.String() }

// InsertEditText inserts text into the active field editor while editing.
func (p *Page) InsertEditText(s string) {
	if p.editingText {
		p.editBuf.InsertText(s)
	}
}

// EditTextAroundCaret returns the active field editor text before and after the cursor.
func (p *Page) EditTextAroundCaret() (before, after string) {
	runes := []rune(p.editBuf.String())
	cur := max(0, min(p.editBuf.Cursor(), len(runes)))
	return string(runes[:cur]), string(runes[cur:])
}

// FieldRowHeight returns how many terminal rows field idx occupies for a value column of valW.
func (p *Page) FieldRowHeight(idx, valW int, s page.Snapshot) int {
	return p.valueRows(idx, valW, maxInlineRows, s)
}

func (p *Page) fieldExpandMode(fld Field) string {
	mode := strings.ToLower(strings.TrimSpace(fld.ExpandMode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(p.expandMode))
	}
	switch mode {
	case ExpandFocus, ExpandAlways:
		return mode
	default:
		return ExpandInsert
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.readRules(s)
	p.syncNav()
	extra := map[string]string{"form": "true"}
	var guards map[string]string
	var minorModes []string
	if !p.flip {
		extra["formActive"] = "true"
		guards = map[string]string{"formActive": "true"}
		minorModes = []string{"minor.trait.form"}
	}
	if p.draft {
		extra["draft"] = "true"
	}
	if p.exMode {
		extra["exMode"] = "true"
	} else if p.editingText {
		extra["editing"] = "true"
	} else if _, onAction := p.nav.AtAction(); !onAction {
		if _, ok := p.placeField(s); ok {
			extra["placeField"] = "true"
		}
	}
	editing := p.editingText || p.exMode
	caret, textLen, editText := p.editBuf.Cursor(), p.editBuf.Len(), p.editBuf.String()
	if p.exMode {
		caret, textLen, editText = p.exBuf.Cursor(), p.exBuf.Len(), p.exBuf.String()
	}
	f := page.Facts{
		Editing:    editing,
		Caret:      caret,
		TextLen:    textLen,
		EditText:   editText,
		MinorModes: minorModes,
		Guards:     guards,
		Extra:      extra,
	}
	if !editing {
		n := p.shown.Count()
		actionH := 0
		if p.hasActions() {
			actionH = 1
		}
		top, bottom, rowH, chrome := 0, max(0, n-1), 1, 6+actionH+notice.Height(p.notice)
		if p.lastH > 0 && n > 0 {
			pl := p.plan(render.Rect{W: p.lastW, H: p.lastH}, s)
			first := clamp(p.scroll, len(p.fields))
			top, bottom, chrome = clamp(p.shown.At(first), n), p.shown.At(p.lastField(first, pl, s)), 6+pl.bar+pl.actionH+notice.Height(p.notice)
			if pl.layout == LayoutScaffold {
				rowH = 2 + pl.gap
			}
		}
		f.Cursor = page.Cursor{
			At:          clamp(p.shown.At(p.fieldIdx), n),
			Size:        n,
			Chrome:      chrome,
			RowHeight:   rowH,
			ViewTop:     top,
			ViewBottom:  bottom,
			HasViewport: true,
		}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.readRules(s)
	out := p.do(in, s)
	if p.readRules(s) {
		p.settle(s)
	}
	p.syncNav()
	return out
}

func (p *Page) do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Type:
		if p.exMode {
			p.exBuf.TypeRune(in.Rune)
		} else if p.editingText {
			p.editBuf.TypeRune(in.Rune)
			p.syncNav()
		}
	case page.Edit:
		if p.exMode {
			p.exBuf.ApplyReadline(in.Op)
		} else if p.editingText {
			p.editBuf.ApplyReadline(in.Op)
			p.syncNav()
		}
	case page.ReplaceText:
		if p.exMode {
			p.exBuf.ReplaceBeforeCaret(in.Back, in.Text)
		} else if p.editingText {
			p.editBuf.ReplaceBeforeCaret(in.Back, in.Text)
			p.syncNav()
		}
	case page.Select:
		if !p.editingText && !p.exMode {
			p.fieldIdx = p.shown.Index(in.Index)
			p.focusFieldInNav(p.fieldIdx)
			p.settle(s)
		}
	case page.Click:
		if in.Kind == "all_fields" {
			return p.command(in.Kind, "", s)
		}
		if in.Kind == "action" && in.ID != "" {
			p.exMode = false
			p.commitActiveEditLocal()
			p.syncNav()
			p.nav.FocusAction(in.ID)
			return p.activateAction(in.ID, s)
		}
		if in.Kind == "field" && in.Index >= 0 && in.Index < len(p.fields) {
			p.exMode = false
			if p.editingText && in.Index != p.fieldIdx {
				p.editingText = false
			}
			p.fieldIdx = clamp(in.Index, len(p.fields))
			p.focusFieldInNav(p.fieldIdx)
			p.settle(s)
		}
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.settle(s)
	case page.Column:
		if !p.editingText && !p.exMode {
			if _, onAction := p.nav.AtAction(); onAction {
				p.stepNav(in.Step, s)
				return nil
			}
			return p.adjust(in.Step, s)
		}
	case page.Show:
		if !in.Record.Ref().IsZero() {
			p.rec = in.Record.Clone()
		}
	case page.Update:
		switch cmd := in.Value.(type) {
		case FormSet:
			idx := p.fieldIdx
			if cmd.Index >= 0 {
				idx = cmd.Index
			}
			if idx >= 0 && idx < len(p.fields) {
				p.setLocalValue(idx, cmd.Value)
				p.syncNav()
			}
		case FormErr:
			p.errMsg = cmd.Msg
		}
	case page.Command:
		return p.command(in.Name, in.Arg, s)
	}
	return nil
}

func (p *Page) setLocalValue(idx int, v any) {
	fld := &p.fields[idx]
	fld.Value = v
	if !p.draft {
		return
	}
	for j, dep := range p.fields {
		if p.depends[dep.Name] == fld.Name && dep.TargetKind != domain.FormatValue(v) {
			p.fields[j].TargetKind = domain.FormatValue(v)
			p.fields[j].Value = nil
		}
	}
}

func (p *Page) command(name, arg string, s page.Snapshot) []page.Effect {
	if key, ok := strings.CutPrefix(name, "act:"); ok {
		return p.activate(key, s)
	}
	switch name {
	case "pick_place":
		return p.pickPlace(s)
	case "all_fields":
		if !p.editingText && !p.exMode {
			p.shown.Toggle()
			p.syncNav()
			p.settle(s)
		}
	case "layout":
		return nextLayout(s)
	case "ex_open":
		if !p.flip && !p.editingText {
			p.exMode = true
			p.exBuf.Set("")
		}
	case "ex_run":
		if p.exMode {
			raw := p.exBuf.String()
			p.exMode = false
			p.exBuf.Set("")
			return p.runExCommand(raw, s)
		}
	case "ex":
		return p.runExCommand(arg, s)
	case "form_write":
		return p.writeForm(false, s)
	case "form_write_force":
		return p.writeForm(true, s)
	case "stop_edit":
		if p.exMode {
			p.exMode = false
			p.exBuf.Set("")
			return nil
		}
		p.editingText = false
		p.syncNav()
		if p.flip {
			return []page.Effect{page.Close{}}
		}
	case "newline":
		if p.exMode {
			return p.saveEdit(false, s)
		}
		p.editBuf.InsertText("\n")
		p.syncNav()
	case "save_edit":
		return p.saveEdit(false, s)
	case "save_and_submit":
		return p.saveEdit(true, s)
	case "save_and_next":
		eff := p.saveEdit(false, s)
		p.stepNav(1, s)
		return eff
	case "save_and_prev":
		eff := p.saveEdit(false, s)
		p.stepNav(-1, s)
		return eff
	case "close":
		if p.draft {
			return []page.Effect{page.Close{}, page.Status{Text: "", IsErr: false}}
		}
		return []page.Effect{page.Close{}}
	case "submit", "form_submit":
		return p.submitForm(s)
	case "next", "form_next":
		p.stepNav(1, s)
	case "prev", "form_prev":
		p.stepNav(-1, s)
	case "first":
		p.fieldIdx = p.shown.Index(0)
		p.focusFieldInNav(p.fieldIdx)
		p.settle(s)
	case "last":
		p.fieldIdx = p.shown.Index(p.shown.Count() - 1)
		p.focusFieldInNav(p.fieldIdx)
		p.settle(s)
	case "dec":
		if _, onAction := p.nav.AtAction(); onAction {
			return nil
		}
		if p.draft || (len(p.fields) > 0 && p.fields[clamp(p.fieldIdx, len(p.fields))].Type == domain.PropInt) {
			return p.adjust(-1, s)
		}
	case "inc":
		if _, onAction := p.nav.AtAction(); onAction {
			return nil
		}
		if p.draft || (len(p.fields) > 0 && p.fields[clamp(p.fieldIdx, len(p.fields))].Type == domain.PropInt) {
			return p.adjust(1, s)
		}
	}
	return nil
}

func (p *Page) saveEdit(andSubmit bool, s page.Snapshot) []page.Effect {
	if p.exMode {
		raw := p.exBuf.String()
		p.exMode = false
		p.exBuf.Set("")
		return p.runExCommand(raw, s)
	}
	if len(p.fields) == 0 {
		p.editingText = false
		return nil
	}
	idx := clamp(p.fieldIdx, len(p.fields))
	fld := p.fields[idx]
	raw := p.editBuf.String()
	p.editingText = p.flip // a flipped field closes once it is saved
	if p.draft {
		p.setLocalValue(idx, raw)
		if andSubmit {
			return p.submitForm(s)
		}
		return nil
	}
	var val any = raw
	if fld.Type == domain.PropInt {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			val = n
		}
	}
	p.fields[idx].Value = val
	p.syncNav()
	if p.editing {
		if andSubmit {
			return p.submitForm(s)
		}
		return nil
	}
	return []page.Effect{page.Result{Value: CommitField{Index: idx, Name: fld.Name, Value: val}}}
}

func (p *Page) activate(key string, s page.Snapshot) []page.Effect {
	if actionID, onAction := p.nav.AtAction(); onAction {
		if key == "enter" || key == "space" {
			return p.activateAction(actionID, s)
		}
		return nil
	}
	if len(p.fields) == 0 {
		return nil
	}
	idx := clamp(p.fieldIdx, len(p.fields))
	fld := p.fields[idx]
	if key == "e" {
		key = "i"
		if fld.Type == domain.PropBool {
			key = "enter"
		}
	}
	if fld.IsAddRow {
		if p.draft {
			return p.submitDraft()
		}
		return []page.Effect{page.Result{Value: CustomProperty{}}}
	}
	if Structured(fld) {
		return []page.Effect{page.Result{Value: EditEntries{FieldIdx: idx, Field: fld}}}
	}
	if key == "enter" && pathPicker(s) == pickerOnEnter {
		if pick := p.pickPlace(s); pick != nil {
			return pick
		}
	}
	if eff, ok := p.pickVisual(idx, fld, key, s); ok {
		return eff
	}
	if p.draft {
		switch fld.Type {
		case domain.PropBool:
			return p.adjust(1, s)
		case domain.PropMultiEnum, domain.PropTags:
			return []page.Effect{page.Result{Value: OpenDropdown{FieldIdx: idx, Field: fld, Multi: true}}}
		case domain.PropRef, domain.PropEnum:
			return []page.Effect{page.Result{Value: PickField{
				FieldIdx:     idx,
				Field:        fld,
				DependsField: p.depends[fld.Name],
				Required:     p.required[fld.Name],
			}}}
		default:
			p.editingText = true
			p.editBuf.Set(domain.FormatValue(fld.Value))
			return nil
		}
	}

	switch fld.Type {
	case domain.PropBool:
		if key == "space" || key == "enter" {
			next := !domain.Truthy(fld.Value)
			p.fields[idx].Value = next
			p.syncNav()
			if p.editing {
				return nil
			}
			return []page.Effect{page.Result{Value: CommitField{Index: idx, Name: fld.Name, Value: next}}}
		}
	case domain.PropInt:
		if key == "enter" || key == "i" || key == "a" {
			p.editBuf.Set(strconv.Itoa(IntValue(fld.Value)))
			p.editingText = true
		}
	case domain.PropRef:
		if key == "enter" || key == "space" || key == "i" {
			return []page.Effect{page.Result{Value: OpenDropdown{FieldIdx: idx, Field: fld, Multi: false}}}
		}
	case domain.PropMultiEnum, domain.PropTags:
		if key == "enter" || key == "space" || key == "i" {
			return []page.Effect{page.Result{Value: OpenDropdown{FieldIdx: idx, Field: fld, Multi: true}}}
		}
	case domain.PropEnum:
		style := enumWidgetMode(s)
		if style == "multiselect" {
			if key == "enter" || key == "space" || key == "i" {
				return []page.Effect{page.Result{Value: OpenDropdown{FieldIdx: idx, Field: fld, Multi: true}}}
			}
			return nil
		}
		if style == "dropdown" || len(fld.Options) > 6 {
			if key == "enter" || key == "space" || key == "i" {
				return []page.Effect{page.Result{Value: OpenDropdown{FieldIdx: idx, Field: fld, Multi: false}}}
			}
			return nil
		}
		if key == "space" {
			return p.adjust(1, s)
		}
		if key == "enter" || key == "i" {
			return []page.Effect{page.Result{Value: OpenDropdown{FieldIdx: idx, Field: fld, Multi: false}}}
		}
	default:
		if key == "enter" || key == "i" || key == "a" || key == "A" {
			p.editBuf.Set(domain.FormatValue(fld.Value))
			p.editingText = true
		}
	}
	return nil
}

func (p *Page) adjust(delta int, s page.Snapshot) []page.Effect {
	if len(p.fields) == 0 {
		return nil
	}
	idx := clamp(p.fieldIdx, len(p.fields))
	fld := p.fields[idx]
	if fld.IsAddRow {
		return nil
	}
	if p.draft {
		switch fld.Type {
		case domain.PropBool:
			p.setLocalValue(idx, !domain.Truthy(fld.Value))
		case domain.PropInt:
			p.setLocalValue(idx, IntValue(fld.Value)+delta)
		case domain.PropEnum:
			if n := len(fld.Options); n > 0 {
				pos := 0
				for i, opt := range fld.Options {
					if opt == fld.Value {
						pos = i
					}
				}
				p.setLocalValue(idx, fld.Options[((pos+delta)%n+n)%n])
			}
		}
		return nil
	}

	switch fld.Type {
	case domain.PropBool:
		next := !domain.Truthy(fld.Value)
		p.fields[idx].Value = next
		p.syncNav()
		if p.editing {
			return nil
		}
		return []page.Effect{page.Result{Value: CommitField{Index: idx, Name: fld.Name, Value: next}}}
	case domain.PropInt:
		step := 1
		if strings.HasSuffix(fld.Name, "_ms") {
			step = 50
		} else if strings.Contains(strings.ToLower(fld.Name), "minutes") {
			step = 5
		}
		next := max(0, IntValue(fld.Value)+delta*step)
		p.fields[idx].Value = next
		p.syncNav()
		if p.editing {
			return nil
		}
		return []page.Effect{page.Result{Value: CommitField{Index: idx, Name: fld.Name, Value: next}}}
	case domain.PropEnum:
		if enumWidgetMode(s) != "radio" || len(fld.Options) == 0 || len(fld.Options) > 6 {
			return nil
		}
		cur := strings.TrimSpace(domain.FormatValue(fld.Value))
		pos := 0
		for i, o := range fld.Options {
			if o == cur {
				pos = i
				break
			}
		}
		next := fld.Options[((pos+delta)%len(fld.Options)+len(fld.Options))%len(fld.Options)]
		p.fields[idx].Value = next
		p.syncNav()
		if p.editing {
			return nil
		}
		return []page.Effect{page.Result{Value: CommitField{Index: idx, Name: fld.Name, Value: next}}}
	}
	return nil
}

func (p *Page) submitDraft() []page.Effect {
	values := map[string]any{}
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
				return []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
			}
			if val == nil {
				continue
			}
		} else if field.Type == domain.PropInt {
			n, err := strconv.Atoi(s)
			if err != nil {
				p.errMsg = field.Name + " must be an integer"
				p.goTo(i)
				return []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
			}
			val = n
		}
		values[field.Name] = val
	}
	p.errMsg = ""
	return []page.Effect{page.Status{Text: "", IsErr: false}, page.Result{Value: Submitted{Values: values}}}
}

// Structured reports whether a field holds a JSON object or free-form list edited via entry sub-forms.
func Structured(field Field) bool {
	if field.Type == domain.PropMultiEnum && len(field.Options) == 0 {
		return true
	}
	if field.Type == domain.PropJSON {
		return true
	}
	switch field.Value.(type) {
	case map[string]any:
		return true
	case []any, []string:
		return len(field.Options) == 0 && field.Type != domain.PropTags && field.Type != domain.PropMultiEnum
	}
	return false
}

// Summary formats a field value for single-line display, collapsing collections to counts.
func Summary(v any) string {
	switch x := v.(type) {
	case map[string]any:
		return fmt.Sprintf("%d entries", len(x))
	case []any:
		return fmt.Sprintf("%d items", len(x))
	case []string:
		return fmt.Sprintf("%d items", len(x))
	}
	return domain.FormatValue(v)
}

// IntValue extracts an integer from a field value, returning 0 if unset or non-numeric.
func IntValue(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	}
	return 0
}

// EffectiveFieldType infers a field's PropertyType from its schema spec and current value.
func EffectiveFieldType(ps domain.PropertySpec, val any) domain.PropertyType {
	if ps.Name == "tags" {
		return domain.PropTags
	}
	if ps.Type != "" && ps.Type != domain.PropString {
		return ps.Type
	}
	if len(ps.Options) > 0 {
		return domain.PropEnum
	}
	if ps.TargetKind != "" {
		return domain.PropRef
	}
	switch v := val.(type) {
	case bool:
		return domain.PropBool
	case int, int64, float64:
		return domain.PropInt
	case []string, []any:
		return domain.PropMultiEnum
	case string:
		if strings.HasPrefix(v, "#") && (len(v) == 7 || len(v) == 4) {
			return domain.PropColor
		}
	}
	if ps.Type != "" {
		return ps.Type
	}
	return domain.PropString
}

func clamp(i, n int) int {
	if n <= 0 {
		return 0
	}
	return max(0, min(i, n-1))
}

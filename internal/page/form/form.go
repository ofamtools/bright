// Package form is the schema-driven typed record form, draft form and nested dropdown modal.
package form

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/textedit"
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
	ExpandMode string // "insert" (default), "focus", or "always"
}

// Ask configures a live record form or a local draft form.
type Ask struct {
	Record     domain.Record
	Fields     []Field
	StartIdx   int
	Draft      bool
	Required   map[string]bool
	Depends    map[string]string
	ExpandMode string // default ExpandMode for text fields when Field.ExpandMode is empty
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
		FieldIdx int
		Field    Field
		Required bool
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

// SetField updates a field's value (index < 0 targets the focused field) and clears
// dependent reference fields when a draft form's kind changes.
func SetField(index int, value any) page.Show {
	return page.Show{Record: domain.Record{
		Kind:  "__form_set__",
		Props: map[string]any{"index": index, "value": value},
	}}
}

// SyncRecord updates the form's backing record after a live field commit.
func SyncRecord(rec domain.Record) page.Show {
	return page.Show{Record: rec}
}

// SetError sets or clears the footer error message of a draft form.
func SetError(msg string) page.Show {
	return page.Show{Record: domain.Record{Kind: "__form_err__", ID: msg}}
}

type Page struct {
	rec         domain.Record
	fields      []Field
	fieldIdx    int
	scroll      int
	lastH       int
	editingText bool
	editBuf     *textedit.Buffer
	draft       bool
	required    map[string]bool
	depends     map[string]string
	errMsg      string
	expandMode  string
}

func Spec(ask Ask) page.Spec {
	return page.Spec{
		New: func() page.Page {
			fields := slices.Clone(ask.Fields)
			for i := range fields {
				fields[i].Options = slices.Clone(fields[i].Options)
			}
			return &Page{
				rec:        ask.Record.Clone(),
				fields:     fields,
				fieldIdx:   clamp(ask.StartIdx, len(fields)),
				editBuf:    textedit.New(""),
				draft:      ask.Draft,
				required:   maps.Clone(ask.Required),
				depends:    maps.Clone(ask.Depends),
				expandMode: ask.ExpandMode,
			}
		},
		Keys: keys(),
	}
}

func keys() []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	rows := []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("stop_edit")},
		{Name: "enter", Mode: "insert", When: "pasting", Intent: cmd("newline")},
		{Name: "enter", Mode: "insert", When: "!pasting", Intent: cmd("save_edit")},
		{Name: "ctrl+s", Mode: "insert", When: "draft", Intent: cmd("save_and_submit")},
		{Name: "esc", Mode: "normal", Intent: cmd("close")},
		{Name: "q", Mode: "normal", Intent: cmd("close")},
		{Name: "ctrl+s", Mode: "normal", When: "draft", Intent: cmd("submit")},
		{Name: "tab", Mode: "normal", Intent: cmd("next")},
		{Name: "backtab", Mode: "normal", Intent: cmd("prev")},
		{Name: "g", Mode: "normal", Intent: cmd("first")},
		{Name: "G", Mode: "normal", Intent: cmd("last")},
		{Name: "-", Mode: "normal", Intent: cmd("dec")},
		{Name: "+", Mode: "normal", Intent: cmd("inc")},
		{Name: "=", Mode: "normal", Intent: cmd("inc")},
	}
	for _, name := range []string{"enter", "space", "i", "a", "A"} {
		rows = append(rows, page.Key{Name: name, Mode: "normal", Intent: cmd("act:" + name)})
	}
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
	return p.fieldRowHeight(idx, valW, maxInlineFieldRows, s)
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
	extra := map[string]string{"form": "true"}
	if p.draft {
		extra["draft"] = "true"
	}
	if p.editingText {
		extra["editing"] = "true"
	} else if _, ok := p.placeField(s); ok {
		extra["placeField"] = "true"
	}
	f := page.Facts{
		Editing:  p.editingText,
		Caret:    p.editBuf.Cursor(),
		TextLen:  p.editBuf.Len(),
		EditText: p.editBuf.String(),
		Extra:    extra,
	}
	if !p.editingText {
		n := len(p.fields)
		avail := p.visibleRows(p.lastH)
		vt, vb := 0, 0
		if n > 0 {
			vt = clamp(p.scroll, n)
			vb = min(n-1, vt+avail-1)
		}
		f.Cursor = page.Cursor{
			At:          clamp(p.fieldIdx, n),
			Size:        n,
			Chrome:      10,
			RowHeight:   1,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
		}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Type:
		if p.editingText {
			p.editBuf.TypeRune(in.Rune)
		}
	case page.Edit:
		if p.editingText {
			p.editBuf.ApplyReadline(in.Op)
		}
	case page.ReplaceText:
		if p.editingText {
			p.editBuf.ReplaceBeforeCaret(in.Back, in.Text)
		}
	case page.Select:
		if !p.editingText {
			p.fieldIdx = clamp(in.Index, len(p.fields))
			if p.lastH > 0 {
				p.settleScroll(p.lastH)
			}
		}
	case page.Click:
		if in.Kind == "field" && in.Index >= 0 && in.Index < len(p.fields) {
			if p.editingText && in.Index != p.fieldIdx {
				p.editingText = false
			}
			p.fieldIdx = clamp(in.Index, len(p.fields))
			if p.lastH > 0 {
				p.settleScroll(p.lastH)
			}
		}
	case page.Settle:
		p.settleScroll(in.H)
	case page.Column:
		if !p.editingText {
			return p.adjust(in.Step, s)
		}
	case page.Show:
		return p.applyShow(in.Record)
	case page.Command:
		return p.command(in.Name, s)
	}
	return nil
}

func (p *Page) visibleRows(boxH int) int {
	if boxH <= 0 {
		return max(1, len(p.fields))
	}
	previewH := 0
	if boxH >= 15 && len(p.fields) > 0 {
		previewH = 5
	}
	return max(1, boxH-6-previewH)
}

func (p *Page) settleScroll(boxH int) {
	p.lastH = boxH
	p.fieldIdx = clamp(p.fieldIdx, len(p.fields))
	avail := p.visibleRows(boxH)
	if p.fieldIdx < p.scroll {
		p.scroll = p.fieldIdx
	}
	if p.fieldIdx >= p.scroll+avail {
		p.scroll = p.fieldIdx - avail + 1
	}
	if maxTop := max(0, len(p.fields)-avail); p.scroll > maxTop {
		p.scroll = maxTop
	}
	if p.scroll < 0 {
		p.scroll = 0
	}
}

func (p *Page) applyShow(rec domain.Record) []page.Effect {
	switch rec.Kind {
	case "__form_set__":
		idx := p.fieldIdx
		if raw, ok := rec.Props["index"].(int); ok && raw >= 0 {
			idx = raw
		}
		if idx >= 0 && idx < len(p.fields) {
			p.setLocalValue(idx, rec.Props["value"])
		}
	case "__form_err__":
		p.errMsg = rec.ID
	default:
		if !rec.Ref().IsZero() {
			p.rec = rec.Clone()
		}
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

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	if key, ok := strings.CutPrefix(name, "act:"); ok {
		return p.activate(key, s)
	}
	switch name {
	case "pick_place":
		return p.pickPlace(s)
	case "stop_edit":
		p.editingText = false
	case "newline":
		p.editBuf.InsertText("\n")
	case "save_edit", "save_and_submit":
		return p.saveEdit(name == "save_and_submit")
	case "close":
		if p.draft {
			return []page.Effect{page.Close{}, page.Status{Text: "", IsErr: false}}
		}
		return []page.Effect{page.Close{}}
	case "submit":
		if p.draft {
			return p.submitDraft()
		}
	case "next":
		p.fieldIdx = clamp(p.fieldIdx+1, len(p.fields))
		if p.lastH > 0 {
			p.settleScroll(p.lastH)
		}
	case "prev":
		p.fieldIdx = clamp(p.fieldIdx-1, len(p.fields))
		if p.lastH > 0 {
			p.settleScroll(p.lastH)
		}
	case "first":
		p.fieldIdx = 0
		if p.lastH > 0 {
			p.settleScroll(p.lastH)
		}
	case "last":
		p.fieldIdx = clamp(len(p.fields)-1, len(p.fields))
		if p.lastH > 0 {
			p.settleScroll(p.lastH)
		}
	case "dec":
		if p.draft || (len(p.fields) > 0 && p.fields[clamp(p.fieldIdx, len(p.fields))].Type == domain.PropInt) {
			return p.adjust(-1, s)
		}
	case "inc":
		if p.draft || (len(p.fields) > 0 && p.fields[clamp(p.fieldIdx, len(p.fields))].Type == domain.PropInt) {
			return p.adjust(1, s)
		}
	}
	return nil
}

func (p *Page) saveEdit(andSubmit bool) []page.Effect {
	if len(p.fields) == 0 {
		p.editingText = false
		return nil
	}
	idx := clamp(p.fieldIdx, len(p.fields))
	fld := p.fields[idx]
	raw := p.editBuf.String()
	p.editingText = false
	if p.draft {
		p.setLocalValue(idx, raw)
		if andSubmit {
			return p.submitDraft()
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
	return []page.Effect{page.Result{Value: CommitField{Index: idx, Name: fld.Name, Value: val}}}
}

func (p *Page) activate(key string, s page.Snapshot) []page.Effect {
	if len(p.fields) == 0 {
		return nil
	}
	idx := clamp(p.fieldIdx, len(p.fields))
	fld := p.fields[idx]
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
	if p.draft {
		switch fld.Type {
		case domain.PropBool:
			return p.adjust(1, s)
		case domain.PropMultiEnum, domain.PropTags:
			return []page.Effect{page.Result{Value: OpenDropdown{FieldIdx: idx, Field: fld, Multi: true}}}
		case domain.PropRef, domain.PropEnum:
			if fld.Type == domain.PropRef && fld.TargetKind == "" {
				p.errMsg = "Choose " + p.depends[fld.Name] + " first"
				return []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
			}
			return []page.Effect{page.Result{Value: PickField{FieldIdx: idx, Field: fld, Required: p.required[fld.Name]}}}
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
				p.fieldIdx = i
				return []page.Effect{page.Status{Text: p.errMsg, IsErr: true}}
			}
			if val == nil {
				continue
			}
		} else if field.Type == domain.PropInt {
			n, err := strconv.Atoi(s)
			if err != nil {
				p.errMsg = field.Name + " must be an integer"
				p.fieldIdx = i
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
	if (field.Type == domain.PropMultiEnum || field.Type == domain.PropTags) && len(field.Options) == 0 {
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

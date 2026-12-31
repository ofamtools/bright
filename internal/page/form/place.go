package form

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// The values of ui.path_picker: how a field for a file or a folder opens the file picker.
const (
	pickerOnKey   = "key"   // f opens it
	pickerOnEnter = "enter" // enter opens it too
	pickerOff     = "off"
)

func pathPicker(s page.Snapshot) string {
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: "ui.path_picker"}); ok {
			switch how := strings.ToLower(strings.TrimSpace(rec.StringProp("value"))); how {
			case pickerOnEnter, pickerOff:
				return how
			}
		}
	}
	return pickerOnKey
}

// placeField is the field in focus when it holds a file or a folder and the picker is on.
func (p *Page) placeField(s page.Snapshot) (int, bool) {
	if len(p.fields) == 0 {
		return 0, false
	}
	idx := clamp(p.fieldIdx, len(p.fields))
	fld := p.fields[idx]
	return idx, !fld.IsAddRow && !Structured(fld) && fld.Type.IsPlace() && pathPicker(s) != pickerOff
}

func (p *Page) pickPlace(s page.Snapshot) []page.Effect {
	idx, ok := p.placeField(s)
	if !ok {
		return nil
	}
	return []page.Effect{page.Result{Value: PickPlace{FieldIdx: idx, Field: p.fields[idx]}}}
}

// placeHint is what the footer says about the picker, or "".
func (p *Page) placeHint(s page.Snapshot) string {
	idx, ok := p.placeField(s)
	if !ok {
		return ""
	}
	what := "file or folder"
	switch p.fields[idx].Type {
	case domain.PropFile:
		what = "file"
	case domain.PropDir:
		what = "folder"
	}
	if pathPicker(s) == pickerOnEnter {
		return page.JoinHints(page.Hint("pick a "+what, "f", "enter"), page.Hint("type", "i")) + " · "
	}
	return page.Hint("pick a "+what, "f") + " · "
}

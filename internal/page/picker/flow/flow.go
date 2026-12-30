// Package flow runs the record forms that open on top of a picker: it says what a list may
// create and edit, hands a new record to the list's caller and keeps the rows current.
package flow

import (
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

// Setting turns the forms of the pickers off.
const Setting = "ui.picker_inline_crud"

// Host is what the shell lends the pickers.
type Host struct {
	On      func(setting string, fallback bool) bool
	Schemas func() []domain.NounSchema
	Get     func(context.Context, domain.Ref) (domain.Record, error)
	Row     func(domain.Record) picker.Item
	// Form opens the form of a new record. done runs when it is saved.
	Form   func(kind, lead string, preset map[string]any, done func(domain.Record))
	Edit   func(rec domain.Record, nest bool)
	Reload func()
	Next   *Pending
}

// Pending is a form that is about to open on top of a picker.
type Pending struct{ after func() }

// Arm puts the next form on top of what shows. after runs once that form has saved.
func (p *Pending) Arm(after func()) { p.after = after }

// Take gives, once, what belongs to the form that opens now.
func (p *Pending) Take() func() {
	after := p.after
	p.after = nil
	return after
}

// Session is one open picker.
type Session struct {
	host   Host
	rows   []picker.Item
	edited map[string]domain.Record // as they were, by row ID
}

// Open lets ask create and edit, and finds out what it lists. It does nothing when the
// setting is off.
func Open(host Host, ask *picker.Ask) *Session {
	s := &Session{host: host, rows: slices.Clone(ask.Items), edited: map[string]domain.Record{}}
	if !host.On(Setting, true) {
		return s
	}
	ask.AllowCreate, ask.AllowEdit = true, true
	if ask.TargetKind == "" {
		ask.TargetKind = s.kindOfRows()
	}
	reload := ask.Reload
	ask.Reload = func() []picker.Item {
		if reload != nil {
			return reload()
		}
		s.patch()
		return slices.Clone(s.rows)
	}
	return s
}

// Answer handles the picker's wish for a form. chosen is what picking a row does.
func (s *Session) Answer(answer any, chosen func(picker.Item)) {
	switch answer := answer.(type) {
	case picker.CreateRecord:
		s.create(answer, chosen)
	case picker.EditRecord:
		rec, ok := s.get(domain.Ref{Kind: answer.Kind, ID: answer.ID})
		if !ok {
			return
		}
		for _, row := range s.rows {
			if row.ID == answer.ID || row.ID == rec.Ref().String() {
				s.edited[row.ID] = rec
			}
		}
		s.host.Edit(rec, true)
	}
}

// create opens the form of a new record, with the filter text as its label. The list's caller
// gets it once the form is gone.
func (s *Session) create(ask picker.CreateRecord, chosen func(picker.Item)) {
	var made domain.Record
	s.host.Next.Arm(func() {
		if made.ID == "" {
			return
		}
		s.host.Reload()
		row := s.host.Row(made)
		s.rows = append(s.rows, row)
		chosen(row)
	})
	var preset map[string]any
	if ask.Query != "" {
		for _, schema := range s.host.Schemas() {
			if schema.Kind == ask.Kind {
				preset = map[string]any{schema.EffectiveLabelProp(): ask.Query}
			}
		}
	}
	s.host.Form(ask.Kind, "", preset, func(rec domain.Record) { made = rec })
}

func (s *Session) get(ref domain.Ref) (domain.Record, bool) {
	rec, err := s.host.Get(context.Background(), ref)
	return rec, err == nil
}

// patch puts what was changed into the rows: a text of a row that showed a value of the
// record shows the new value.
func (s *Session) patch() {
	for i, row := range s.rows {
		before, ok := s.edited[row.ID]
		if !ok {
			continue
		}
		now, ok := s.get(before.Ref())
		if !ok {
			continue
		}
		if old := before.Title(); old != "" {
			row.Label = strings.Replace(row.Label, old, now.Title(), 1)
		}
		if oldSt, hadSt := before.DuckStatus(); hadSt && row.Badge == oldSt.Badge() {
			if newSt, hasSt := now.DuckStatus(); hasSt {
				row.Badge = newSt.Badge()
				row.Color = newSt.Color
				row.Dim = newSt.IsTerminal()
			}
		}
		for name := range before.Props {
			old, next := domain.FormatValue(before.Props[name]), domain.FormatValue(now.Props[name])
			if old == "" || old == next {
				continue
			}
			if row.Label == old {
				row.Label = next
			}
			if row.Detail == old {
				row.Detail = next
			}
			if row.Color == old {
				row.Color = next
			}
			switch row.Badge {
			case old:
				row.Badge = next
			case strings.ToUpper(old):
				row.Badge = strings.ToUpper(next)
			}
		}
		s.rows[i], s.edited[row.ID] = row, now
	}
}

// kindOfRows is the noun whose records the rows are, or empty. Every row that has an ID has
// to be one. The badge and the start of the ID are tried first; else only one noun may fit.
func (s *Session) kindOfRows() string {
	var ids []string
	badge := ""
	for _, row := range s.rows {
		if row.ID == "" {
			continue
		}
		if len(ids) == 0 {
			badge = strings.ToLower(row.Badge)
		}
		if ids = append(ids, row.ID); len(ids) == 20 {
			break
		}
	}
	if len(ids) == 0 {
		return ""
	}
	all := func(kind string) bool {
		return !slices.ContainsFunc(ids, func(id string) bool {
			_, ok := s.get(domain.Ref{Kind: kind, ID: id})
			return !ok
		})
	}
	var kinds []string
	for _, schema := range s.host.Schemas() {
		kinds = append(kinds, schema.Kind)
	}
	prefix, _, _ := strings.Cut(ids[0], "-")
	for _, kind := range []string{badge, prefix} {
		if slices.Contains(kinds, kind) && all(kind) {
			return kind
		}
	}
	found := ""
	for _, kind := range kinds {
		if all(kind) {
			if found != "" {
				return ""
			}
			found = kind
		}
	}
	return found
}

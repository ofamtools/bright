// Package diff is the Diff page: one change set of a record, field by field, to undo or to
// edit and apply again.
package diff

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
)

// Page holds the open change set and the cursor over its fields.
type Page struct {
	change domain.ChangeSet
	fields list.List
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return &Page{} }, Keys: keys()}
}

// keys are those that mean something else elsewhere, such as u, which undoes a field here. The
// others are in minor.page.diff, and j, k and G are the motions of every list.
func keys() []page.Key {
	var out []page.Key
	for _, k := range []struct{ names, command string }{
		{"ctrl+n", "next"},
		{"ctrl+p", "previous"},
		{"g", "first"},
		{"u enter", "undo"},
		{"U", "undo all"},
		{"e", "edit"},
		{"ctrl+o", "back"},
	} {
		for _, name := range strings.Fields(k.names) {
			out = append(out, page.Key{Name: name, Mode: "normal", Intent: page.Command{Name: k.command}})
		}
	}
	return out
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rec, ok := focused(p.change, s)
	return page.Facts{
		Focused: rec, HasFocused: ok,
		Badge:  page.Badge{Text: fmt.Sprintf("↺ DIFF #%d", p.change.Seq), Color: "amber"},
		Cursor: page.Cursor{At: p.fields.At(len(p.change.Changes)), Size: len(p.change.Changes), Chrome: chrome, RowHeight: linesPerItem},
		Extra:  map[string]string{"nestedNav": "true"}, // esc leaves the page
	}
}

func (p *Page) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.ShowChange:
		p.change = in.Change
		p.fields.Reset()
		return status(fmt.Sprintf("Diff #%d (%s) · %d change(s) · u undo field · e edit old value · U undo all · esc back", in.Change.Seq, in.Change.Ref, len(in.Change.Changes)))
	case page.Select:
		p.fields.Select(in.Index, len(p.change.Changes))
	case page.Command:
		return p.command(in.Name)
	case page.Undone:
		return p.undone(in)
	}
	return nil
}

func (p *Page) command(name string) []page.Effect {
	cs, n := p.change, len(p.change.Changes)
	switch name {
	case "next":
		p.fields.Move(1, n)
	case "previous":
		p.fields.Move(-1, n)
	case "first":
		p.fields.Reset()
	case "undo":
		if n == 0 {
			return failed("No field changes to undo")
		}
		return []page.Effect{page.Undo{Ref: cs.Ref, Seq: cs.Seq, Field: p.field().Field}}
	case "undo all":
		return []page.Effect{page.Undo{Ref: cs.Ref, Seq: cs.Seq, All: true}}
	case "edit", "edit all":
		if n == 0 {
			return failed("No field changes to edit")
		}
		fc := p.field()
		old := map[string]any{fc.Field: fc.Before}
		if name == "edit all" {
			for _, c := range cs.Changes {
				old[c.Field] = c.Before
			}
		}
		return []page.Effect{page.Reapply{Change: cs, Values: old, Focus: fc.Field}}
	case "back", "esc":
		return []page.Effect{page.Back{Else: cs.Ref}}
	}
	return nil
}

// field is the change under the cursor. The set must have one.
func (p *Page) field() domain.FieldChange {
	return p.change.Changes[p.fields.At(len(p.change.Changes))]
}

func (p *Page) undone(u page.Undone) []page.Effect {
	if u.Err != nil {
		return failed(u.Err.Error())
	}
	if u.Undo.All {
		target := u.Undo.Ref
		if u.Record.ID != "" {
			target = u.Record.Ref()
		}
		return status(fmt.Sprintf("Undid change set #%d (%d field(s)) on %s", u.Undo.Seq, len(p.change.Changes), target))
	}
	return status(fmt.Sprintf("Undid %s on %s -> %s", u.Undo.Field, u.Record.Ref(), shown(p.field().Before)))
}

// focused is the changed record as it is now. An archived or deleted one is shown as the
// change set has it.
func focused(cs domain.ChangeSet, s page.Snapshot) (domain.Record, bool) {
	if cs.Ref.IsZero() {
		return domain.Record{}, false
	}
	if rec, ok := s.Record(cs.Ref); ok && !rec.BoolProp("archived") {
		return rec, true
	}
	if cs.After.ID != "" {
		return cs.After, true
	}
	return cs.Before, cs.Before.ID != ""
}

func title(cs domain.ChangeSet, s page.Snapshot) string {
	if rec, ok := s.Record(cs.Ref); ok {
		if t := rec.Title(); t != "" && t != cs.Ref.ID {
			return t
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

// shown is a property value on one line.
func shown(v any) string {
	if v == nil {
		return "(none)"
	}
	s := domain.FormatValue(v)
	if s == "" {
		return "(empty)"
	}
	return strings.ReplaceAll(s, "\n", " ↵ ")
}

func status(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }
func failed(text string) []page.Effect { return []page.Effect{page.Status{Text: text, IsErr: true}} }

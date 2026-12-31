// Package diff is the Diff page: one change set of a record, field by field, to undo or to
// edit and apply again. How it looks is in view.json.
package diff

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
)

// Page holds the open change set and its declarative view host.
type Page struct {
	change domain.ChangeSet
	host   *declarative.Host
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New:  func() page.Page { p := &Page{}; p.ensureHost(); return p },
		Keys: keys(),
	}
}

// keys keeps only bindings that cannot live in minor.page.diff: g (prefix of normal g-chords),
// U (claimed by minor.turn/minor.summary_report), and ctrl+o (intercepted by shell navBack).
// ctrl+n, ctrl+p, u, enter, e, E, and backspace live in minor.page.diff.
func keys() []page.Key {
	return []page.Key{
		{Name: "g", Mode: "normal", Intent: page.Command{Name: "first"}},
		{Name: "U", Mode: "normal", Intent: page.Command{Name: "undo all"}},
		{Name: "ctrl+o", Mode: "normal", Intent: page.Command{Name: "back"}},
	}
}

func (p *Page) curIdx() int {
	if p.host != nil {
		if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.change.Changes) {
			return i
		}
	}
	return 0
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rec, ok := focused(p.change, s)
	cur := page.Cursor{At: p.curIdx(), Size: len(p.change.Changes), Chrome: chrome, RowHeight: linesPerItem}
	if p.host != nil {
		hf := p.host.Facts(s)
		cur.ViewTop, cur.ViewBottom, cur.HasViewport = hf.Cursor.ViewTop, hf.Cursor.ViewBottom, hf.Cursor.HasViewport
	}
	return page.Facts{
		Focused: rec, HasFocused: ok,
		Badge:  page.Badge{Text: fmt.Sprintf("↺ DIFF #%d", p.change.Seq), Color: "amber"},
		Cursor: cur,
		Extra:  map[string]string{"nestedNav": "true"}, // esc leaves the page
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.ensureHost()
	return p.host.Do(in, s)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ShowChange:
		p.change = in.Change
		p.host.Reset()
		dk := func(cmd, fb string) string { return page.CommandKey(s, "diff", cmd, 0, fb) }
		return status(page.JoinHints(
			fmt.Sprintf("Diff #%d (%s)", in.Change.Seq, in.Change.Ref),
			fmt.Sprintf("%d change(s)", len(in.Change.Changes)),
			page.Hint("undo field", dk("undo", "u")),
			page.Hint("edit old value", dk("edit", "e")),
			page.Hint("undo all", dk("undo all", "U")),
			page.Hint("back", "esc"),
		)), true
	case page.Click:
		if in.Kind == "crumb" && in.ID == "back" {
			return p.command("back"), true
		}
		return nil, in.Kind != "row"
	case page.Command:
		return p.command(in.Name), true
	case page.Undone:
		return p.undone(in), true
	}
	return nil, false
}

func (p *Page) command(name string) []page.Effect {
	cs, n := p.change, len(p.change.Changes)
	switch name {
	case "next":
		p.host.Select(min(p.curIdx()+1, max(0, n-1)))
	case "previous":
		p.host.Select(max(0, p.curIdx()-1))
	case "first":
		p.host.Select(0)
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
func (p *Page) field() domain.FieldChange { return p.change.Changes[p.curIdx()] }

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

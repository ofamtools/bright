// Package crud is what a picker of records offers besides choosing one: a new and an edit
// badge on its border, and the hint in its footer.
package crud

import (
	"slices"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// The kinds of the hit zones of the badges.
const (
	NewZone     = "crud_new"
	EditZone    = "crud_edit"
	newCommand  = "new_record"
	editCommand = "edit_record"
)

// Options says what a picker may do with the records it lists.
type Options struct {
	Kind         string // the noun that is picked, or empty
	Create, Edit bool
}

// For leaves a key that the list uses for itself alone.
func For(kind string, create, edit bool, taken []string) Options {
	return Options{Kind: kind, Create: create && !slices.Contains(taken, "n"), Edit: edit && !slices.Contains(taken, "e")}
}

// Create asks for the form of a new record, named after what the filter holds.
type Create struct{ Kind, Query string }

// Edit asks for the form of one record.
type Edit struct{ Kind, ID string }

// NewKind is the noun a new record is made of, or empty. A list that can create one noun means
// that one. A pane is started and not written, and a noun is not made with a record form.
func (o Options) NewKind(createKinds []string) string {
	kind := o.Kind
	if len(createKinds) > 0 {
		kind = ""
		if len(createKinds) == 1 {
			kind = createKinds[0]
		}
	}
	if !o.Create || kind == "pane" || kind == "noun" || kind == "action" {
		return ""
	}
	return kind
}

// Target is the record that the row with this ID stands for.
func (o Options) Target(createKinds []string, rowID string) (Edit, bool) {
	if !o.Edit || rowID == "" || o.Kind == "action" {
		return Edit{}, false
	}
	if kind, id, ok := strings.Cut(rowID, ":"); ok && slices.Contains(createKinds, kind) {
		return Edit{Kind: kind, ID: id}, true
	}
	kind := o.Kind
	if len(createKinds) == 1 {
		kind = createKinds[0]
	}
	return Edit{Kind: kind, ID: rowID}, kind != ""
}

// Keys are the normal mode keys of the badges. They go before the other keys of a picker.
func Keys() []page.Key {
	return []page.Key{
		{Name: "n", Mode: "normal", When: "canNew", Intent: page.Command{Name: newCommand}},
		{Name: "e", Mode: "normal", When: "canEdit", Intent: page.Command{Name: editCommand}},
	}
}

// Facts says which of the keys work on the row with this ID.
func (o Options) Facts(extra map[string]string, createKinds []string, rowID string) {
	if o.NewKind(createKinds) != "" {
		extra["canNew"] = "true"
	}
	if _, ok := o.Target(createKinds, rowID); ok {
		extra["canEdit"] = "true"
	}
}

// Do answers the command of a key, or a click on a badge, named by its hit zone.
func (o Options) Do(name string, createKinds []string, query, rowID string) []page.Effect {
	switch name {
	case newCommand, NewZone:
		if kind := o.NewKind(createKinds); kind != "" {
			return []page.Effect{page.Result{Value: Create{Kind: kind, Query: strings.TrimSpace(query)}}}
		}
	case editCommand, EditZone:
		if target, ok := o.Target(createKinds, rowID); ok {
			return []page.Effect{page.Result{Value: target}}
		}
	}
	return nil
}

// Draw puts the badges at the right end of the bottom border of box. hit makes one clickable.
func Draw(sc *render.Screen, box render.Rect, pal render.Palette, newKind string, edit, insert bool, hit func(render.Rect, string)) {
	type badge struct{ label, zone string }
	var badges []badge
	key := func(k string) string {
		if insert {
			return "" // the key types into the filter then
		}
		return " " + k
	}
	if newKind != "" {
		name := strings.ReplaceAll(newKind, "_", " ")
		badges = append(badges, badge{"+ New " + strings.ToUpper(name[:1]) + name[1:] + key("n"), NewZone})
	}
	if edit {
		badges = append(badges, badge{"edit" + key("e"), EditZone})
	}
	width := 0
	for _, b := range badges {
		width += utf8.RuneCountInString(b.label) + 3
	}
	x, y := max(box.X+2, box.X+box.W-1-width), box.Y+box.H-1
	for _, b := range badges {
		end := sc.DrawBadge(x, y, box.X+box.W-1, b.label, pal.Bg, pal.Emerald, true)
		if end > x {
			hit(render.Rect{X: x, Y: y, W: end - x, H: 1}, b.zone)
		}
		x = end + 1
	}
}

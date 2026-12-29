package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/view"
)

// columns lays rows out so that every field starts at the same column in each of them.
func columns(rows [][]string) string {
	var wide []int
	for _, row := range rows {
		for i, cell := range row {
			if i == len(wide) {
				wide = append(wide, 0)
			}
			wide[i] = max(wide[i], runewidth.StringWidth(cell))
		}
	}
	var b strings.Builder
	for _, row := range rows {
		line := ""
		for i, cell := range row {
			line += runewidth.FillRight(cell, wide[i]) + "  "
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

// short keeps a list narrow. The whole value is in the list of one slot, and in --json.
func short(text string, wide int) string { return runewidth.Truncate(text, wide, "…") }

type viewRow struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Noun  string   `json:"noun,omitempty"`
	Shape string   `json:"shape,omitempty"`
	State string   `json:"state"` // built-in, changed or own
	Used  []string `json:"used"`
}

type viewRows []viewRow

// Table is the text the CLI prints.
func (rows viewRows) Table() string {
	cells := [][]string{{"ID", "NOUN", "SHAPE", "STATE", "TITLE", "USED BY"}}
	for _, r := range rows {
		cells = append(cells, []string{r.ID, cmp.Or(r.Noun, "any"), cmp.Or(r.Shape, "-"), r.State, r.Title, cmp.Or(strings.Join(r.Used, ", "), "-")})
	}
	return columns(cells)
}

func (d *Dispatcher) listViews(ctx context.Context, actionID string) (Result, error) {
	lib, err := d.viewLibrary(ctx)
	if err != nil {
		return Result{}, err
	}
	ids := lib.ViewIDs()
	slices.Sort(ids)
	rows := viewRows{}
	for _, id := range ids {
		rec, _ := lib.View(id)
		if rec.BoolProp("archived") {
			continue
		}
		state := "own"
		if builtin, ok := builtinView(id); ok {
			state = "built-in"
			if catalog.ViewMark(rec.Props) != builtin.Mark() {
				state = "changed"
			}
		}
		rows = append(rows, viewRow{
			ID: id, Title: rec.Title(), Noun: rec.StringProp("noun"), Shape: rec.StringProp("shape"),
			State: state, Used: d.viewPlaces(ctx, lib, id),
		})
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("%d views. bright view slots ID shows what is in one", len(rows)), Data: rows}, nil
}

// viewPlaces is where a view is drawn: by a noun, on a page of its own choice, in another
// view, or for every noun that has none.
func (d *Dispatcher) viewPlaces(ctx context.Context, lib *viewLibrary, id string) []string {
	out := []string{}
	for _, sc := range lib.Schemas() {
		for shape, use := range sc.Views {
			if use == id {
				out = append(out, sc.Kind+" ("+shape+")")
			}
		}
	}
	for _, other := range lib.ViewIDs() {
		if rec, _ := lib.View(other); slices.Contains(view.Uses(rec), id) {
			out = append(out, "view "+other)
		}
	}
	pages, _ := d.store.List(ctx, domain.Query{Kind: "page"})
	for _, p := range pages {
		views, _ := p.Props["showViews"].(map[string]any)
		for _, use := range append([]any{p.Props["showView"]}, mapValues(views)...) {
			if use == id {
				out = append(out, "page "+p.Title())
				break
			}
		}
	}
	slices.Sort(out)
	if shape, ok := strings.CutPrefix(id, "record."); ok && slices.Contains([]string{"show", "dots", "lanes"}, shape) {
		out = append(out, "every other noun ("+shape+")")
	}
	return out
}

func mapValues(m map[string]any) []any {
	var out []any
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

type slotRows []view.Slot

// Table is the text the CLI prints.
func (rows slotRows) Table() string {
	cells := [][]string{{"SLOT", "SHOWS", "NOW", "WHEN", "STYLE", "FOR EACH"}}
	for _, s := range rows {
		name := strings.Repeat("  ", s.Depth) + s.Address
		if s.Used {
			name += " (" + s.View + ")"
		}
		cells = append(cells, []string{name, s.Show, short(s.Now, 44), short(s.When, 34), short(s.Style, 32), s.Each})
	}
	return columns(cells)
}

// SlotDetail is the data of view.slots for one slot: the slot, and all it could show.
type SlotDetail struct {
	Slot    view.Slot      `json:"slot"`
	JSON    map[string]any `json:"json"`
	Options []view.Option  `json:"options"`
}

// Table is the text the CLI prints.
func (s SlotDetail) Table() string {
	var rows [][]string
	for _, row := range [][]string{
		{"slot", s.Slot.Address}, {"drawn as", s.Slot.Show}, {"shows", s.Slot.Now}, {"when", s.Slot.When},
		{"style", s.Slot.Style}, {"for each", s.Slot.Each}, {"on", s.Slot.On},
	} {
		if row[1] != "" {
			rows = append(rows, row)
		}
	}
	return columns(rows) + "\n" + optionLines(s.Options)
}

// optionLines groups what a slot could show: a line for the properties, one for each
// reference, and one for the @values.
func optionLines(options []view.Option) string {
	var heads []string
	lines := map[string][]string{}
	for _, o := range options {
		head, name := "properties", o.Path
		switch o.Group {
		case "value":
			head = "values"
		case "reference":
			ref, last, _ := strings.Cut(o.Path, ".")
			head, name = ref+". ("+o.Of+")", last
		}
		if !slices.Contains(heads, head) {
			heads = append(heads, head)
		}
		lines[head] = append(lines[head], name)
	}
	var b strings.Builder
	b.WriteString("It can show:\n")
	wide := 0
	for _, head := range heads {
		wide = max(wide, runewidth.StringWidth(head))
	}
	for _, head := range heads {
		fmt.Fprintf(&b, "  %s  %s\n", runewidth.FillRight(head, wide), strings.Join(lines[head], ", "))
	}
	return b.String()
}

// viewSlots is the list of slots, or one slot with its options.
func (d *Dispatcher) viewSlots(ctx context.Context, actionID string, rec domain.Record, slot string) (Result, error) {
	lib, err := d.viewLibrary(ctx)
	if err != nil {
		return Result{}, err
	}
	slots, err := view.Slots(rec, lib.View)
	if err != nil {
		return Result{}, err
	}
	about := cmp.Or(slot, view.Whole)
	options, err := view.Options(rec, about, lib)
	if err != nil {
		return Result{}, d.inUsedView(ctx, rec, err)
	}
	report := view.Check(rec, lib)
	var warnings []string
	for _, f := range report.Problems() {
		warnings = append(warnings, f.String())
	}
	if slot == "" {
		return Result{
			ActionID: actionID, Data: slotList{Slots: slots, Options: options}, Warnings: warnings,
			Message: fmt.Sprintf("Change one: bright view set %s --slot SLOT --value PROPERTY (or --text, --parts, --use). What one slot can show: bright view slots %s --slot SLOT", rec.ID, rec.ID),
		}, nil
	}
	l, err := view.ReadLayout(rec.Props["layout"])
	if err != nil {
		return Result{}, err
	}
	at, err := l.Address(slot)
	if err != nil {
		return Result{}, err
	}
	i := slices.IndexFunc(slots, func(s view.Slot) bool { return !s.Used && s.Address == at })
	one := slots[i]
	one.Depth = 0
	return Result{
		ActionID: actionID, Data: SlotDetail{Slot: one, JSON: one.Node(), Options: options}, Warnings: append(warnings, report.NotesOn(at)...),
		Message: "Drawn with: " + strings.Join(view.Components(), ", ") + "\nStyle: " + view.StyleHelp(),
	}, nil
}

// slotList is every slot of a view, and what its outermost ones could show.
type slotList struct {
	Slots   slotRows      `json:"slots"`
	Options []view.Option `json:"options"`
}

// Table is the text the CLI prints.
func (l slotList) Table() string {
	var props []view.Option
	for _, o := range l.Options {
		if o.Group != "reference" {
			props = append(props, o)
			continue
		}
		if name, _, _ := strings.Cut(o.Path, "."); !slices.ContainsFunc(props, func(p view.Option) bool { return p.Path == name+".title" && p.Group == "reference" }) {
			props = append(props, view.Option{Path: name + ".title", Group: "reference", Of: o.Of})
		}
	}
	return l.Slots.Table() + "\n" + strings.Replace(optionLines(props), "It can show:", "A slot can show:", 1)
}

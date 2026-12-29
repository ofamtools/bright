package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/view"
)

// useView sets which view draws a noun's records in one shape.
func (d *Dispatcher) useView(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	kind, id := strArg(args, "kind"), strArg(args, "view")
	shape := strArg(args, "shape")
	if shape == "" {
		shape = "show"
	}
	if kind == "" || id == "" {
		return Result{}, errors.New("kind and view are required: the noun, and the view that draws its records")
	}
	noun, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return Result{}, fmt.Errorf("noun %q: %w", kind, err)
	}
	view, err := d.store.Get(ctx, domain.Ref{Kind: "view", ID: id})
	if err != nil {
		return Result{}, fmt.Errorf("view %q: %w", id, err)
	}
	views := map[string]any{}
	if have, ok := noun.Props["views"].(map[string]any); ok {
		views = maps.Clone(have)
	}
	views[shape] = id
	patch := map[string]any{"views": views}
	if shape == "show" {
		patch["showView"] = id
	}
	rec, err := d.store.Patch(ctx, noun.Ref(), patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s pages now use %s", kind, shape, view.Title()), Done: rec}, nil
}

// ViewFor is the ID of the view that view.open means: the given one, or the one that draws
// the records of a noun in a shape.
func (d *Dispatcher) ViewFor(ctx context.Context, args map[string]any) (string, error) {
	if id := strArg(args, "view"); id != "" {
		return id, nil
	}
	kind, shape := strArg(args, "kind"), cmp.Or(strArg(args, "shape"), "show")
	if kind == "" {
		return "", errors.New("which view? Give a noun, such as bright view open --kind turn --shape card. In a window, g E opens the view of what is in front")
	}
	lib, err := d.viewLibrary(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(lib.Schemas(), func(sc domain.NounSchema) bool { return sc.Kind == kind })
	if i < 0 {
		return "", fmt.Errorf("there is no noun %q", kind)
	}
	views := lib.Schemas()[i].Views
	if id := views[shape]; id != "" {
		return id, nil
	}
	if _, ok := lib.View("record." + shape); ok {
		return "record." + shape, nil
	}
	return "", fmt.Errorf("no view draws a %s in the shape %q. Possible: %s", kind, shape,
		strings.Join(slices.Compact(slices.Sorted(maps.Keys(withShapes(views)))), ", "))
}

// withShapes adds the shapes that every noun has.
func withShapes(views map[string]string) map[string]string {
	out := map[string]string{"show": "", "dots": ""}
	maps.Copy(out, views)
	return out
}

func (d *Dispatcher) dispatchViewAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "view.list":
		return d.listViews(ctx, actionID)
	case "view.apply":
		return d.applyView(ctx, actionID, args)
	case "view.open":
		id, err := d.ViewFor(ctx, args)
		if err != nil {
			return Result{}, err
		}
		args = map[string]any{"view": id}
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "view", ID: strArg(args, "view")})
	if err != nil {
		return Result{}, fmt.Errorf("view %q: %w. bright view list names them", strArg(args, "view"), err)
	}
	slot := strArg(args, "slot")
	switch actionID {
	case "view.slots", "view.open":
		return d.viewSlots(ctx, actionID, rec, slot)
	case "view.export":
		return Result{ActionID: actionID, Message: strings.TrimSuffix(exportView(rec), "\n")}, nil
	case "view.edit":
		return d.editInTerminal(ctx, actionID, rec)
	case "view.reset":
		return d.resetView(ctx, actionID, rec, slot)
	case "view.set":
		return d.setSlots(ctx, actionID, rec, args)
	}
	to := view.Target{Into: strArg(args, "into"), Before: strArg(args, "before"), After: strArg(args, "after")}
	if actionID != "view.add_slot" && slot == "" {
		return Result{}, errors.New("which slot? bright view slots " + rec.ID + " names them")
	}
	return d.changeLayout(ctx, actionID, rec, func(l view.Layout) (string, string, error) {
		switch actionID {
		case "view.add_slot":
			node, clear, err := slotContent(args)
			if err != nil || len(clear) > 0 || len(node) == 0 {
				return "", "", cmp.Or(err, errors.New("say what the new slot shows: --value, --text, --parts or --use"))
			}
			if style, ok := node["style"].(map[string]any); ok {
				maps.DeleteFunc(style, func(_ string, v any) bool { return v == nil })
			}
			at, err := l.Add(to, node)
			return at, "added " + at, err
		case "view.move_slot":
			if to == (view.Target{}) {
				return "", "", errors.New("where to? Give --before, --after or --into another slot")
			}
			at, err := l.Move(slot, to)
			did := "moved " + slot
			if at != slot {
				did += ", now " + at
			}
			return at, did, err
		}
		_, err := l.Remove(slot)
		return "", "removed " + slot, err
	})
}

// changeLayout changes a copy of the view's layout and saves it, unless the view changed in
// the meantime. edit returns the slot it is about, or "" for none, and what it did.
func (d *Dispatcher) changeLayout(ctx context.Context, actionID string, rec domain.Record, edit func(view.Layout) (address, did string, err error)) (Result, error) {
	l, err := view.ReadLayout(rec.Props["layout"])
	if err != nil {
		return Result{}, fmt.Errorf("view %s: %w. view.edit or view.reset repairs it", rec.ID, err)
	}
	address, did, err := edit(l)
	if err != nil {
		return Result{}, d.inUsedView(ctx, rec, err)
	}
	after, err := d.saveView(ctx, rec, catalog.ViewMark(rec.Props), map[string]any{"layout": l.JSON()})
	if err != nil {
		return Result{}, err
	}
	res := Result{ActionID: actionID, Message: rec.ID + ": " + did, Done: after.Ref()}
	lib, err := d.viewLibrary(ctx)
	if err != nil || address == "" {
		return res, err
	}
	slots, _ := view.Slots(after, lib.View)
	for _, s := range slots {
		if !s.Used && s.Address == address {
			res.Done = s
		}
	}
	res.Warnings = view.Check(after, lib).NotesOn(address)
	return res, nil
}

var errViewChanged = errors.New("the view has changed in the meantime, so nothing was overwritten")

// saveView writes to a view that still has this mark. An empty mark is not compared.
func (d *Dispatcher) saveView(ctx context.Context, rec domain.Record, mark string, patch map[string]any) (domain.Record, error) {
	return d.store.PatchIf(ctx, rec.Ref(), patch, func(now domain.Record) error {
		if mark != "" && catalog.ViewMark(now.Props) != mark {
			return errViewChanged
		}
		return nil
	})
}

// inUsedView adds to "there is no such slot" that a view which this one uses has it.
func (d *Dispatcher) inUsedView(ctx context.Context, rec domain.Record, cause error) error {
	var missing view.NoSlot
	if !errors.As(cause, &missing) {
		return cause
	}
	lib, err := d.viewLibrary(ctx)
	if err != nil {
		return cause
	}
	slots, _ := view.Slots(rec, lib.View)
	for _, s := range slots {
		if s.Used && (s.Address == missing.Address() || s.View+"."+s.Address == missing.Address()) {
			return fmt.Errorf("the slot %s is in the view %s, which %s uses. Change it there: bright view set %s --slot %s ... It then changes in every place that uses %s: %s",
				s.Address, s.View, rec.ID, s.View, s.Address, s.View, strings.Join(d.viewPlaces(ctx, lib, s.View), ", "))
		}
	}
	return cause
}

// setSlots changes one slot with the parameters, or several with slot=value.
func (d *Dispatcher) setSlots(ctx context.Context, actionID string, rec domain.Record, args map[string]any) (Result, error) {
	slot := strArg(args, "slot")
	several := maps.Clone(jsonMapArg(args, "props"))
	if several == nil {
		several = map[string]any{}
	}
	if raw := strArg(args, "props"); raw != "" && len(several) == 0 {
		return Result{}, errors.New(`props must be an object such as {"title": "response"}`)
	}
	change, clear, err := slotContent(args)
	if slot == "" {
		// Without a slot, "text=response" is the slot called text.
		for _, k := range append(slices.Clone(contentKeys), "clear") {
			if v := strArg(args, k); v != "" {
				several[k] = v
			}
		}
		change, clear, err = nil, nil, nil
	}
	if err != nil {
		return Result{}, err
	}
	if len(change)+len(clear)+len(several) == 0 {
		return Result{}, fmt.Errorf("say which slot and what it shows: bright view set %s --slot title --value title, or title=title. bright view slots %s names the slots", rec.ID, rec.ID)
	}
	return d.changeLayout(ctx, actionID, rec, func(l view.Layout) (string, string, error) {
		var did []string
		about := ""
		one := func(address string, change map[string]any, clear []string) error {
			place, err := l.Place(address)
			if err != nil {
				return err
			}
			before, _ := l.Node(place)
			gone, err := l.Set(place, change, clear)
			if err != nil {
				return err
			}
			full, err := l.Address(place)
			if err != nil {
				return err
			}
			after, _ := l.Node(place)
			line := full + " " + slotChange(before, after)
			if len(gone) > 0 {
				line += " (taken off: " + strings.Join(gone, ", ") + ")"
			}
			did, about = append(did, line), full
			return nil
		}
		if slot != "" {
			if err := one(slot, change, clear); err != nil {
				return "", "", err
			}
		}
		for _, address := range slices.Sorted(maps.Keys(several)) {
			change, ok := several[address].(map[string]any)
			if !ok {
				change = map[string]any{"value": view.Paths(domain.FormatValue(several[address]))}
				if text := domain.FormatValue(several[address]); strings.Contains(text, "{") {
					change = map[string]any{"text": text}
				}
			}
			if err := one(address, change, nil); err != nil {
				return "", "", err
			}
		}
		if len(did) > 1 {
			about = view.Whole
		}
		return about, strings.Join(did, "\n  "), nil
	})
}

// slotChange says in a few words what a slot was and is.
func slotChange(before, after map[string]any) string {
	was, is := view.ReadSlot(before), view.ReadSlot(after)
	var out []string
	for _, part := range []struct{ name, was, is string }{
		{"shows", was.Now, is.Now}, {"drawn as", was.Show, is.Show}, {"when", was.When, is.When},
		{"each", was.Each, is.Each}, {"style", was.Style, is.Style}, {"on", was.On, is.On}, {"name", was.Name, is.Name},
	} {
		if part.was != part.is {
			out = append(out, fmt.Sprintf("%s %s (was %s)", part.name, cmp.Or(part.is, "nothing"), cmp.Or(part.was, "nothing")))
		}
	}
	switch {
	case len(out) > 0:
		return strings.Join(out, ", ")
	case reflect.DeepEqual(before, after):
		return "is as it was"
	}
	return "is changed, but still has " + is.Now // the same number of other parts
}

var contentKeys = []string{"name", "show", "value", "text", "use", "when", "each", "style", "on", "parts"}

// slotContent reads the parameters that say what a slot is.
func slotContent(args map[string]any) (change map[string]any, clear []string, err error) {
	change = map[string]any{}
	for _, k := range contentKeys {
		raw, given := args[k]
		if !given || raw == nil {
			continue
		}
		text, isText := raw.(string)
		switch k {
		case "value":
			if isText {
				raw = view.Paths(text)
			}
		case "style":
			if isText && !strings.HasPrefix(strings.TrimSpace(text), "{") {
				raw = view.ParseStyle(text)
				break
			}
			fallthrough
		case "each", "on", "parts":
			if !isText {
				break
			}
			if k == "each" && !strings.HasPrefix(strings.TrimSpace(text), "{") {
				raw = map[string]any{"of": text}
				break
			}
			raw = nil
			if err := json.Unmarshal([]byte(text), &raw); err != nil {
				return nil, nil, fmt.Errorf("%s is not JSON: %w", k, err)
			}
		default:
			raw = domain.FormatValue(raw)
		}
		change[k] = raw
	}
	for _, k := range strings.Split(strArg(args, "clear"), ",") {
		if k = strings.TrimSpace(k); k != "" {
			clear = append(clear, k)
		}
	}
	return change, clear, nil
}

// builtinView is the view that ships with bright under this ID.
func builtinView(id string) (catalog.BuiltinView, bool) {
	i := slices.IndexFunc(catalog.BuiltinViews(), func(v catalog.BuiltinView) bool { return v.ID == id })
	if i < 0 {
		return catalog.BuiltinView{}, false
	}
	return catalog.BuiltinViews()[i], true
}

// viewContent is what a view says, besides what any record has.
var viewContent = []string{"title", "noun", "shape", "description", "template", "layout"}

func (d *Dispatcher) resetView(ctx context.Context, actionID string, rec domain.Record, slot string) (Result, error) {
	builtin, ok := builtinView(rec.ID)
	if !ok {
		return Result{}, fmt.Errorf("%s is your own view: there is no built-in one to go back to. Its history has every earlier state", rec.ID)
	}
	from, err := view.ReadLayout(builtin.Props()["layout"])
	if err != nil {
		return Result{}, err
	}
	if slot != "" {
		return d.changeLayout(ctx, actionID, rec, func(l view.Layout) (string, string, error) {
			if err := l.Restore(slot, from); err != nil {
				return "", "", err
			}
			at, err := l.Address(slot)
			return at, slot + " is as it came", err
		})
	}
	patch := map[string]any{"builtin": true, "seeded": builtin.Mark()}
	for _, k := range viewContent {
		patch[k] = builtin.Props()[k]
	}
	after, err := d.store.Patch(ctx, rec.Ref(), patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: rec.ID + " is as it came", Done: after.Ref()}, nil
}

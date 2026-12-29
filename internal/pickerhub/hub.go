package pickerhub

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

// Host is what a window lends to the hub: what there is, and what can be done.
type Host struct {
	Schemas  func() []domain.NounSchema
	Count    func(kind string) int
	Record   func(domain.Ref) (domain.Record, bool)
	Records  func(domain.Query) []domain.Record
	Actions  func() []catalog.ActionSpec
	Spec     func(actionID string) (catalog.ActionSpec, bool)
	Keys     func() map[string]string // the key of each action
	Pages    func() []page.PageTarget
	Fields   func(domain.Record) []form.Field
	Values   func(f form.Field, required bool) []picker.Item // what a property can be
	Register func(slot string) (domain.RegisterEntry, bool)

	Pick                                func(ask picker.Ask, nest, popOne bool, chosen func(picker.Item), keyed func(picker.Item, string))
	Form                                func(ask form.Ask, nest bool, submit func(map[string]any))
	Refresh, Close                      func()
	Started, Flat, Goto, Custom, Create func(name string)        // Started shows a new starting mode, Flat a list without nouns first
	Table                               func(noun int)           // the table of a noun, by its place in Schemas
	Home, Relate                        func(domain.Record)      // its page, the picker of what to relate it to
	Act                                 func(catalog.ActionSpec) // on the focus
	ActOn                               func(sp catalog.ActionSpec, rec domain.Record, ok bool)
	Yank                                func(slot string, rec domain.Record, ok bool)
	Ask, Bound                          func(actionID string, args map[string]any) // asks for what is missing, runs as the key does
	Do                                  func(actionID string, args map[string]any) error
}

// flatLists are the lists that can ask for the noun first.
var flatLists = []string{"palette", "actions", "help"}

// Hub opens the pickers.
type Hub struct{ host Host }

func New(host Host) Hub { return Hub{host: host} }

// Place is where the owner is when a picker action runs.
type Place struct {
	Overlay, PickerID, Title string
	Focused                  domain.Record
}

// row is one line of a picker and what choosing it does.
type row struct {
	item picker.Item
	do   func()
}

func line(id, label, badge, detail, color string, do func()) row {
	return row{picker.Item{ID: id, Label: label, Badge: badge, Detail: detail, Color: color}, do}
}

// Run carries out a picker action in the window.
func (h Hub) Run(ctx context.Context, st *store.Store, actionID string, args map[string]any, at Place) (string, error) {
	arg := func(name string) string { return domain.FormatValue(args[name]) }
	id, open, list := arg("id"), at.PickerID, ""
	if slices.Contains(flatLists, at.Overlay) {
		open, list = "picker."+at.Overlay, at.Overlay
	}
	switch {
	case actionID == pickPicker:
		return "", h.open("picker.pickers", "", false)
	case actionID == toggleNounView:
		h.Nouns(cmp.Or(arg("scope"), list, "palette"))
	case actionID == cycleStartMode:
		if at.Focused.Kind == "picker" && (id == "" || id == at.Focused.ID) { // the key fills in the focus, but the open picker is meant
			id = cmp.Or(open, at.Focused.ID)
		}
		rec, msg, err := Change(ctx, st, actionID, at.Title, map[string]any{"id": cmp.Or(id, open), "mode": arg("mode")})
		if err == nil && rec.ID == at.PickerID {
			h.host.Started(rec.StringProp("startMode"))
		}
		return msg, err
	case arg("targetKind") != "" && (id == "" || arg("section") != ""):
		h.section(arg("targetKind"), arg("section"), false)
	case arg("section") != "":
		h.Nouns(arg("section"))
	default:
		return "", h.open(cmp.Or(id, "picker.nouns"), arg("targetKind"), false)
	}
	return "", nil
}

// open shows a picker record. kind is the noun to use when the record names none.
func (h Hub) open(id, kind string, nested bool) error {
	rec, ok := h.host.Record(pickerRef(id))
	if !ok {
		return fmt.Errorf("there is no picker %q", id)
	}
	kind = cmp.Or(rec.StringProp("targetKind"), kind)
	switch what := cmp.Or(rec.StringProp("pickerKind"), "custom"); {
	case what == "pickers":
		h.list("pickers", subject{rec: rec}, nested)
	case kind == "" && slices.Contains(flatLists, what):
		h.host.Close()
		h.host.Flat(what)
	case what == "nouns" || kind == "" && (what == "noun_hub" || what == "custom"):
		h.nouns("", id, nested)
	case kind == "":
		h.nouns(what, id, nested)
	case what == "records" || what == "custom":
		h.records(kind, id, nested)
	default:
		h.section(kind, strings.TrimPrefix(what, "noun_hub"), nested)
	}
	return nil
}

// show opens a list. Its rows drill, so the lists below stay until a row leaves them.
func (h Hub) show(ask picker.Ask, rows func() []row) {
	ask.Reload = func() (items []picker.Item) {
		for _, r := range rows() {
			items = append(items, r.item)
		}
		return items
	}
	ask.Items, ask.Insert, ask.CanDrill = ask.Reload(), true, !ask.KeepOpen
	h.host.Pick(ask, ask.HasParent, false, func(it picker.Item) {
		all := rows()
		if at := slices.IndexFunc(all, func(r row) bool { return r.item.ID == it.ID }); at >= 0 {
			all[at].do()
		}
	}, nil)
}

// leave closes the pickers and then does something.
func (h Hub) leave(do func()) func() { return func() { h.host.Close(); do() } }

// Nouns is the list of all nouns. scope is what choosing one opens: its hub, or one section.
func (h Hub) Nouns(scope string) { h.nouns(scope, "", false) }

func (h Hub) nouns(scope, id string, nested bool) {
	list := "nouns"
	if scope != "" {
		list = "nouns_for"
	}
	h.list(list, subject{prop: scope, rec: domain.Record{Kind: "picker", ID: cmp.Or(id, "picker."+cmp.Or(scope, "nouns"))}}, nested)
}

func (h Hub) nounRows(s subject) (out []row) {
	for _, sc := range slices.SortedStableFunc(slices.Values(h.host.Schemas()), func(a, b domain.NounSchema) int { return strings.Compare(plural(a), plural(b)) }) {
		out = append(out, line(sc.Kind, name(sc), fmt.Sprintf("%s · %d", sc.Kind, h.host.Count(sc.Kind)), sc.Description, sc.Color, func() { h.section(sc.Kind, s.prop, true) }))
	}
	return out
}

func plural(sc domain.NounSchema) string { return cmp.Or(sc.Plural, sc.Kind) }
func name(sc domain.NounSchema) string   { return cmp.Or(sc.Icon, "◆") + " " + plural(sc) }

func (h Hub) schema(kind string) domain.NounSchema {
	if at := h.placeOf(kind); at >= 0 {
		return h.host.Schemas()[at]
	}
	return domain.NounSchema{Kind: kind}
}

func (h Hub) placeOf(kind string) int {
	return slices.IndexFunc(h.host.Schemas(), func(sc domain.NounSchema) bool { return sc.Kind == kind })
}

// section opens one part of a noun, or its hub.
func (h Hub) section(kind, section string, nested bool) {
	noun, _ := h.host.Record(domain.Ref{Kind: "noun", ID: kind})
	switch section {
	case "list":
		h.leave(func() { h.goTo(h.home(kind), kind) })()
	case "records":
		h.records(kind, "picker.records", nested)
	default:
		h.list(cmp.Or(section, "hub"), subject{kind: kind, rec: noun}, nested)
	}
}

func (h Hub) goTo(place, kind string) {
	if id, custom := strings.CutPrefix(place, domain.HomeCustomPrefix); custom {
		h.host.Custom(id)
	} else if place == dataPage {
		h.host.Table(h.placeOf(kind))
	} else {
		h.host.Goto(place)
	}
}

// records lists the records of a noun as the picker record id says. Choosing one asks what to do
// with it, opens the next picker, or opens the record.
func (h Hub) records(kind, id string, nested bool) {
	conf, ok := h.host.Record(pickerRef(id))
	drill, next := !ok || conf.BoolProp("canDrill"), conf.StringProp("nextPicker")
	q := domain.QueryFromRecord(domain.Record{Props: asMap(conf.Props["query"])}) // written as a query record is
	if q.Kind = kind; q.SortBy == "" {
		q.SortBy, q.Desc = "updatedAt", true
	}
	ask := picker.Ask{PickerID: id, Title: name(h.schema(kind)) + " — " + cmp.Or(conf.StringProp("title"), "Records"), Hint: cmp.Or(conf.StringProp("hint"), "Choose a record"),
		HasParent: nested, CreateKinds: []string{kind}, KeepOpen: conf.BoolProp("keepOpen") && !drill && next == ""}
	h.show(ask, func() []row {
		return h.recordRows(q, "", func(rec domain.Record) {
			if next != "" && next != "picker.record_actions" && next != id {
				_ = h.open(next, kind, true)
			} else if next != "" || drill {
				h.list("record", subject{kind: kind, rec: rec}, true)
			} else {
				if !ask.KeepOpen {
					h.host.Close()
				}
				h.host.Bound("record.show", target(rec))
			}
		})
	})
}

// recordRows are records with one of their properties next to them, or with their status.
func (h Hub) recordRows(q domain.Query, prop string, chosen func(domain.Record)) (out []row) {
	sc := h.schema(q.Kind)
	for _, rec := range h.host.Records(q) {
		badge := short(cmp.Or(rec.StringProp(cmp.Or(prop, "status")), rec.StringProp(cmp.Or(prop, q.Kind+"Status"))))
		out = append(out, line(rec.ID, cmp.Or(rec.Label(sc.EffectiveLabelProp()), rec.Title()), badge, short(rec.StringProp("description")), sc.Color, func() { chosen(rec) }))
	}
	return out
}

func target(rec domain.Record) map[string]any { return map[string]any{"kind": rec.Kind, "id": rec.ID} }

// short is a value on one line.
func short(s string) string { return render.Truncate(strings.Join(strings.Fields(s), " "), 60) }

// asMap and asJSON read a JSON property, also when it was saved as text.
func asMap(v any) (out map[string]any) {
	_ = json.Unmarshal([]byte(asJSON(v)), &out)
	return out
}

func asJSON(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

package pickerhub

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

// menus.json holds every list of the hub: its title, its picker record, its fixed rows, and what
// choosing a record does when it lists records (pick). fill puts values in place of ${name}.
//
//go:embed menus.json
var menusJSON []byte

type menu struct {
	Picker, Title, Hint, Kind, Filter, Sort string // Filter is the property that names the noun
	Rows                                    []menuRow
	Pick                                    menuRow
}

// menuRow does what Does says (see does), with With. When "home" is for nouns with a page, "flat" for lists that need no noun.
type menuRow struct{ ID, Label, Badge, Detail, Color, When, Does, With string }

var menus = func() (out map[string]menu) {
	if err := json.Unmarshal(menusJSON, &out); err != nil {
		panic("pickerhub: menus.json: " + err.Error())
	}
	return out
}()

// subject is what a list is about: a noun, or one record of it, and maybe one property or action
// (prop). For a noun rec is the record of the noun itself.
type subject struct {
	kind, prop string
	rec        domain.Record
}

func (h Hub) fill(text string, s subject) string {
	sc := h.schema(s.kind)
	known := map[string]string{"noun": name(sc), "icon": cmp.Or(sc.Icon, "◆"), "count": fmt.Sprint(h.host.Count(s.kind)), "propCount": fmt.Sprint(len(sc.Properties)),
		"home": h.home(s.kind), "property": s.prop, "kind": s.kind, "title": short(s.rec.Title())}
	return os.Expand(text, func(word string) string { return cmp.Or(known[word], short(s.rec.StringProp(word)), "—") })
}

// list opens a list of menus.json: its own rows, its records, and what found adds.
func (h Hub) list(name string, s subject, nested bool) {
	m := menus[name]
	ask := picker.Ask{PickerID: h.fill(m.Picker, s), Title: h.fill(m.Title, s), Hint: m.Hint, HasParent: nested}
	if m.Pick.Does != "" && m.Kind == "" {
		ask.CreateKinds = []string{s.kind}
	}
	h.show(ask, func() (rows []row) {
		if fresh, ok := h.host.Record(s.rec.Ref()); ok {
			s.rec = fresh
		}
		for _, r := range m.Rows {
			if r.When == "" || r.When == "home" && h.home(s.kind) != dataPage || r.When == "flat" && slices.Contains(flatLists, s.prop) {
				rows = append(rows, line(r.ID, h.fill(r.Label, s), h.fill(r.Badge, s), h.fill(r.Detail, s), r.Color, h.does(r, s)))
			}
		}
		if m.Pick.Does != "" {
			q := domain.Query{Kind: cmp.Or(m.Kind, s.kind), SortBy: cmp.Or(h.fill(m.Sort, s), "updatedAt"), Desc: m.Sort == ""}
			if m.Filter != "" {
				q.Filters = map[string]string{m.Filter: s.kind}
			}
			rows = append(rows, h.recordRows(q, h.fill(m.Pick.Badge, s), func(rec domain.Record) { h.does(m.Pick, subject{s.kind, s.prop, rec})() })...)
		}
		return append(rows, h.found(name, s)...)
	})
}

// does is what choosing a row does. The first ones leave the lists open.
func (h Hub) does(r menuRow, s subject) func() {
	with := h.fill(r.With, s)
	if stay := map[string]func(){
		"open":    func() { h.list(with, s, true) },
		"records": func() { h.records(s.kind, "picker.records", true) },
		"pickers": func() { h.records("picker", "picker.records", true) },
		"picker":  func() { _ = h.open(s.rec.ID, s.kind, true) },
		"set":     func() { h.set(s.rec, with, !s.rec.BoolProp(with)) },
		"do":      func() { _ = h.host.Do(with, target(s.rec)); h.host.Refresh() },
	}[r.Does]; stay != nil {
		return stay
	}
	spec, _ := h.host.Spec(with)
	return h.leave(map[string]func(){
		"act":       func() { h.host.ActOn(spec, s.rec, true) },
		"ask":       func() { h.host.Ask(with, target(s.rec)) },
		"bound":     func() { h.host.Bound(with, target(s.rec)) },
		"key":       func() { h.host.Bound(s.rec.StringProp("action"), asMap(s.rec.Props["args"])) },
		"goto":      func() { h.goTo(h.home(s.kind), s.kind) },
		"home":      func() { h.host.Home(s.rec) },
		"relate":    func() { h.host.Relate(s.rec) },
		"flat":      func() { h.host.Flat(s.prop) },
		"create":    func() { h.host.Create(s.kind) },
		"view":      func() { h.host.Ask("view.use", map[string]any{"kind": s.kind, "shape": "show", "view": s.rec.ID}) },
		"yank_name": func() { _ = h.host.Do("register.set", map[string]any{"text": s.prop, "label": s.prop}) },
	}[r.Does])
}

// found are the rows of a list that come from the catalog, the keys and the window.
func (h Hub) found(list string, s subject) []row {
	takes := func(sp catalog.ActionSpec) int {
		return slices.IndexFunc(sp.Params, func(p catalog.ParamSpec) bool { return p.TargetKind == s.kind })
	}
	of := func(sp catalog.ActionSpec) bool {
		return sp.Noun == s.kind || sp.Mode == "minor."+s.kind || sp.Noun == "record"
	}
	switch list {
	case "actions", "palette":
		return h.actionRows(of, func(sp catalog.ActionSpec) {
			needsOne := slices.ContainsFunc(sp.Params, func(p catalog.ParamSpec) bool { return p.Name == "id" && p.Required })
			if needsOne { // never the record that happens to have the focus below
				h.list("pick_act", subject{s.kind, sp.ID, s.rec}, true)
			} else if h.host.Close(); sp.ID == "record.create" {
				h.host.Create(s.kind)
			} else {
				h.host.Act(sp)
			}
		})
	case "on_it":
		return h.actionRows(func(sp catalog.ActionSpec) bool { return of(sp) || takes(sp) >= 0 && sp.Params[takes(sp)].Name == "id" },
			func(sp catalog.ActionSpec) { h.host.Close(); h.host.ActOn(sp, s.rec, true) })
	case "by_it": // the actions of other nouns that take the record as one of their values
		return h.actionRows(func(sp catalog.ActionSpec) bool { return sp.Noun != s.kind && takes(sp) >= 0 },
			func(sp catalog.ActionSpec) {
				h.host.Close()
				h.host.Ask(sp.ID, map[string]any{sp.Params[takes(sp)].Name: s.rec.ID})
			})
	}
	if rows := map[string]func(subject) []row{"nouns": h.nounRows, "nouns_for": h.nounRows, "bindings": h.bindingRows, "help": h.bindingRows,
		"pages": h.pageRows, "pickers": h.pickerRows, "props": h.propRows, "values": h.valueRows, "registers": h.registerRows}[list]; rows != nil {
		return rows(s)
	}
	return nil
}

// actionRows are the actions that fit, the ones for every record last.
func (h Hub) actionRows(fits func(catalog.ActionSpec) bool, run func(catalog.ActionSpec)) []row {
	keys, ranked := h.host.Keys(), map[bool][]row{}
	for _, sp := range h.host.Actions() {
		if forAll := sp.Noun == "record"; fits(sp) {
			ranked[forAll] = append(ranked[forAll], line(sp.ID, sp.Title, keys[sp.ID], sp.ID+" · "+sp.Description, "cyan", func() { run(sp) }))
		}
	}
	return append(ranked[false], ranked[true]...)
}

// home is the page that lists a noun, or the table of the Data page.
func (h Hub) home(kind string) string {
	noun, _ := h.host.Record(domain.Ref{Kind: "noun", ID: kind})
	return append(slices.DeleteFunc(strings.Fields(noun.OpensOn()), func(place string) bool {
		return place == domain.HomeShow || place == domain.HomeSelf || place == domain.HomeSource
	}), dataPage)[0]
}

// bindingRows are the keys of a noun: of its mode, of its actions, then those that work anywhere
// or on its page.
func (h Hub) bindingRows(s subject) []row {
	kind, home := s.kind, h.home(s.kind)
	var ranked [3][]row
	for _, rec := range h.host.Records(domain.Query{Kind: "binding", SortBy: "id"}) {
		mode, action, when := rec.StringProp("mode"), rec.StringProp("action"), rec.StringProp("when")
		at := slices.Index([]bool{mode == "minor."+kind, strings.HasPrefix(action, kind+"."), mode == "normal" && (when == "" || strings.Contains(when+" ", "page=="+home+" ") || strings.Contains(when+" ", "focusedKind=="+kind+" "))}, true)
		if at < 0 {
			continue
		}
		badge, color := cmp.Or(rec.StringProp("key"), "—"), "amber"
		if !rec.BoolProp("enabled") {
			badge, color = badge+" off", "muted"
		}
		ranked[at] = append(ranked[at], line(rec.ID, cmp.Or(rec.StringProp("label"), action), badge, strings.Trim(mode+" · "+action+" · "+when, " ·"), color, func() { h.list("binding", subject{kind: kind, rec: rec}, true) }))
	}
	return slices.Concat(ranked[0], ranked[1], ranked[2])
}

func (h Hub) pageRows(s subject) (out []row) {
	kind, home, sc := s.kind, h.home(s.kind), h.schema(s.kind)
	add := func(id, label, badge, detail, color string) {
		if id == home {
			badge = "home"
		}
		out = append(out, line(id, label, badge, detail, color, h.leave(func() { h.goTo(id, kind) })))
	}
	for _, t := range h.host.Pages() {
		if t.ID != dataPage && (t.ID == home || slices.Contains(t.Kinds, kind)) {
			add(t.ID, t.Icon+" "+t.Label, "", "Go to this page", t.Color)
		}
	}
	add(dataPage, "▤ Data Explorer", "table", "Every "+kind+" record in a table", "slate")
	for _, rec := range h.host.Records(domain.Query{Kind: "page", SortBy: "title"}) {
		// A page is about the noun when a block names it, or its title or summary does.
		words := strings.Fields(strings.ToLower(rec.Title() + " " + rec.StringProp("summary")))
		about := strings.Contains(asJSON(rec.Props["blocks"]), `"`+kind+`"`) || slices.Contains(words, kind) || slices.Contains(words, strings.ToLower(plural(sc)))
		if place := domain.HomeCustomPrefix + rec.ID; about || place == home {
			add(place, "◫ "+rec.Title(), "custom", rec.StringProp("summary"), "violet")
		}
	}
	return out
}

// pickerRows are all pickers there are. Choosing one opens it over this list.
func (h Hub) pickerRows(subject) (out []row) {
	fallback, _ := h.host.Record(pickerRef(defaultID))
	for _, rec := range h.host.Records(domain.Query{Kind: "picker", SortBy: "title"}) {
		kind := cmp.Or(rec.StringProp("pickerKind"), "custom")
		facts := []string{"noun " + cmp.Or(rec.StringProp("targetKind"), "any"), "starts " + StartMode(&rec, &fallback)}
		if about := short(rec.StringProp("description")); about != "" {
			facts = append(facts, about)
		}
		out = append(out, line(rec.ID, cmp.Or(rec.Title(), rec.ID), kind, strings.Join(facts, " · "), "cyan", func() { _ = h.open(rec.ID, "", true) }))
	}
	return out
}

func (h Hub) propRows(s subject) (out []row) {
	for _, p := range h.schema(s.kind).Properties {
		detail := slices.DeleteFunc([]string{p.Description, strings.Join(p.Options, ", "), p.TargetKind, domain.FormatValue(p.Default)}, func(t string) bool { return t == "" })
		out = append(out, line(p.Name, p.Name, string(p.Type), strings.Join(detail, " · "), "cyan", func() { h.list("property", subject{s.kind, p.Name, s.rec}, true) }))
	}
	return out
}

// valueRows are all properties of a record with their values, each to be changed right there.
func (h Hub) valueRows(s subject) (out []row) {
	rec, fields := s.rec, h.host.Fields(s.rec)
	for i, f := range fields {
		now, do := cmp.Or(short(domain.FormatValue(f.Value)), "—"), h.leave(func() { h.host.Form(form.Ask{Record: rec, Fields: fields, StartIdx: i}, false, nil) })
		if f.Type == domain.PropBool {
			do = func() { h.set(rec, f.Name, !domain.Truthy(f.Value)) }
		} else if f.Type == domain.PropEnum && len(f.Options) > 0 || f.Type == domain.PropRef && f.TargetKind != "" {
			ask := picker.Ask{PickerID: "picker.value", Title: f.Label + " — Value", Hint: "Now: " + now, Items: h.host.Values(f, false), Insert: true, HasParent: true}
			do = func() { h.host.Pick(ask, true, true, func(it picker.Item) { h.set(rec, f.Name, it.ID) }, nil) }
		}
		out = append(out, line(f.Name, f.Label, string(f.Type), now, "cyan", do))
	}
	return out
}

// set saves one property and shows it in the open list.
func (h Hub) set(rec domain.Record, prop string, v any) {
	_ = h.host.Do("record.set", map[string]any{"kind": rec.Kind, "id": rec.ID, "key": prop, "value": v})
	h.host.Refresh()
}

func (h Hub) registerRows(s subject) (out []row) {
	for _, slot := range strings.Split(domain.RegUnnamed+domain.RegYank+"abcdefghijklmnopqrstuvwxyz"+domain.RegClipboard+domain.RegAttachment, "") {
		held, _ := h.host.Register(slot)
		out = append(out, line(slot, domain.FormatRegisterName(slot)+"  "+domain.RegisterDescription(slot), "", cmp.Or(short(held.Preview()), "empty"), "amber", h.leave(func() { h.host.Yank(slot, s.rec, true) })))
	}
	return out
}

package view

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

// each lists what a node repeats for: the records a query finds, or something the record
// already has.
func (b *binder) each(of string, query map[string]any, from string, it item) []group {
	var groups []group
	switch of {
	case "":
		groups = []group{{items: b.found(query, from, it)}}
	case "properties":
		groups = []group{{items: b.properties(it.rec)}}
	case "linked":
		groups = b.linked(it.rec)
	case "nearby":
		groups = []group{{items: b.nearby(it.rec)}}
	case "history":
		groups = []group{{items: b.history(it.rec)}}
	case "tags":
		groups = []group{{items: b.tags(it.rec)}}
	case "projects":
		var items []item
		for _, proj := range b.src.Projects(it.rec.Ref()) {
			items = append(items, item{rec: proj, open: proj.Ref()})
		}
		groups = []group{{items: items}}
	case "links":
		groups = []group{{items: b.links(it.rec)}}
	case "lanes":
		groups = b.lanes(it.rec)
	case "slots":
		groups = []group{{items: b.slots(it.rec)}}
	case "dirty":
		groups = b.dirty(it.rec)
	case "release":
		groups = b.releases(it.rec)
	case "samples":
		groups = []group{{items: b.samples(it.rec)}}
	case "subagents":
		groups = []group{{items: b.subagents(it.rec)}}
	}
	for i := range groups {
		if groups[i].vars == nil {
			groups[i].vars = map[string]string{}
		}
	}
	return groups
}

// found runs a query in domain.Query's JSON form, with $id and $prop filled in from the
// record being drawn.
func (b *binder) found(query map[string]any, from string, it item) []item {
	raw, _ := json.Marshal(b.dollars(query, it))
	var q domain.Query
	if err := json.Unmarshal(raw, &q); err != nil || q.Kind == "" {
		b.fail("%s: each: %w", from, cmp.Or(err, errNoKind))
		return nil
	}
	var out []item
	for _, rec := range b.src.Find(q.Kind, q.Search) {
		if q.MatchesFilters(rec) {
			out = append(out, item{rec: rec, open: rec.Ref()})
		}
	}
	if q.SortBy != "" {
		slices.SortStableFunc(out, func(x, y item) int {
			c := inOrder(x.rec, y.rec, q.SortBy, q.Desc)
			return cmp.Or(c, x.rec.CreatedAt.Compare(y.rec.CreatedAt), cmp.Compare(x.rec.ID, y.rec.ID))
		})
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out
}

// inOrder compares two records by one property: times as times, two numbers as numbers,
// anything else as text. A record without the value (empty or 0) comes last either way.
func inOrder(x, y domain.Record, by string, desc bool) int {
	c := 0
	switch by {
	case "createdAt":
		c = x.CreatedAt.Compare(y.CreatedAt)
	case "updatedAt":
		c = x.UpdatedAt.Compare(y.UpdatedAt)
	default:
		a, b := plain(x, by), plain(y, by)
		na, errA := strconv.ParseFloat(a, 64)
		nb, errB := strconv.ParseFloat(b, 64)
		unsetA, unsetB := a == "" || (errA == nil && na == 0), b == "" || (errB == nil && nb == 0)
		switch {
		case unsetA || unsetB:
			if unsetA == unsetB {
				return 0
			}
			if unsetA {
				return 1
			}
			return -1
		case errA == nil && errB == nil:
			c = cmp.Compare(na, nb)
		default:
			c = cmp.Compare(a, b)
		}
	}
	if desc {
		return -c
	}
	return c
}

// properties is every property of the record: those its noun declares, in that order, then
// the rest by name, then id and kind. None is left out.
func (b *binder) properties(rec domain.Record) []item {
	if rec.Kind == "" || rec.ID == "" {
		return nil
	}
	var out []item
	seen := map[string]bool{}
	add := func(name string, raw any) {
		if seen[name] {
			return
		}
		seen[name] = true
		text := cmp.Or(domain.InLine(rec, name, domain.FormatValue(raw)), "—")
		it := item{rec: rec, prop: name, vars: map[string]string{"name": name}}
		if kind := b.target(rec.Kind, name); kind != "" {
			if id, ok := raw.(string); ok && strings.TrimSpace(id) != "" {
				if to := (domain.Ref{Kind: kind, ID: strings.TrimSpace(id)}); to != rec.Ref() {
					it.open, text = to, "↗ "+b.src.Label(to)
					it.vars["link"] = to.String()
				}
			}
		}
		it.vars["text"] = text
		out = append(out, it)
	}
	for _, ps := range b.schemas[rec.Kind].Properties {
		if raw, ok := rec.Props[ps.Name]; ok {
			add(ps.Name, raw)
		}
	}
	rest := make([]string, 0, len(rec.Props))
	for name := range rec.Props {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		add(name, rec.Props[name])
	}
	add("id", rec.ID)
	add("kind", rec.Kind)
	return out
}

// linked is the records one hop away, one group per noun.
func (b *binder) linked(rec domain.Record) []group {
	byKind := map[string][]item{}
	for _, n := range b.graphOf(rec).Direct {
		arrow := "→"
		if n.Direction == "in" {
			arrow = "←"
		}
		byKind[n.Record.Kind] = append(byKind[n.Record.Kind], item{
			rec: n.Record, open: n.Record.Ref(), vars: map[string]string{"edge": arrow + " " + n.Edge},
		})
	}
	var out []group
	for _, kind := range slices.Sorted(maps.Keys(byKind)) {
		items := byKind[kind]
		slices.SortStableFunc(items, func(a, b item) int {
			return cmp.Compare(linkedPriority(a.rec), linkedPriority(b.rec))
		})
		icon, color := b.src.Style(kind)
		plural := kind + "s"
		if sc, ok := b.schemas[kind]; ok && sc.Plural != "" {
			plural = sc.Plural
		}
		out = append(out, group{items: items, vars: map[string]string{"kind": kind, "plural": plural, "icon": icon, "color": color}})
	}
	return out
}

func linkedPriority(r domain.Record) int {
	if r.BoolProp("pinned") {
		return 0
	}
	if r.BoolProp("starred") {
		return 1
	}
	return 2
}

func (b *binder) nearby(rec domain.Record) []item {
	var out []item
	for _, n := range b.graphOf(rec).Indirect {
		icon, _ := b.src.Style(n.ViaRef.Kind)
		out = append(out, item{rec: n.Record, open: n.Record.Ref(), vars: map[string]string{"via": fmt.Sprintf("via %s %s", icon, n.ViaLabel)}})
	}
	return out
}

func (b *binder) history(rec domain.Record) []item {
	var out []item
	for _, cs := range b.graphOf(rec).History {
		names := make([]string, 0, len(cs.Changes))
		for _, fc := range cs.Changes {
			names = append(names, fc.Field)
		}
		vars := map[string]string{
			"seq": strconv.FormatInt(cs.Seq, 10), "time": render.Clock(cs.Timestamp), "event": cs.EventKind,
			"fields": cmp.Or(strings.Join(names, ", "), cs.Summary),
		}
		if cs.Undone {
			vars["undone"] = "true"
		}
		out = append(out, item{rec: rec, change: &cs, vars: vars})
	}
	return out
}

// tags is the record's tags, each with the colour of its tag record.
func (b *binder) tags(rec domain.Record) []item {
	names := rec.Tags()
	if len(names) == 0 {
		return nil
	}
	known := map[string]domain.Record{}
	for tg := range b.src.Records("tag") {
		if name := strings.ToLower(tg.StringProp("name")); known[name].ID == "" {
			known[name] = tg
		}
	}
	var out []item
	for _, name := range names {
		tg, ok := known[strings.ToLower(domain.NormalizeTagName(name))]
		if !ok {
			tg = domain.Record{Kind: "tag", ID: name, Props: map[string]any{"name": name}}
		}
		out = append(out, item{rec: tg, vars: map[string]string{"name": name, "color": cmp.Or(tg.StringProp("color"), "pink")}})
	}
	return out
}

// links is the record's linked records in dot order, each offering @edge, @live and @owner.
func (b *binder) links(rec domain.Record) []item {
	if ls, ok := underlying(b.src).(LinkSource); ok {
		raw := ls.Links(rec)
		out := make([]item, 0, len(raw))
		for _, l := range raw {
			spec := l.Spec
			vars := map[string]string{"edge": spec.Edge, "owner": rec.ID}
			if l.Live {
				vars["live"] = "true"
			}
			b.markDotBar(vars, l.Record.Kind, l.Live)
			out = append(out, item{rec: l.Record, open: spec.Ref, dot: &spec, vars: vars})
		}
		return out
	}
	var out []item
	for _, n := range b.graphOf(rec).Direct {
		vars := map[string]string{"edge": n.Edge, "owner": rec.ID}
		b.markDotBar(vars, n.Record.Kind, false)
		out = append(out, item{rec: n.Record, open: n.Record.Ref(), vars: vars})
	}
	return out
}

// markDotBar sets @dotbar when the noun of a linked record says that it is a dot. A noun
// without a schema is one.
func (b *binder) markDotBar(vars map[string]string, kind string, live bool) {
	if b.schemas[kind].InDotBar(live) {
		vars["dotbar"] = "true"
	}
}

type recordLinks interface {
	TrackedTasks(ref domain.Ref) []string
	LinkedTasks(ref domain.Ref) []string
}

// lanes is the record's lane trees (and runs) in fixed LaneForest order, grouped by root,
// each item offering @own, @root and @depth.
func (b *binder) lanes(rec domain.Record) []group {
	var raw []domain.LaneGroup
	if ls, ok := underlying(b.src).(LaneSource); ok {
		raw = ls.LaneGroups(rec)
	} else {
		if b.laneIdx == nil {
			forest := domain.BuildLaneForest(slices.Collect(b.src.Records("lane")))
			runs := slices.Collect(b.src.Records("run"))
			rl, hasLinks := underlying(b.src).(recordLinks)
			idx := domain.BuildLaneIndex(forest, runs, func(r domain.Record) []string {
				ids := []string{r.StringProp("taskId")}
				if hasLinks {
					ids = append(ids, rl.TrackedTasks(r.Ref())...)
					ids = append(ids, rl.LinkedTasks(r.Ref())...)
				}
				return ids
			})
			b.laneIdx = &idx
		}
		raw = b.laneIdx.Groups(rec.ID)
	}
	out := make([]group, 0, len(raw))
	for _, g := range raw {
		items := make([]item, 0, len(g.Items))
		for _, li := range g.Items {
			vars := map[string]string{"root": li.Root, "depth": strconv.Itoa(li.Depth)}
			if li.Own {
				vars["own"] = "true"
			}
			items = append(items, item{rec: li.Record, open: li.Record.Ref(), vars: vars})
		}
		out = append(out, group{items: items, vars: map[string]string{"root": g.Root}})
	}
	return out
}

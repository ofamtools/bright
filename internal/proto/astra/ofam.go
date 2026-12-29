package astra

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-edit/textedit"
)

//go:embed experience.json
var experience []byte

type noun map[string]string
type graph []noun

func (g graph) find(id string) int {
	return slices.IndexFunc(g, func(row noun) bool { return row["id"] == id })
}
func (g graph) titles() []string {
	var out []string
	for _, r := range g {
		out = append(out, r["title"])
	}
	return out
}
func (g graph) value(row noun, key string) string {
	if strings.HasPrefix(key, "@") {
		return g[g.find(row[key])]["title"]
	}
	return row[key]
}
func (row noun) fields() []string {
	var out []string
	for k := range row {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b string) int {
		rank := func(s string) int {
			i := slices.Index([]string{"title", "status", "owner", "note", "id", "kind"}, s)
			if i < 0 {
				return 6
			}
			return i
		}
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return out
}
func (row noun) links() []string {
	var out []string
	for _, k := range row.fields() {
		if strings.HasPrefix(k, "@") {
			out = append(out, k)
		}
	}
	return out
}
func decode[T any](raw []byte) T {
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		panic(err)
	}
	return result
}

func ofamSet() proto.Set {
	data := decode[map[string]json.RawMessage](experience)
	levels := decode[[]int](data["depth"])
	events := decode[[][]string](data["events"])
	var views []build
	for _, schema := range decode[[][]string](data["views"]) {
		views = append(views, func() proto.Component {
			return workspace(schema, decode[graph](data["records"]), levels, events)
		})
	}
	return set("tui-experiences-ofam", "Constellation", "Flat cards and tiny lane dots carry whole records, so one keystroke reaches their properties, actions and connections.", views...)
}

// The view row holds kind, title, blurb, layout, then the initial record IDs.
// References use @ labels and resolve through the same graph as these IDs.
func workspace(spec []string, g graph, levels []int, events [][]string) proto.Component {
	var units []int
	for _, id := range spec[4:] {
		units = append(units, g.find(id))
	}
	layout := spec[3]
	mode := "home"
	if layout == "menu" || layout == "properties" {
		mode = layout
	}
	pos, field, option := 0, 0, 0
	jump := -1
	filter := textedit.New("")
	input := textedit.New("")
	notice := ""
	beat := 0
	paused, rail := false, false
	previous := map[int]string{}
	visible := func() []int {
		if filter.Len() == 0 {
			return units
		}
		var ids []int
		var labels []string
		for _, id := range units {
			labels = append(labels, g[id]["title"])
		}
		for _, idx := range fuzzy(filter.String(), labels) {
			ids = append(ids, units[idx])
		}
		return ids
	}
	current := func() int {
		if jump >= 0 {
			return jump
		}
		return visible()[pos]
	}
	home := func() { mode = "home"; option = 0; input.Clear() }
	showProps := func() { home(); mode = "properties"; field = 0 }
	change := func() {
		id := current()
		row := g[id]
		if row["status"] == "done" {
			row["status"] = choose(previous[id] != "", previous[id], "active")
		} else {
			previous[id] = row["status"]
			row["status"] = "done"
		}
		notice = row["title"] + " · " + row["status"]
	}
	actions := func(row noun) ([]string, []func()) {
		labels := []string{choose(row["status"] == "done", "Reopen", "Mark done"), "Inspect all properties"}
		run := []func(){func() { change(); home() }, showProps}
		for _, k := range row.links() {
			id := g.find(row[k])
			labels = append(labels, "Go to "+g[id]["title"]+"   ·   "+k[1:])
			run = append(run, func() { jump = id; home(); notice = "" })
		}
		for i, k := range row.fields() {
			labels = append(labels, "Edit "+strings.TrimPrefix(k, "@"))
			run = append(run, func() {
				showProps()
				field = i
				mode = "edit"
				if !strings.HasPrefix(k, "@") {
					input.Set(row[k])
				}
			})
		}
		return labels, run
	}
	update := func(key, value string) {
		id := current()
		row := g[id]
		if value == "" {
			notice = "Enter a value before saving."
			return
		}
		if key == "id" {
			if other := g.find(value); other >= 0 && other != id {
				notice = "That ID is taken. Choose another."
				return
			}
			for _, other := range g {
				for _, link := range other.links() {
					if other[link] == row[key] {
						other[link] = value
					}
				}
			}
		}
		row[key] = value
		if key == "title" && filter.Len() > 0 && slices.Contains(units, id) {
			filter.Clear()
			pos = slices.Index(units, id)
		}
		notice = "Saved " + strings.TrimPrefix(key, "@") + " · " + g.value(row, key)
		mode = "properties"
		input.Clear()
		option = 0
	}
	paint := func(c canvas, p palette, w, h int) {
		ids := visible()
		if mode == "filter" || len(ids) == 0 {
			c.title(2, 1, p.Focus, "Find work")
			c.input(15, 1, w-18, p.Text, filter, mode == "filter")
			if len(ids) == 0 {
				c.line(3, 4, p.Amber, "Nothing matches · Esc clears the filter")
				return
			}
			drawTree(c, p, w, h, g, ids, units, levels, pos)
			return
		}
		row := g[current()]
		if mode == "home" && jump < 0 && (layout == "bands" || layout == "tree") {
			c.line(3, 1, p.Accent, choose(layout == "bands", "Bright    /    Release room", "Bright    /    Work outline"))
			done := 0
			for _, id := range ids {
				if g[id]["status"] == "done" {
					done++
				}
			}
			c.title(3, 3, p.Text, fmt.Sprintf("%d in view    ·    %d done", len(ids), done))
			c.line(33, 3, p.TextDim, choose(filter.Len() > 0, "Filter   "+filter.String(), fmt.Sprintf("%d links on selection", len(row.links()))))
		} else {
			c.line(3, 1, p.Accent, row["kind"]+"    /    "+row["owner"])
			c.title(3, 3, p.Text, row["title"])
		}
		c.line(3, h-2, p.TextDim, notice)
		if mode == "properties" || mode == "edit" {
			fields := row.fields()
			key := fields[field]
			if mode == "edit" {
				c.line(3, 5, p.Cyan, "Edit   /   "+strings.TrimPrefix(key, "@"))
				if strings.HasPrefix(key, "@") {
					choices(c, p, w, h, input, g.titles(), option)
					return
				}
				c.pick(2, 8, w-4, true).input(5, 8, w-8, p.Text, input, true)
				return
			}
			start := max(0, field-max(1, h-8)+1)
			for i, k := range fields {
				if i < start {
					continue
				}
				y := 6 + (i-start)*choose(h >= 27, 2, 1)
				if y >= h-2 {
					break
				}
				r := c.pick(2, y, min(w-4, 80), i == field)
				r.col(5, y, 14, p.TextDim, strings.TrimPrefix(k, "@"))
				r.line(21, y, choose(strings.HasPrefix(k, "@"), p.Cyan, p.Text), g.value(row, k))
			}
			return
		}
		if mode == "menu" {
			labels, _ := actions(row)
			choices(c, p, w, h, input, labels, option)
			return
		}
		switch {
		case jump >= 0 || layout == "brief" || layout == "properties" || layout == "menu":
			drawBrief(c, p, w, h, g, row)
		case layout == "tree":
			drawTree(c, p, w, h, g, ids, units, levels, pos)
		case layout == "bands":
			drawBands(c, p, w, h, g, ids, pos, rail)
		case layout == "signals":
			drawSignals(c, p, w, g, ids, pos, events, beat/8, paused || row["status"] == "done")
		}
	}
	keys := func() (b bindings) {
		reset := func() { filter.Clear(); pos = 0; home() }
		ids := visible()
		if mode == "filter" {
			b.input(filter, "title", func() { pos = 0 })
			if len(ids) > 0 {
				b.add("enter", "keep", home)
			}
			b.add("esc", "reset", reset)
			return
		}
		if len(ids) == 0 {
			b.add("esc", "reset", reset)
			return
		}
		row := g[current()]
		fields := row.fields()
		if mode == "menu" || mode == "edit" {
			b.input(input, choose(mode == "menu", "find", "value"), func() { option = 0; notice = "" })
			var labels []string
			var run []func()
			if mode == "menu" {
				labels, run = actions(row)
				b.add("esc", "close", home)
			} else {
				key := fields[field]
				b.add("esc", "cancel", func() { home(); mode = "properties"; notice = "" })
				if !strings.HasPrefix(key, "@") {
					b.add("enter", "save", func() { update(key, strings.TrimSpace(input.String())) })
					return
				}
				labels = g.titles()
				for _, n := range g {
					run = append(run, func() { update(key, n["id"]) })
				}
			}
			hits := fuzzy(input.String(), labels)
			b.move(&option, len(hits))
			if len(hits) > 0 {
				b.add("enter", "select", run[hits[option]])
			}
			return
		}
		if mode == "properties" {
			b.browse(&field, len(fields))
			b.add("enter", "edit", func() {
				notice = ""
				mode = "edit"
				key := fields[field]
				if !strings.HasPrefix(key, "@") {
					input.Set(row[key])
				}
			})
			b.add("esc/p", "close", home)
			return
		}
		if jump < 0 {
			b.browse(&pos, len(ids))
			if layout == "tree" {
				b.add("/", "filter", func() { mode = "filter"; notice = "" })
			}
			if layout == "signals" && row["status"] != "done" {
				b.add("space", choose(paused, "resume", "freeze"), toggle(&paused))
			}
			if layout == "bands" {
				b.add("tab", "relations", toggle(&rail))
			}
		}
		b.add("s", choose(row["status"] == "done", "reopen", "done"), change)
		b.add(".", "actions", func() { home(); notice = ""; mode = "menu" })
		b.add("p", "properties", func() { notice = ""; showProps() })
		switch {
		case jump >= 0:
			b.add("esc", "return", func() { jump = -1; notice = "" })
		case rail:
			b.add("esc", "collapse", toggle(&rail))
		case filter.Len() > 0:
			b.add("esc", "reset", reset)
		}
		return
	}
	return view{proto.Kind(spec[0]), spec[1], spec[2], paint, keys, func() bool {
		if layout != "signals" || paused || jump >= 0 || mode != "home" || g[current()]["status"] == "done" {
			return false
		}
		beat++
		return beat%8 == 0
	}}
}

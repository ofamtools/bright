package fable

import (
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-term/vt"
)

// Artifacts are everything the work left behind. Most of them are code files, because
// Bright saves the files agents work on: the list is where the shared filter earns its keep.

type wArtifact struct {
	title   string
	kind    string
	ftype   string
	project string
	tree    string
	pane    string
	state   string // of a changed file: uncommitted, staged, committed, reset or restored
	by      string
	mins    int
}

var artifactFacets = []string{"Kind", "State", "File type", "Project", "Worktree", "Pane"}

func artifactValues(a *wArtifact) []string {
	return []string{a.kind, a.state, a.ftype, a.project, a.tree, a.pane}
}

func worldArtifacts() []*wArtifact {
	var out []*wArtifact
	trees := []string{"proto/work-pages", "feat/store-worktree-nouns", "feat/tasks-lanes", "", "feat/drawer-trait", "", "spike/dag-node", ""}
	panes := []string{"work-pages", "store-nouns", "", "", "drawer-trait", "", "", ""}
	n := 0
	add := func(a wArtifact) {
		n++
		a.mins = 3 + (n*211)%2900
		out = append(out, &a)
	}
	dirs := []string{"internal/app", "internal/page/tasks", "internal/render", "internal/store", "internal/proto/fable", "internal/daemon",
		"internal/mux", "internal/dispatch", "internal/catalog", "internal/pipeline", "cmd/bright", "ochazuke/trait"}
	names := []string{"drawer", "lanes_layout", "segment_bar", "seed", "kit", "handshake", "pane", "worktree", "bindings", "retry",
		"main", "overlay", "hub", "outline", "theme", "schema", "world", "socket", "resize", "verbs",
		"builtins", "hooks", "setup", "focus", "list", "relations", "ledger", "upgrade", "viewport", "lane"}
	for i := 0; i < 357; i++ {
		d, name := dirs[i%len(dirs)], names[(i/len(dirs))%len(names)]
		a := wArtifact{kind: "Code files", ftype: "Go", project: "Bright", tree: trees[i%len(trees)], pane: panes[i%len(panes)]}
		switch {
		case i%5 == 3:
			a.title, a.ftype = d+"/"+name+"_test.go", "Go test"
		case i%23 == 7:
			a.title, a.ftype = d+"/"+name+".json", "JSON"
		default:
			a.title = d + "/" + name + ".go"
		}
		if d == "ochazuke/trait" {
			a.project = "Ochazuke"
		}
		add(a)
	}
	topics := []string{"Tasks lanes drawer", "Worktree and repo nouns", "Code review entries", "Handoffs", "One filter for every list",
		"Action history with notes", "Binding resolution", "Page packages", "Pipeline hooks", "Project colours", "Today mode"}
	forms := []string{"Design: ", "Plan: ", "Handoff: ", "Review: "}
	for i := 0; i < 41; i++ {
		a := wArtifact{title: forms[i%len(forms)] + topics[i%len(topics)], kind: "Documents", ftype: "Markdown", project: "Bright", tree: trees[(i*3)%len(trees)], pane: panes[(i*3)%len(panes)]}
		if i%4 == 0 {
			a.ftype = "HTML"
		}
		if i%6 == 5 {
			a.project, a.tree, a.pane = "", "", ""
		}
		add(a)
	}
	for i := 0; i < 12; i++ {
		add(wArtifact{title: "work-pages/" + itoa(1+i%8) + "-" + []string{"worktrees", "worktree-show", "repos", "bindings"}[i%4] + ".png", kind: "Images", ftype: "PNG", project: "Bright", tree: "proto/work-pages", pane: "work-pages"})
	}
	for i := 0; i < 23; i++ {
		title := "PR #" + itoa(300+i) + " on ofamtools/bright"
		if i%3 == 2 {
			title = "CI run " + itoa(4100+i*7) + ": gofmt, vet, test"
		}
		add(wArtifact{title: title, kind: "Links", ftype: "URL", project: onOff(i%7 == 6, "", "Bright"), tree: trees[i%len(trees)]})
	}
	for i := 0; i < 9; i++ {
		add(wArtifact{title: []string{"Release notes", "Questions for the owner", "Gate results", "Lane dossier", "Review checklist"}[i%5] + " " + itoa(i+1), kind: "Pages", ftype: "Page", project: "Bright", pane: panes[i%len(panes)]})
	}
	for i, title := range []string{
		"feat(tasks): lanes layout with shared column edges", "feat(tasks): the hub is a drawer over the list",
		"fix(tasks): lanes rows leave room for the inherited Today marker", "store: worktree gets done and merged props",
		"store: seed repo and worktree nouns", "dispatch: worktree.mark_done and worktree.mark_merged",
		"proto(work): worktrees list with a drawer", "proto(work): bindings panel with a resolve trace",
		"trait: drawer is an overlay with a width setting", "story: drawer keeps the list columns",
		"feat(panes): panes take the color of their project", "fix(mux): pane ids are checked against every pane",
		"feat(today): subtasks of a marked task are on Today too", "feat(sandbox): live key and hex inspector",
		"docs: 12 flagship noun mockups", "docs: 57-noun route matrix", "spike: ascii dag of lanes", "docs(changelog): v0.3.74",
	} {
		add(wArtifact{title: title, kind: "Commits", ftype: "Commit", project: onOff(i == 8 || i == 9, "Ochazuke", "Bright"), tree: trees[i%len(trees)]})
	}
	// Changed files stay on record with what became of them.
	changed := []wArtifact{
		{title: "internal/proto/fable/work_review.go", state: "uncommitted", by: "work-pages", tree: "proto/work-pages", pane: "work-pages"},
		{title: "internal/proto/fable/work_sandbox.go", state: "uncommitted", by: "work-pages", tree: "proto/work-pages", pane: "work-pages"},
		{title: "internal/proto/fable/work_test.go", state: "staged", by: "work-pages", tree: "proto/work-pages", pane: "work-pages"},
		{title: "internal/render/dag_layout.go", state: "reset", by: "you", tree: "spike/dag-node"},
		{title: "internal/render/dag.go", state: "uncommitted", by: "you", tree: "spike/dag-node"},
		{title: "internal/store/seed.go", state: "committed", by: "store-nouns", tree: "feat/store-worktree-nouns", pane: "store-nouns"},
		{title: "internal/dispatch/worktree.go", state: "committed", by: "store-nouns", tree: "feat/store-worktree-nouns", pane: "store-nouns"},
		{title: "internal/page/tasks/drawer.go", state: "committed", by: "tasks-lanes", tree: "feat/tasks-lanes"},
		{title: "internal/page/tasks/hub_old.go", state: "restored", by: "you", tree: "feat/tasks-lanes"},
		{title: "trait/drawer.go", state: "uncommitted", by: "drawer-trait", tree: "feat/drawer-trait", pane: "drawer-trait"},
	}
	for i, a := range changed {
		a.kind, a.ftype, a.project = "Changed files", "Go", onOff(a.tree == "feat/drawer-trait", "Ochazuke", "Bright")
		add(a)
		out[len(out)-1].mins = 4 + i*37
		if a.state == "reset" {
			out[len(out)-1].mins = 14 // the reset that History shows
		}
	}
	slices.SortStableFunc(out, func(a, b *wArtifact) int { return a.mins - b.mins })
	return out
}

// artifactList is the Artifacts page with the shared filter.
type artifactList struct {
	w      *world
	sel    sel
	g      bool
	pick   *filterPick
	query  *line
	typing bool
	drawer bool
}

func newArtifactList(w *world) *artifactList {
	return &artifactList{w: w, pick: newFilterPick(artifactFacets...), query: newLine("", 30)}
}

func (v *artifactList) name() string { return "Artifacts" }

func (v *artifactList) facets() [][]string {
	out := make([][]string, len(v.w.arts))
	for i, a := range v.w.arts {
		out[i] = artifactValues(a)
	}
	return out
}

func (v *artifactList) rows() []*wArtifact {
	var out []*wArtifact
	for _, a := range v.w.arts {
		if v.pick.shows(artifactValues(a)) && matches(v.query.text(), a.title, a.kind, a.tree, a.state) {
			out = append(out, a)
		}
	}
	return out
}

func (v *artifactList) hints() []proto.Hint {
	switch {
	case v.pick.isOpen():
		return v.pick.hints()
	case v.typing:
		return hints("type", "search", "enter", "keep", "esc", "clear")
	}
	h := hints("f", "filter", "j/k", "move", "enter", "drawer", "/", "search", "g g/G", "ends")
	if v.pick.narrowed() {
		h = append(h, hints("F", "show all")...)
	}
	if v.drawer || !v.query.empty() {
		h = append(h, hints("esc", "back")...)
	}
	return h
}

func (v *artifactList) handle(k keymap.Key) (bool, wref) {
	switch {
	case v.pick.isOpen():
		if v.pick.handle(k, v.facets()) {
			v.sel.set(0, 1)
		}
		return true, wref{}
	case v.typing:
		switch k.Name {
		case "esc":
			v.query.clear()
			v.typing = false
		case "enter":
			v.typing = false
		default:
			v.query.handle(k)
			v.sel.set(0, 1)
		}
		return true, wref{}
	}
	if listKeys(k, &v.sel, len(v.rows()), 20, &v.g) {
		return true, wref{}
	}
	switch k.Name {
	case "f":
		v.drawer = false
		v.pick.start()
	case "F":
		v.pick.showAll()
	case "/":
		v.typing = true
	case "enter":
		v.drawer = !v.drawer
	case "esc":
		switch {
		case v.drawer:
			v.drawer = false
		case !v.query.empty():
			v.query.clear()
		default:
			return false, wref{}
		}
	default:
		return false, wref{}
	}
	return true, wref{}
}

func (v *artifactList) tick(time.Time) bool { return false }

func (v *artifactList) draw(p pen) {
	c := p.c()
	facets := v.facets()
	rows := v.rows()
	y := 0
	if p.h() >= 9 {
		x := p.label(2, 0, "ARTIFACTS")
		x = p.put(x+2, 0, itoa(len(rows))+" of "+itoa(len(v.w.arts))+" shown", c.TextDim)
		if v.typing || !v.query.empty() {
			x = max(x+2, p.w()-34)
			x = p.put(x, 0, "/ ", c.Amber)
			v.query.draw(p, x, 0, p.w()-x-1, c.Text, v.typing, "name, kind, worktree or state")
		}
		if !v.pick.drawLine(p, 1, facets) {
			p.cell(2, 1, p.w()-3, "Nothing is hidden. f picks what to filter by: kind, state, file type, project, worktree or pane.", c.Muted)
		}
		y = 3
	}
	cols := fitColumns(3, p.w()-1, []column{
		{id: "title", head: "ARTIFACT"},
		{id: "kind", head: "KIND", w: 13, need: 50},
		{id: "type", head: "TYPE", w: 8, need: 104},
		{id: "project", head: "PROJECT", w: 10, need: 88},
		{id: "tree", head: "WORKTREE", w: 25, need: 128},
		{id: "pane", head: "PANE", w: 12, need: 156},
		{id: "state", head: "STATE", w: 23, need: 72},
		{id: "age", head: "AGE", w: 4, need: 40, right: true},
	})
	if p.h() >= 6 {
		p.heads(y, cols)
		y++
	}
	list := p.sub(0, y, p.w(), p.h()-y)
	if len(rows) == 0 {
		list.cellA(3, min(1, list.h()-1), list.w()-4, "Everything is hidden. F shows it all again.", c.Muted, italic)
	}
	from, to := v.sel.window(len(rows), list.h())
	for i := from; i < to && len(rows) > 0; i++ {
		drawArtifactRow(list, i-from, cols, v.w, rows[i], i == v.sel.at() && !v.pick.isOpen())
	}
	switch dw := drawerW(p.w()); {
	case v.pick.isOpen():
		v.pick.draw(list, facets)
	case v.drawer && dw > 0 && len(rows) > 0 && list.h() >= 4:
		a := rows[clamp(v.sel.at(), 0, len(rows)-1)]
		d := list.drawerPen(dw)
		d.cellA(0, 0, d.w(), a.title, c.Text, bold)
		drawLedger(d.sub(0, 2, d.w(), d.h()-2), artifactRows(a), -1, 12)
	}
}

func stateTone(state string) string {
	switch state {
	case "uncommitted":
		return "amber"
	case "staged":
		return "cyan"
	case "committed":
		return "emerald"
	case "reset":
		return "rose"
	case "restored":
		return "teal"
	}
	return ""
}

func drawArtifactRow(p pen, y int, cols []column, w *world, a *wArtifact, focused bool) {
	c := p.c()
	strip := vt.ColorDefault
	if a.kind != "Code files" {
		strip = p.tone(projectTone(w, a.project))
	}
	b := p.row(y, focused, strip)
	fg := c.Text
	if a.kind == "Code files" {
		fg = c.TextDim
	}
	title := colOf(cols, "title")
	b.cell(title.x, 0, title.w, a.title, fg)
	if col := colOf(cols, "kind"); col.w > 0 {
		b.cell(col.x, 0, col.w, a.kind, onOffColor(a.kind == "Code files", c.Muted, c.TextDim))
	}
	if col := colOf(cols, "type"); col.w > 0 {
		b.cell(col.x, 0, col.w, a.ftype, c.Muted)
	}
	if col := colOf(cols, "project"); col.w > 0 {
		if a.project == "" {
			b.badge(col.x, 0, "NONE", c.Bg, c.NoProject)
		} else {
			b.cell(col.x, 0, col.w, a.project, b.tone(projectTone(w, a.project)))
		}
	}
	if col := colOf(cols, "tree"); col.w > 0 {
		b.cell(col.x, 0, col.w, a.tree, c.TextDim)
	}
	if col := colOf(cols, "pane"); col.w > 0 {
		b.cell(col.x, 0, col.w, a.pane, c.TextDim)
	}
	if col := colOf(cols, "state"); col.w > 0 && a.state != "" {
		x := b.put(col.x, 0, a.state, b.tone(stateTone(a.state)))
		b.cell(x, 0, col.x+col.w-x, " · "+a.by, c.Muted)
	}
	if col := colOf(cols, "age"); col.w > 0 {
		b.right(col.x, 0, col.w, ago(a.mins), c.Muted)
	}
}

func artifactRows(a *wArtifact) []lrow {
	none := func(s, word string) lrow {
		if s == "" {
			return lrow{text: "no " + word}
		}
		return lrow{text: s, bold: true}
	}
	rows := section("KIND", 0, "", lrow{text: a.kind, bold: true, note: a.ftype})
	if a.state != "" {
		was := map[string]string{
			"uncommitted": "changed and not committed yet",
			"staged":      "changed and staged for the next commit",
			"committed":   "its changes are committed: the file is clean, the record stays",
			"reset":       "its changes were thrown away; a copy is kept and History restores it",
			"restored":    "it was reset, then restored from the kept copy",
		}[a.state]
		rows = append(rows, section("STATE", 0, "",
			lrow{glyph: "●", gtone: stateTone(a.state), text: a.state, bold: true, note: "by " + a.by + " · " + agoWords(a.mins) + ""},
			lrow{text: was})...)
	}
	rows = append(rows, section("PROJECT", 0, "", none(a.project, "project"))...)
	rows = append(rows, section("WORKTREE", 0, "", none(a.tree, "worktree"))...)
	rows = append(rows, section("PANE", 0, "", none(a.pane, "pane"))...)
	return append(rows, section("SAVED", 0, "", lrow{text: agoWords(a.mins) + ""})...)
}

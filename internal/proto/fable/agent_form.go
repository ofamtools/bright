package fable

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

const (
	scaffoldCheck = iota
	scaffoldRadio
	scaffoldText
	scaffoldGo
)

// scaffoldItem is one line of the skill's interactive checklist.
type scaffoldItem struct {
	kind               int
	group, label, desc string
	file               string
	on                 bool
	problem            string
}

func scaffoldItems() []scaffoldItem {
	check := func(group, label, desc, file string, on bool) scaffoldItem {
		return scaffoldItem{kind: scaffoldCheck, group: group, label: label, desc: desc, file: file, on: on}
	}
	radio := func(group, label, desc string, on bool) scaffoldItem {
		return scaffoldItem{kind: scaffoldRadio, group: group, label: label, desc: desc, on: on}
	}
	return []scaffoldItem{
		{kind: scaffoldText, group: "Project", label: "name"},
		check("Tools", "File Read", "offset and limit, detects images", "src/tools/file-read.ts", true),
		check("Tools", "File Edit", "search and replace with a diff check", "src/tools/file-edit.ts", true),
		check("Tools", "Grep/Search", "content search by regex", "src/tools/grep.ts", true),
		check("Tools", "Shell/Bash", "asks before every command", "src/tools/shell.ts", true),
		check("Tools", "Sub-agent Spawn", "delegate to child agents", "src/tools/sub-agent.ts", false),
		check("Tools", "Plan/Todo", "track multi-step progress", "src/tools/plan.ts", false),
		check("Modules", "Session Persistence", "JSONL append-only log", "src/session.ts", true),
		check("Modules", "ASCII Logo Banner", "block letters on startup", "src/banner.ts", false),
		check("Modules", "Context Compaction", "summarise older messages", "src/compaction.ts", false),
		check("Modules", "Slash Commands", "/model /new /help", "src/commands.ts", true),
		radio("Input style", "block", "full-width background box", true),
		radio("Input style", "bordered", "rules above and below", false),
		radio("Input style", "plain", "simple > prompt", false),
		radio("Tool display", "grouped", "bold labels, tree branches", true),
		radio("Tool display", "emoji", "per-call markers and timing", false),
		radio("Tool display", "minimal", "one-line summaries", false),
		radio("Tool display", "hidden", "no tool output", false),
		radio("Loader", "spinner", "braille dots", true),
		radio("Loader", "gradient", "scrolling shimmer", false),
		radio("Loader", "minimal", "trailing dots", false),
		{kind: scaffoldText, group: "Loader", label: "text"},
		{kind: scaffoldGo, group: "", label: "Generate project"},
	}
}

type agentForm struct {
	items []scaffoldItem
	sel   sel
	name  *line
	text  *line
	files []string
	shown int
	done  bool
	clock beat
}

func newAgentForm() *agentForm {
	return &agentForm{items: scaffoldItems(), name: newLine("bright-agent", 24), text: newLine("Working", 16)}
}

func (a *agentForm) field(i int) *line {
	if a.items[i].group == "Project" {
		return a.name
	}
	return a.text
}

// choice returns the index within its group of the selected radio.
func (a *agentForm) choice(group string) int {
	n := 0
	for _, it := range a.items {
		if it.group == group && it.kind == scaffoldRadio {
			if it.on {
				return n
			}
			n++
		}
	}
	return 0
}

func (a *agentForm) hints() []proto.Hint {
	if a.done {
		return hints("enter/esc", "back to the checklist")
	}
	h := hints("up/down", "move", "tab", "next section")
	switch a.items[a.sel.at()].kind {
	case scaffoldCheck:
		h = append(h, hints("space", "toggle")...)
	case scaffoldRadio:
		h = append(h, hints("space", "choose")...)
	case scaffoldText:
		h = append(h, hints("type", "edit")...)
	case scaffoldGo:
		return append(h, hints("enter", "generate")...)
	}
	return append(h, hints("ctrl+s", "generate")...)
}

func (a *agentForm) handle(k keymap.Key) bool {
	if a.done {
		if isKey(k, "enter", "esc") {
			a.done = false
			return true
		}
		return false
	}
	cur := &a.items[a.sel.at()]
	switch k.Name {
	case "up", "down":
		a.sel.move(step(k, false), len(a.items))
	case "tab", "backtab":
		d := 1
		if k.Name == "backtab" {
			d = -1
		}
		i := a.sel.at()
		for j := i + d; j >= 0 && j < len(a.items); j += d {
			if a.items[j].group != cur.group {
				i = j
				break
			}
		}
		for d < 0 && i > 0 && a.items[i-1].group == a.items[i].group {
			i--
		}
		a.sel.set(i, len(a.items))
	case "ctrl+s":
		a.submit()
	case "enter", "space":
		switch {
		case cur.kind == scaffoldCheck:
			cur.on = !cur.on
		case cur.kind == scaffoldRadio:
			for i := range a.items {
				if a.items[i].group == cur.group && a.items[i].kind == scaffoldRadio {
					a.items[i].on = false
				}
			}
			cur.on = true
		case cur.kind == scaffoldGo && k.Name == "enter":
			a.submit()
		case cur.kind == scaffoldText && k.Name == "space":
			a.field(a.sel.at()).handle(k)
		case k.Name == "enter":
			a.sel.move(1, len(a.items))
		}
	default:
		if cur.kind != scaffoldText || k.Name == "esc" {
			return false
		}
		cur.problem = ""
		return a.field(a.sel.at()).handle(k)
	}
	return true
}

func (a *agentForm) submit() {
	first, tools := -1, 0
	for i := range a.items {
		it := &a.items[i]
		it.problem = ""
		switch {
		case it.kind == scaffoldCheck && it.group == "Tools" && it.on:
			tools++
		case it.kind == scaffoldText && it.group == "Project":
			name := a.name.text()
			if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || name[0] == '-' {
				it.problem = "use lowercase letters, digits and dashes"
			}
		case it.kind == scaffoldText && strings.TrimSpace(a.text.text()) == "":
			it.problem = "the loader needs some text"
		}
		if it.problem != "" && first < 0 {
			first = i
		}
	}
	if tools == 0 {
		a.items[1].problem = "pick at least one tool"
		if first < 0 || first > 1 {
			first = 1
		}
	}
	if first >= 0 {
		a.sel.set(first, len(a.items))
		return
	}
	a.files = []string{"package.json", "tsconfig.json", "src/config.ts", "src/agent.ts", "src/tools/index.ts"}
	for _, it := range a.items {
		if it.kind == scaffoldCheck && it.on {
			a.files = append(a.files, it.file)
		}
	}
	a.files = append(a.files, "src/renderer.ts", "src/loader.ts", "src/cli.ts", ".env.example")
	a.done, a.shown = true, 0
}

func (a *agentForm) tick(now time.Time) bool {
	if !a.clock.step(now, 100*time.Millisecond) {
		return false
	}
	if a.done && a.shown <= len(a.files) {
		a.shown++
	}
	return true
}

func (a *agentForm) draw(p pen) {
	c := p.c()
	if a.done {
		rows := []row{{{"  Generating ", c.TextDim, 0}, {a.name.text() + "/", c.Text, bold}}, {}}
		for _, f := range a.files[:min(a.shown, len(a.files))] {
			note := ""
			switch f {
			case "src/renderer.ts":
				note = agentToolModes[a.choice("Tool display")] + " display"
			case "src/loader.ts":
				note = agentLoaders[a.choice("Loader")] + " \"" + a.text.text() + "\""
			case "src/cli.ts":
				note = agentInputStyles[a.choice("Input style")] + " input"
			}
			rows = append(rows, row{{"  ✓ ", c.Emerald, 0}, {fit(f, 28), c.Text, 0}, {note, c.Muted, 0}})
		}
		if a.shown > len(a.files) {
			rows = append(rows, row{}, row{{"  " + itoa(len(a.files)) + " files written · npx tsc --noEmit passed", c.Emerald, 0}},
				row{{"  enter or esc returns to the checklist", c.Muted, 0}})
		} else {
			rows = append(rows, loaderRow(c, a.choice("Loader"), a.text.text(), a.clock.frame()))
		}
		p.tail(rows, 0)
		return
	}

	left := p
	if p.w() >= 104 {
		left = p.sub(0, 0, p.w()-54, p.h())
		a.preview(p.sub(p.w()-52, 0, 52, p.h()))
	}
	var rows []row
	at, group := 0, "-"
	for i, it := range a.items {
		if it.group != group {
			group = it.group
			rows = append(rows, row{})
			if group != "" {
				rows = append(rows, row{{"  " + group, c.Accent, bold}})
			}
		}
		on := i == a.sel.at()
		r := row{{"  ", c.Muted, 0}}
		labelFg := c.Text
		if on {
			at = len(rows)
			r[0] = seg{"› ", p.focus(), bold}
		}
		switch it.kind {
		case scaffoldCheck, scaffoldRadio:
			box, boxFg := "[ ] ", c.Muted
			if it.kind == scaffoldRadio {
				box = "( ) "
			}
			if it.on {
				box, boxFg = strings.Replace(box, " ", "x", 1), c.Emerald
				if it.kind == scaffoldRadio {
					box = "(•) "
				}
			} else {
				labelFg = c.TextDim
			}
			r = append(r, seg{box, boxFg, 0}, seg{fit(it.label, 21), labelFg, 0}, seg{it.desc, c.Muted, 0})
		case scaffoldText:
			r = append(r, seg{fit(it.label, 6), c.TextDim, 0})
		case scaffoldGo:
			r = append(r, seg{it.label, c.Emerald, bold}, seg{"  enter", c.Muted, 0})
		}
		rows = append(rows, r)
		if it.problem != "" {
			rows = append(rows, row{{"    ✗ " + it.problem, c.Rose, 0}})
		}
	}
	x := left.putA(2, 0, "Scaffold an agent", c.Text, bold)
	left.put(x, 0, "  defaults are pre-selected", c.Muted)
	body := left.sub(0, 1, left.w(), left.h()-1)
	top := clamp(at-body.h()/2, 0, max(len(rows)-body.h(), 0))
	body.around(rows, at)
	// Text fields are drawn over their rows so the cursor lands in them.
	n := 0
	group = "-"
	for i, it := range a.items {
		if it.group != group {
			group = it.group
			n++
			if group != "" {
				n++
			}
		}
		if it.kind == scaffoldText {
			a.field(i).draw(body, 8, n-top, min(body.w()-10, 30), c.Text, i == a.sel.at(), "required")
		}
		n++
		if it.problem != "" {
			n++
		}
	}
}

// preview shows what the current choices would look like.
func (a *agentForm) preview(p pen) {
	c := p.c()
	p.vrule(0, 0, p.h(), c.Border)
	q := p.sub(2, 0, p.w()-2, p.h())
	q.put(0, 0, "preview", c.Muted)
	logo := false
	for _, it := range a.items {
		logo = logo || (it.label == "ASCII Logo Banner" && it.on)
	}
	rows := agentBanner(c, "fable-5.2", logo, 50)
	if !logo {
		rows[0] = row{{"  " + a.name.text(), c.Text, bold}, {"  v0.1.0", c.Muted, 0}}
	}
	t := agentTurns()[0]
	rows = append(rows, row{{"› ", c.Accent, bold}, {t.ask, c.Text, bold}}, row{})
	tools := toolView{mode: a.choice("Tool display"), done: 3, open: -1, sel: -1}.rows(c, t.calls)
	if len(tools) > 0 {
		rows = append(append(rows, tools...), row{})
	}
	rows = append(rows, loaderRow(c, a.choice("Loader"), a.text.text(), a.clock.frame()), row{})
	body := q.sub(0, 2, q.w(), q.h()-2)
	for i, r := range rows {
		body.segs(0, i, r)
	}
	if y := len(rows); y+3 <= body.h() {
		agentInput(body, y, a.choice("Input style"), newLine("", 1), false, "Ask anything")
	}
}

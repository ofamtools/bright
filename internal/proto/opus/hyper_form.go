package opus

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type result struct {
	kind  string
	title string
	state string
	agent string
	cents int
	hours int
}

type savedQuery struct {
	name string
	text string
}

// flaw points at the part of a query that cannot be read, and says what would work.
type flaw struct {
	from, to int
	msg      string
}

var queryValues = map[string][]string{
	"kind":  {"pane", "pipeline", "pr", "question", "task"},
	"state": {"blocked", "doing", "done", "failing", "open", "running"},
	"agent": {"claude", "codex", "gemini", "you"},
	"sort":  {"age", "cost"},
}

const (
	workSaved = iota
	workEditor
	workResults
)

// workspace is a Posting-shaped query screen: saved queries, an editor and results.
type workspace struct {
	records []result
	saved   []savedQuery
	focus   int
	savedAt cursor
	rowAt   cursor
	query   input
	naming  bool
	name    input
	shown   []result
	ran     string // the query the results belong to
	sent    int    // number of the newest request
	wait    int    // steps until its answer
	dropped int    // answers that arrived for an older query
	opened  bool
	frame   int
	clock   clock
	note    string
}

func newWorkspace() proto.Component {
	w := &workspace{focus: workEditor, query: newInput("state:open sort:cost"), name: newInput(""), records: []result{
		{"pr", "#222 Keep a waiting question", "open", "claude", 112, 2},
		{"pr", "#221 Schedule catch-up runs", "failing", "codex", 340, 26},
		{"pr", "#219 Token tracking per turn", "open", "claude", 205, 31},
		{"question", "Which branch should codex rebase onto?", "open", "codex", 0, 1},
		{"question", "Keep the two files in pr-214?", "open", "claude", 0, 74},
		{"task", "Rebase the scheduler branch", "blocked", "codex", 64, 3},
		{"task", "Clean up merged worktrees", "doing", "claude", 48, 5},
		{"task", "Rewrite the hooks guide", "open", "you", 0, 51},
		{"task", "Label new issues", "done", "claude", 75, 4},
		{"pipeline", "nightly-triage", "failing", "claude", 50, 12},
		{"pipeline", "pr-review", "running", "claude", 88, 1},
		{"pane", "4 codex", "blocked", "codex", 64, 3},
		{"pane", "7 gemini", "running", "gemini", 21, 1},
	}, saved: []savedQuery{
		{"Needs me", "state:open kind:question"},
		{"Open work", "state:open sort:cost"},
		{"Failing", "state:failing"},
		{"Costs over $1", "cost:>1 sort:cost"},
		{"Codex", "agent:codex sort:age"},
	}, savedAt: cursor{sel: 1}}
	return newComponent(proto.KindForm, "Query workspace",
		"Saved queries, an editor and live results. Type a query: mistakes are underlined where they are, and old answers never replace new ones.", w.start())
}

func (w *workspace) start() *workspace {
	w.shown, _ = w.run(w.query.value())
	w.ran = w.query.value()
	return w
}

// run evaluates a query, or reports the first part that is wrong.
func (w *workspace) run(q string) ([]result, *flaw) {
	type rule func(result) bool
	var rules []rule
	sortBy := ""
	at := 0
	for _, term := range strings.SplitAfter(q, " ") {
		from := at
		at += len([]rune(term))
		word := strings.TrimSpace(term)
		if word == "" {
			continue
		}
		bad := func(msg string) ([]result, *flaw) { return nil, &flaw{from, from + len([]rune(word)), msg} }
		key, value, isRule := strings.Cut(word, ":")
		switch {
		case !isRule:
			rules = append(rules, func(r result) bool { return contains(word, r.title, r.agent) })
		case key == "cost":
			n, err := strconv.ParseFloat(strings.TrimLeft(value, "<>$"), 64)
			if err != nil {
				return bad("cost needs a number, such as cost:>1 or cost:<0.50")
			}
			less := strings.HasPrefix(value, "<")
			rules = append(rules, func(r result) bool { return less == (float64(r.cents)/100 < n) })
		case queryValues[key] == nil:
			return bad("“" + key + "” is not a field; use kind, state, agent, cost or sort")
		case !slices.Contains(queryValues[key], value):
			return bad(key + " can be " + strings.Join(queryValues[key], ", "))
		case key == "sort":
			sortBy = value
		default:
			rules = append(rules, func(r result) bool {
				return map[string]string{"kind": r.kind, "state": r.state, "agent": r.agent}[key] == value
			})
		}
	}
	var out []result
	for _, r := range w.records {
		if !slices.ContainsFunc(rules, func(f rule) bool { return !f(r) }) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b result) int {
		if sortBy == "age" {
			return cmp.Compare(b.hours, a.hours)
		}
		return cmp.Compare(b.cents, a.cents) * map[bool]int{true: 1}[sortBy == "cost"]
	})
	return out, nil
}

// suggest completes the word before the caret.
func (w *workspace) suggest() string {
	words := strings.Split(w.query.value(), " ")
	last := words[len(words)-1]
	if last == "" {
		return ""
	}
	key, value, isRule := strings.Cut(last, ":")
	options := []string{"kind:", "state:", "agent:", "cost:", "sort:"}
	if isRule {
		options, last = queryValues[key], value
	}
	for _, o := range options {
		if strings.HasPrefix(o, last) && o != last {
			return o[len(last):]
		}
	}
	return ""
}

func (w *workspace) hints() []proto.Hint {
	if w.naming {
		return keys("type", "name", "enter", "save", "esc", "cancel")
	}
	switch w.focus {
	case workSaved:
		return keys("j/k", "choose", "enter", "load", "d", "delete", "tab", "editor")
	case workResults:
		if w.opened {
			return keys("esc", "close")
		}
		return keys("j/k", "move", "enter", "open", "tab", "saved", "esc", "editor")
	}
	out := keys("type", "query")
	if w.suggest() != "" {
		out = append(out, keys("tab", "complete")...)
	} else {
		out = append(out, keys("tab", "results")...)
	}
	return append(out, keys("enter", "run", "ctrl+s", "save", "ctrl+u", "clear")...)
}

func (w *workspace) handle(k keymap.Key) bool {
	w.note = ""
	if w.naming {
		switch k.Name {
		case "esc":
			w.naming = false
		case "enter":
			if w.name.empty() {
				return true
			}
			w.saved = append(w.saved, savedQuery{strings.TrimSpace(w.name.value()), w.query.value()})
			w.savedAt.set(len(w.saved) - 1)
			w.naming, w.note = false, "✓ saved"
		default:
			return w.name.handle(k)
		}
		return true
	}
	if k.Name == "tab" && (w.focus != workEditor || w.suggest() == "") {
		w.focus, w.opened = (w.focus+1)%3, false
		return true
	}
	if k.Name == "backtab" {
		w.focus, w.opened = (w.focus+2)%3, false
		return true
	}
	switch w.focus {
	case workSaved:
		return w.handleSaved(k)
	case workResults:
		return w.handleResults(k)
	}
	return w.handleEditor(k)
}

func (w *workspace) handleSaved(k keymap.Key) bool {
	if w.savedAt.move(k, len(w.saved)) {
		return true
	}
	switch k.Name {
	case "enter", "l", "right":
		if len(w.saved) > 0 {
			w.query.set(w.saved[w.savedAt.at()].text)
			w.focus = workEditor
			w.send()
		}
	case "d":
		if len(w.saved) > 0 {
			i := w.savedAt.at()
			w.saved = slices.Delete(slices.Clone(w.saved), i, i+1)
			w.savedAt.clamp(len(w.saved))
		}
	case "esc":
		w.focus = workEditor
	default:
		return false
	}
	return true
}

func (w *workspace) handleResults(k keymap.Key) bool {
	if w.opened {
		if k.Name == "esc" || k.Name == "enter" {
			w.opened = false
			return true
		}
		return false
	}
	if w.rowAt.move(k, len(w.shown)) {
		return true
	}
	switch k.Name {
	case "enter":
		w.opened = len(w.shown) > 0
	case "esc":
		w.focus = workEditor
	default:
		return false
	}
	return true
}

func (w *workspace) handleEditor(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		return false
	case "tab":
		w.query.set(w.query.value() + w.suggest())
		w.send()
		return true
	case "enter":
		w.send()
		return true
	case "ctrl+s":
		if _, f := w.run(w.query.value()); f == nil && !w.query.empty() {
			w.naming = true
			w.name.set("")
		}
		return true
	}
	before := w.query.value()
	used := w.query.handle(k)
	if w.query.value() != before {
		w.send()
	}
	return used
}

// send starts a new request. An answer still on its way belongs to an older query.
func (w *workspace) send() {
	if _, f := w.run(w.query.value()); f != nil {
		w.wait = 0
		return
	}
	if w.wait > 0 {
		w.dropped++
	}
	w.sent++
	w.wait = 5
}

func (w *workspace) tick(now time.Time) bool {
	n := w.clock.steps(now, 80*time.Millisecond)
	if n == 0 || w.wait == 0 {
		return false
	}
	w.frame += n
	w.wait = max(w.wait-n, 0)
	if w.wait == 0 {
		w.start()
		w.rowAt.set(0)
	}
	return true
}

func (w *workspace) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 13, p) {
		return
	}
	body := c.sub(1, 0, c.w()-2, c.h()-2)
	if c.w() >= 90 {
		w.drawSaved(body.sub(0, 0, 24, body.h()), p)
		body = body.sub(27, 0, body.w()-27, body.h())
	} else if w.focus == workSaved {
		w.drawSaved(body, p)
		keyBar(c, w.hints(), p)
		return
	}
	w.drawEditor(body.sub(0, 0, body.w(), 6), p)
	w.drawResults(body.sub(0, 6, body.w(), body.h()-6), p)
	if w.naming {
		in := modal(c, 46, 6, "Save this query", p.Border, p)
		in.wash(0, 0, in.w(), 1, p.SurfaceHi)
		w.name.draw(in, 1, 0, in.w()-2, "Its name in the list", p)
		in.put(1, 1, in.w()-1, w.query.value(), p.Muted, 0)
	}
	keyBar(c, w.hints(), p)
}

func (w *workspace) drawSaved(c canvas, p render.Palette) {
	in := titled(c, "Saved", w.focus == workSaved, p)
	if len(w.saved) == 0 {
		in.text(1, 1, "None. ctrl+s in the", p.Muted)
		in.text(1, 2, "editor saves one.", p.Muted)
		return
	}
	from, to := w.savedAt.window(len(w.saved), in.h()-1)
	for y, s := range w.saved[from:to] {
		row := in.sub(0, 1+y, in.w(), 1)
		fg := p.TextDim
		if from+y == w.savedAt.at() && w.focus == workSaved {
			row.fill(p.FocusBg)
			fg = p.Text
		} else if s.text == w.query.value() {
			fg = p.Cyan
		}
		row.put(1, 0, row.w()-2, s.name, fg, 0)
	}
}

func (w *workspace) drawEditor(c canvas, p render.Palette) {
	here := w.focus == workEditor && !w.naming
	in := titled(c, "Query", here, p, tx(w.note, p.Emerald))
	field := in
	if !here {
		field = in.quiet()
	}
	q := w.query.value()
	if s := w.suggest(); s != "" && here {
		in.text(1+width(q), 1, s, p.Muted)
	}
	w.query.draw(field, 1, 1, in.w()-2, "kind:task state:open sort:cost", p)
	if q != "" && width(q) < in.w()-2 {
		// Repaint terms over the plain text: field names dim, values coloured.
		x := 1
		for _, term := range strings.SplitAfter(q, " ") {
			if key, value, ok := strings.Cut(term, ":"); ok {
				x = in.text(x, 1, key+":", p.TextDim)
				x = in.text(x, 1, value, p.Cyan)
				continue
			}
			x = in.text(x, 1, term, p.Text)
		}
	}
	if _, f := w.run(q); f != nil {
		in.hline(1+f.from, 2, f.to-f.from, '^', p.Rose)
		in.put(1, 3, in.w()-2, f.msg, p.Rose, 0)
	} else {
		in.put(1, 3, in.w()-2, "Fields: kind state agent cost sort. Other words search titles.", p.Muted, 0)
	}
}

func (w *workspace) drawResults(c canvas, p render.Palette) {
	total := 0
	for _, r := range w.shown {
		total += r.cents
	}
	note := []span{tx(fmt.Sprintf("%d found, $%.2f", len(w.shown), float64(total)/100), p.TextDim)}
	stale := w.ran != w.query.value()
	if w.wait > 0 {
		note = []span{tx(fmt.Sprintf("%s request %d", spinner(w.frame), w.sent), p.Cyan)}
	} else if stale {
		note = []span{tx("for the last query that worked", p.Amber)}
	} else if w.dropped > 0 {
		note = append(note, tx(fmt.Sprintf("  %d old answers ignored", w.dropped), p.Muted))
	}
	in := titled(c, "Results", w.focus == workResults, p, note...)
	in = in.sub(0, 1, in.w(), in.h()-1)
	if len(w.shown) == 0 {
		in.text(1, 0, "Nothing matches this query.", p.TextDim)
		in.text(1, 1, "Remove a word, or pick a saved query.", p.Muted)
		return
	}
	w.rowAt.clamp(len(w.shown))
	if w.opened {
		w.drawOpen(in, w.shown[w.rowAt.at()], p)
		return
	}
	stateX, costX, ageX := in.w()-34, in.w()-13, in.w()-5
	from, to := w.rowAt.window(len(w.shown), in.h())
	for y, r := range w.shown[from:to] {
		row := in.sub(0, y, in.w(), 1)
		fg := p.Text
		if from+y == w.rowAt.at() && w.focus == workResults {
			row.fill(p.FocusBg)
		}
		if stale {
			fg = p.Muted
		}
		row.put(1, 0, 9, r.kind, kindColor(r.kind, p), 0)
		row.put(11, 0, stateX-13, r.title, fg, 0)
		row.put(stateX, 0, 8, r.state, queryState(r.state, p), 0)
		row.put(stateX+9, 0, 7, r.agent, p.TextDim, 0)
		row.right(costX+6, 0, tx(money(r.cents), p.TextDim))
		row.right(ageX+4, 0, tx(age(r.hours), p.Muted))
	}
	if stale {
		in.dim(p.Bg, 25)
	}
}

func queryState(s string, p render.Palette) vt.Color {
	if s == "open" {
		return p.Blue
	}
	return stateColor(s, p)
}

func money(cents int) string {
	if cents == 0 {
		return "–"
	}
	return fmt.Sprintf("$%.2f", float64(cents)/100)
}

func age(hours int) string {
	if hours < 24 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dd", hours/24)
}

func (w *workspace) drawOpen(c canvas, r result, p render.Palette) {
	c.put(1, 0, c.w()-2, r.title, p.Text, bold)
	for i, row := range [][2]string{{"kind", r.kind}, {"state", r.state}, {"agent", r.agent}, {"cost", money(r.cents)}, {"age", age(r.hours)}} {
		c.text(1, 2+i, row[0], p.Muted)
		c.text(10, 2+i, row[1], p.TextDim)
	}
}

package custom

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/queues"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

type actionKind int

const (
	actNone actionKind = iota
	actTick
	actRecord
	actLink
	actButton
	actSection
	actTabs
)

// actionSpan marks the column range [start, end) of an interactive element on a line.
type actionSpan struct {
	start, end int
}

// action is what a key does with a line.
type action struct {
	kind   actionKind
	id     string // the place of a checkbox, or which section or tabs it is
	label  string
	done   bool           // of a checkbox
	ref    domain.Ref     // of a record
	action string         // of a button
	args   map[string]any // of a button
	fill   bool           // of a button: its form opens before it runs
	foldID string         // optional fold container ID when a node also has a primary action
	closed bool           // of a section or foldable tree node
	tab    int            // of tabs: the open one
	tabs   int
	span   actionSpan // optional column span for focus highlighting and click hit-testing
}

// keyOf names what a line is about, wherever it stands on the page.
func keyOf(a action) string {
	switch a.kind {
	case actNone:
		return ""
	case actSection, actTabs:
		return a.id
	case actRecord:
		return a.ref.String()
	}
	return fmt.Sprint(a.kind, a.label)
}

// container is a section, or with tab from 0 on one of the tabs, that a line is in.
type container struct {
	id  string
	tab int
}

// tabLabel is one of the tabs side by side, or the sign that some are left out before it.
type tabLabel struct {
	text         string
	open, hidden bool
}

// line is one laid-out row of a page: a text, how many checkboxes are ticked or the tabs, and a dim
// text after that. It names tones, and never colors: view.json draws it.
type line struct {
	text   string
	tone   string // "" is that of plain text
	weight string
	raised bool // it stands on a surface
	rule   bool
	count  progress
	tabs   []tabLabel
	after  string
	act    action
	items  []action // all interactive elements on this line in left-to-right order
	more   bool     // it goes on with the line above
	inside []container
	lead   string // what stands before rich, which is the rest of text
	rich   *view.RichLine
	nav    string // the name of the heading or section that begins here
	depth  int    // of nav
}

// lineInteractiveItems returns all interactive actions on the line in visual order.
func lineInteractiveItems(l line) []action {
	if len(l.items) > 0 {
		return l.items
	}
	if l.act.kind != actNone {
		return []action{l.act}
	}
	return nil
}

// lineActiveAction returns the currently focused interactive action on this line.
func lineActiveAction(l line, itemIdx int) action {
	items := lineInteractiveItems(l)
	if len(items) == 0 {
		return action{}
	}
	return items[max(0, min(itemIdx, len(items)-1))]
}

// isPlace reports whether a key does something with a line, once for a text of several lines
// (and also for wrapped continuation lines that carry an inline link).
func isPlace(l line) bool {
	if len(lineInteractiveItems(l)) == 0 {
		return false
	}
	if !l.more {
		return true
	}
	return slices.ContainsFunc(l.items, func(a action) bool { return a.kind == actLink })
}

// wholeText is all that a line says, with its badges.
func wholeText(l line) string {
	text := l.text
	if l.count.total > 0 {
		text += " " + countText(l.count)
	}
	for _, t := range l.tabs {
		text += " " + t.text
	}
	return text + " " + l.after
}

// folds is what the owner folded and which tabs are open. With all, every section and every tab
// is there, one below the other.
type folds struct {
	closed map[string]bool
	tab    map[string]int
	all    bool
}

// everything reports whether all sections and tabs are shown.
func (f folds) everything() bool { return f.all }

func (f folds) isClosed(id string, before bool) bool {
	if f.all {
		return false
	}
	if closed, ok := f.closed[id]; ok {
		return closed
	}
	return before
}

func (f folds) openTab(id string, tabs int) int { return max(0, min(f.tab[id], tabs-1)) }

// layout turns the blocks of one page into lines.
type layout struct {
	rec    domain.Record
	s      page.Snapshot
	folds  folds
	checks []check
}

func pageLines(rec domain.Record, width int, s page.Snapshot, f folds) []line {
	w := max(16, width)
	if hasBlocks(rec) {
		lay := layout{rec: rec, s: s, folds: f, checks: checksOf(rec)}
		if lines := lay.blocks(blocksOf(rec.Props["blocks"]), nil, w, rec.ID, nil); len(lines) > 0 {
			return lines
		}
	}
	if body := rec.StringProp("body"); strings.TrimSpace(body) != "" {
		lines := markdownLines(s, body, w, "")
		if hasBlocks(rec) { // there are some, but they show nothing
			return withoutTicks(lines)
		}
		return lines
	}
	if summary := strings.TrimSpace(rec.StringProp("summary")); summary != "" {
		return withoutTicks(markdownLines(s, summary, w, ""))
	}
	return []line{{text: "(empty page — press e to edit or update via `mabu page update`)", tone: "muted", weight: "italic"}}
}

// withoutTicks is for a text that is not the one that a tick would be saved in.
func withoutTicks(lines []line) []line {
	for i := range lines {
		if len(lines[i].items) > 0 {
			lines[i].items = slices.DeleteFunc(lines[i].items, func(a action) bool { return a.kind == actTick })
		}
		if lines[i].act.kind == actTick {
			if len(lines[i].items) > 0 {
				lines[i].act = lines[i].items[0]
			} else {
				lines[i].act = action{}
			}
		}
	}
	return lines
}

// wrapped lays out lead and then one text over as many lines as it needs, below each other. All
// of them stand for act.
func wrapped(lead, text string, width int, l line, act action) []line {
	in := render.StringWidth(lead)
	rows := render.Wrap(text, max(8, width-in))
	if len(rows) == 0 {
		rows = []string{""}
	}
	var out []line
	for i, row := range rows {
		l.text, l.act, l.more = lead+row, act, i > 0
		out = append(out, l)
		lead = strings.Repeat(" ", in)
	}
	return out
}

// cell is a text of exactly w cells, cut if it is longer.
func cell(text string, w int) string {
	return runewidth.FillRight(runewidth.Truncate(text, w, "…"), w)
}

func checkLines(c check, width int) []line {
	glyph, tone := "  ○ ", ""
	if c.done {
		glyph, tone = "  ✓ ", "emerald"
	}
	return wrapped(glyph, c.label, width, line{tone: tone}, action{kind: actTick, id: c.at, label: c.label, done: c.done})
}

// progress is how many checkboxes there are, and how many of them are ticked.
type progress struct{ done, total int }

func progressOf(all []check) (p progress) {
	p.total = len(all)
	for _, c := range all {
		if c.done {
			p.done++
		}
	}
	return p
}

func countText(p progress) string { return fmt.Sprintf("%d/%d", p.done, p.total) }

// tone is empty when there is nothing to tick.
func countTone(p progress) string {
	switch {
	case p.total == 0:
		return ""
	case p.done == p.total:
		return "emerald"
	}
	return "amber"
}

// titleOf is the line above a block that has a title.
func titleOf(blk map[string]any) []line {
	if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
		return []line{{text: title, tone: "blue", weight: "bold"}}
	}
	return nil
}

// recordHead is the title of a block about one record, and what it says when there is none.
func recordHead(blk map[string]any, rec domain.Record, found bool, other, none string) []line {
	head := line{text: cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), rec.Title(), other), tone: "blue", weight: "bold"}
	if !found {
		return []line{head, {text: none, tone: "muted", weight: "italic"}}
	}
	head.act = action{kind: actRecord, ref: rec.Ref(), label: head.text}
	return []line{head}
}

func codeHead(name string) line {
	return line{text: "── " + cmp.Or(name, "code") + " ──", tone: "cyan", raised: true, weight: "bold"}
}

type linkSpan struct {
	start, end int
	label, uri string
}

// linkSpansOf extracts every OSC-8 link span painted by rl with exact column coordinates.
func linkSpansOf(rl *view.RichLine, width int) []linkSpan {
	if rl == nil || width <= 0 {
		return nil
	}
	scr := render.NewScreen(width, 1)
	scr.SetLinksEnabled(true)
	scr.BeginFrame(0)
	rl.Draw(scr, 0, 0, width, refpill.Set{}, refpill.Look{}, render.Palette{})
	var out []linkSpan
	for x := 0; x < width; {
		lnk, ok := scr.LinkAt(x, 0)
		if !ok || lnk.URI == "" {
			x++
			continue
		}
		start := x
		var lbl strings.Builder
		for x < width {
			next, ok := scr.LinkAt(x, 0)
			if !ok || next.URI != lnk.URI {
				break
			}
			if ch := scr.CellAt(x, 0).Rune; ch != 0 {
				lbl.WriteRune(ch)
			}
			x++
		}
		out = append(out, linkSpan{start: start, end: x, label: strings.TrimSpace(lbl.String()), uri: lnk.URI})
	}
	return out
}

// checkGlyphSpan locates the column range of the leading checkbox glyph ("○" or "✓") in text.
func checkGlyphSpan(text string) actionSpan {
	col := 0
	for _, r := range text {
		rw := runewidth.RuneWidth(r)
		if rw <= 0 {
			rw = 1
		}
		if r == '○' || r == '✓' {
			return actionSpan{start: col, end: col + rw}
		}
		col += rw
	}
	return actionSpan{start: 0, end: min(2, render.StringWidth(text))}
}

// markdownLines lays out Markdown using Mabuchii's shared component renderer. at is the place
// of its block, for interactive checkboxes.
func markdownLines(s page.Snapshot, md string, width int, at string) []line {
	rows := view.MarkdownPage(s, refpill.For(s).Names(), md, width)
	out := make([]line, 0, len(rows))
	for _, r := range rows {
		if r.Rule {
			out = append(out, line{rule: true})
			continue
		}
		if r.Text == "" {
			out = append(out, line{})
			continue
		}
		rl := r.Rich
		l := line{text: r.Text, tone: r.Tone, raised: r.Raised, more: r.More, rich: &rl, nav: r.Nav, depth: r.Depth}
		if r.Bold {
			l.weight = "bold"
		} else if r.Italic {
			l.weight = "italic"
		}
		var items []action
		if r.CheckAt >= 0 {
			items = append(items, action{
				kind:  actTick,
				id:    fmt.Sprintf("%s#%d", at, r.CheckAt),
				label: r.CheckLabel,
				done:  r.Checked,
				span:  checkGlyphSpan(r.Text),
			})
		}
		if r.LinkURL != "" {
			links := linkSpansOf(&rl, width)
			if len(links) > 0 {
				for _, ls := range links {
					items = append(items, action{
						kind:  actLink,
						id:    ls.label,
						label: ls.uri,
						span:  actionSpan{start: ls.start, end: ls.end},
					})
				}
			} else {
				items = append(items, action{kind: actLink, label: r.LinkURL})
			}
		}
		if len(items) > 0 {
			l.items = items
			l.act = items[0]
		}
		out = append(out, l)
	}
	return out
}

// blocks lays out a list of blocks at path. in names what they are in, for the sections and tabs
// of the list: those go by their names, so that a new block above them does not move a fold.
func (lay layout) blocks(blocks []any, path []blockStep, width int, in string, inside []container) []line {
	s := lay.s
	var out []line
	names := map[string]int{}
	name := func(blk map[string]any, title string) string {
		id := in + "/" + cmp.Or(strings.TrimSpace(domain.FormatValue(blk["id"])), title)
		names[id]++
		return fmt.Sprintf("%s:%d", id, names[id])
	}
	wide := 0 // of the titles of the sections, so that what follows them is in one column
	for _, blk := range decodeBlocks(blocks) {
		if typeOf(blk) == "section" {
			wide = max(wide, min(render.StringWidth(sectionTitle(blk)), width/2))
		}
	}
	for bi, raw := range blocks {
		blk, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		at := stepTo(path, bi)
		from := len(out)
		switch typeOf(blk) {
		case "heading":
			txt := domain.FormatValue(blk["text"])
			lvl := 2
			if f, ok := blk["level"].(float64); ok && f > 0 {
				lvl = int(f)
			}
			if len(out) > 0 && out[len(out)-1].text != "" {
				out = append(out, line{})
			}
			out = append(out, headingLines(txt, lvl, width)...)

		case "text", "markdown":
			out = append(out, markdownLines(lay.s, domain.FormatValue(blk["text"]), width, pathKey(at))...)

		case "callout":
			tone := toneOf(blk["tone"], "cyan")
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: "▌ " + title, tone: tone, raised: true, weight: "bold"})
			}
			for _, wl := range render.Wrap("▌ "+domain.FormatValue(blk["text"]), width) {
				out = append(out, line{text: wl, raised: true})
			}

		case "metrics", "kpi":
			out = append(out, titleOf(blk)...)
			items := decodeBlocks(blk["items"])
			if len(items) > 0 {
				var parts []string
				for _, it := range items {
					lbl := cmp.Or(domain.FormatValue(it["label"]), domain.FormatValue(it["key"]))
					val := domain.FormatValue(it["value"])
					if kind := strings.TrimSpace(domain.FormatValue(it["kind"])); kind != "" {
						recs := queryRecords(s, kind, 500, whereOf(it))
						val = fmt.Sprintf("%d", len(recs))
					}
					parts = append(parts, fmt.Sprintf("[ %s: %s ]", lbl, val))
				}
				for _, wl := range render.Wrap("  "+strings.Join(parts, "  "), width) {
					out = append(out, line{text: wl, tone: "cyan", raised: true, weight: "bold"})
				}
			}

		case "progress":
			title := strings.TrimSpace(domain.FormatValue(blk["title"]))
			auto := strings.ToLower(strings.TrimSpace(domain.FormatValue(blk["auto"])))
			val, maxVal := 0, 100
			if auto == "checklist" {
				all := progressOf(lay.checks)
				val, maxVal = all.done, all.total
			} else {
				if f, ok := blk["value"].(float64); ok {
					val = int(f)
				}
				if f, ok := blk["max"].(float64); ok && f > 0 {
					maxVal = int(f)
				}
			}
			pct := 0
			if maxVal > 0 {
				pct = min(100, max(0, (val*100)/maxVal))
			}
			barW := min(28, max(10, width-28))
			filled := (pct * barW) / 100
			bar := strings.Repeat("█", filled) + strings.Repeat("░", barW-filled)
			if title != "" {
				bar = title + "  " + bar
			}
			label := fmt.Sprintf("  %s  %3d%% (%d/%d)", bar, pct, val, maxVal)
			tone := "cyan"
			if pct == 100 && maxVal > 0 {
				tone = "emerald"
			}
			out = append(out, line{text: render.Truncate(label, width), tone: tone, weight: "bold"})

		case "kv":
			out = append(out, titleOf(blk)...)
			for _, it := range decodeBlocks(blk["items"]) {
				k := domain.FormatValue(it["key"])
				v := domain.FormatValue(it["value"])
				out = append(out, wrapped("  "+cell(k, 18)+" ", v, width, line{tone: semantic(domain.FormatValue(it["tone"]))}, linkIn(v))...)
			}

		case "checklist":
			out = append(out, titleOf(blk)...)
			for n, raw := range blocksOf(blk["items"]) {
				if it, ok := raw.(map[string]any); ok {
					out = append(out, checkLines(check{at: checkAt(at, n), label: itemLabel(it), done: domain.Truthy(it["done"])}, width)...)
				}
			}

		case "actions":
			out = append(out, titleOf(blk)...)
			out = append(out, buttonLines(decodeBlocks(blk["items"]), width)...)

		case "section":
			title := sectionTitle(blk)
			id := name(blk, title)
			closed := lay.folds.isClosed(id, domain.Truthy(blk["collapsed"]))
			head := line{text: "▾ " + cell(title, wide), tone: "accent", raised: true, weight: "bold", after: strings.TrimSpace(domain.FormatValue(blk["summary"])),
				act: action{kind: actSection, id: id, label: title, closed: closed}, nav: title, depth: len(inside)}
			if closed {
				head.text = "▸ " + cell(title, wide)
			}
			head.count = progressOf(lay.checksIn(at))
			out = append(out, head)
			if closed {
				out = append(out, line{})
				break
			}
			for _, l := range lay.blocks(blocksOf(blk["blocks"]), at, max(16, width-2), id, append(inside[:len(inside):len(inside)], container{id, -1})) {
				if !l.rule && l.text != "" {
					l.text, l.lead = "  "+l.text, "  "+l.lead // lead is used only with rich
				}
				out = append(out, l)
			}
			out = append(out, lay.space(out)...)

		case "tabs":
			tabs := blocksOf(blk["tabs"])
			id := name(blk, "tabs")
			labels := make([]string, len(tabs))
			for i, raw := range tabs {
				tab, _ := raw.(map[string]any)
				labels[i] = cmp.Or(strings.TrimSpace(domain.FormatValue(tab["label"])), strings.TrimSpace(domain.FormatValue(tab["title"])), fmt.Sprintf("Tab %d", i+1))
			}
			open := lay.folds.openTab(id, len(tabs))
			if !lay.folds.everything() && len(tabs) > 0 {
				out = append(out, line{tabs: tabLabels(labels, open, width), act: action{kind: actTabs, id: id, label: labels[open], tab: open, tabs: len(tabs)}})
				out = append(out, line{rule: true})
			}
			for i, raw := range tabs {
				tab, ok := raw.(map[string]any)
				if !ok || i != open && !lay.folds.everything() {
					continue
				}
				if lay.folds.everything() {
					out = append(out, line{text: labels[i], tone: "accent", raised: true, weight: "bold"})
				}
				tabAt := append(at[:len(at):len(at)], blockStep{"tabs", i})
				out = append(out, lay.blocks(blocksOf(tab["blocks"]), tabAt, width, fmt.Sprintf("%s/%d", id, i), append(inside[:len(inside):len(inside)], container{id, i}))...)
			}
			out = append(out, lay.space(out)...)

		case "table":
			out = append(out, titleOf(blk)...)
			cols := domain.Strings(blk["columns"])
			var rows [][]string
			if rawRows, ok := blk["rows"].([]any); ok {
				for _, rr := range rawRows {
					rows = append(rows, domain.Strings(rr))
				}
			}
			colCount := len(cols)
			for _, rr := range rows {
				colCount = max(colCount, len(rr))
			}
			if colCount > 0 {
				colW := max(8, (width-2)/colCount)
				fmtRow := func(cells []string) string {
					var b strings.Builder
					b.WriteString(" ")
					for i := 0; i < colCount; i++ {
						text := ""
						if i < len(cells) {
							text = cells[i]
						}
						b.WriteString(cell(text, colW-1) + " ")
					}
					return strings.TrimRight(b.String(), " ")
				}
				if len(cols) > 0 {
					out = append(out, line{text: fmtRow(cols), tone: "amber", raised: true, weight: "bold"})
					out = append(out, line{rule: true})
				}
				for _, rr := range rows {
					out = append(out, line{text: fmtRow(rr)})
				}
			}

		case "code":
			out = append(out, codeHead(cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), strings.TrimSpace(domain.FormatValue(blk["lang"])))))
			code := strings.ReplaceAll(domain.FormatValue(blk["code"]), "\r\n", "\n")
			for _, cl := range strings.Split(code, "\n") {
				for _, wl := range render.Wrap("  "+cl, width) {
					out = append(out, line{text: wl, tone: "emerald", raised: true})
				}
			}

		case "records":
			rKind := strings.TrimSpace(domain.FormatValue(blk["kind"]))
			limit := 15
			if f, ok := blk["limit"].(float64); ok && f > 0 {
				limit = int(f)
			}
			title := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), "Live "+rKind+" records")
			out = append(out, line{text: title, tone: "blue", weight: "bold"})
			if rKind != "" {
				if recs := queryRecords(s, rKind, limit, whereOf(blk)); len(recs) > 0 {
					for _, r := range recs {
						stLbl := cmp.Or(r.StringProp("status"), r.StringProp("runStatus"), r.Kind)
						row := "  " + cell(stLbl, 12) + " " + r.Title()
						out = append(out, line{
							text: render.Truncate(row, width),
							tone: semantic(stLbl),
							act:  action{kind: actRecord, ref: r.Ref(), label: r.Title()},
						})
					}
				} else {
					out = append(out, line{text: "  (no matching records)", tone: "muted", weight: "italic"})
				}
			}

		case "run":
			run, ok := blockRun(blk, s)
			if out = append(out, recordHead(blk, run, ok, "Run", "  (it has not run yet)")...); ok {
				for _, step := range queues.StepTexts(run, s, width) {
					out = append(out, line{text: step})
				}
			}

		case "pipeline":
			id := domain.FormatValue(blk["id"])
			pipe, ok := s.Record(domain.Ref{Kind: "pipeline", ID: id})
			if out = append(out, recordHead(blk, pipe, ok, id, "  (there is no such pipeline)")...); ok {
				for _, text := range queues.StartTexts(pipe, s) {
					out = append(out, line{text: "  " + text})
				}
			}

		case "tree", "graph":
			treeTitle := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), "tree")
			out = append(out, lay.treeLines(blk, width, name(blk, treeTitle), inside)...)

		case "divider":
			out = append(out, line{rule: true})
		}
		switch typeOf(blk) {
		case "callout", "metrics", "kpi", "progress", "kv", "checklist", "actions", "table", "code", "records", "run", "pipeline", "tree", "graph":
			out = append(out, line{}) // these stand apart from what follows
		}
		for i := from; i < len(out); i++ {
			if out[i].inside == nil {
				out[i].inside = inside
			}
		}
	}
	return out
}

// blockRun is the run with that id, or the last one of a pipeline.
func blockRun(blk map[string]any, s page.Snapshot) (domain.Record, bool) {
	if id := domain.FormatValue(blk["id"]); id != "" {
		return s.Record(domain.Ref{Kind: "run", ID: id})
	}
	var last domain.Record
	for rec := range s.Records("run") {
		if rec.StringProp("pipelineId") == domain.FormatValue(blk["pipelineId"]) && (last.ID == "" || rec.CreatedAt.After(last.CreatedAt)) {
			last = rec
		}
	}
	return last, last.ID != ""
}

// space is an empty line after out, unless it ends with one.
func (lay layout) space(out []line) []line {
	if n := len(out); n == 0 || out[n-1].text == "" && out[n-1].act.kind == actNone {
		return nil
	}
	return []line{{}}
}

// checksIn are the checkboxes in the block at path.
func (lay layout) checksIn(path []blockStep) []check {
	var out []check
	for _, c := range lay.checks {
		if strings.HasPrefix(c.at, pathKey(path)+"/") {
			out = append(out, c)
		}
	}
	return out
}

// tabLabels are the tabs side by side. When there is no room for all, those before the open one
// make way for it.
func tabLabels(labels []string, open, width int) []tabLabel {
	wide := func(from int) int {
		n := 0
		for _, l := range labels[from : open+1] {
			n += render.StringWidth(l) + 3
		}
		return n
	}
	from := 0
	for from < open && wide(from)+4 > width {
		from++
	}
	var out []tabLabel
	if from > 0 {
		out = append(out, tabLabel{text: "‹", hidden: true})
	}
	for i := from; i < len(labels); i++ {
		out = append(out, tabLabel{text: labels[i], open: i == open})
	}
	return out
}

// buttonLines lays out what a page offers to run, with what the page says about it in a column.
func buttonLines(items []map[string]any, width int) []line {
	wide := 0
	for _, it := range items {
		wide = max(wide, render.StringWidth(buttonLabel(it)))
	}
	wide = min(wide, max(12, width/2))
	var out []line
	for _, it := range items {
		out = append(out, line{
			text: "  ▶ " + cell(buttonLabel(it), wide), tone: toneOf(it["tone"], "accent"), raised: true, weight: "bold",
			after: strings.TrimSpace(domain.FormatValue(it["desc"])),
			act:   action{kind: actButton, label: buttonLabel(it), action: strings.TrimSpace(domain.FormatValue(it["action"])), args: argsOf(it), fill: domain.Truthy(it["prompt"])},
		})
	}
	return out
}

func sectionTitle(blk map[string]any) string {
	return cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), "Section")
}

func buttonLabel(it map[string]any) string {
	return cmp.Or(strings.TrimSpace(domain.FormatValue(it["label"])), domain.HumanName(domain.FormatValue(it["action"])))
}

func argsOf(it map[string]any) map[string]any {
	args, _ := cloneValue(it["args"]).(map[string]any)
	return args
}

func whereOf(blk map[string]any) map[string]any {
	where, _ := blk["where"].(map[string]any)
	return where
}

// semantic is a word of a page or of a record as a tone. The names of what the program itself draws, such as
// the focus, are none.
func semantic(word string) string {
	switch word = strings.ToLower(strings.TrimSpace(word)); word {
	case "text", "dim", "bg", "surface", "surfacehi", "border", "focus", "focusbg":
		return "muted"
	}
	return word
}

func toneOf(tone any, other string) string {
	switch strings.ToLower(strings.TrimSpace(domain.FormatValue(tone))) {
	case "success", "ok", "emerald":
		return "emerald"
	case "warn", "warning", "amber":
		return "amber"
	case "danger", "error", "rose":
		return "rose"
	case "accent", "violet", "primary":
		return "accent"
	case "cyan", "info":
		return "cyan"
	}
	return other
}

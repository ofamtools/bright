package custom

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/queues"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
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
	closed bool           // of a section
	tab    int            // of tabs: the open one
	tabs   int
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

type badge struct {
	text   string
	fg, bg vt.Color
	bold   bool
}

// line is one laid-out row of a page: a text, badges after it, and a dim text after those.
type line struct {
	text   string
	fg     vt.Color
	bg     vt.Color
	attrs  vt.Attr
	rule   bool
	badges []badge
	after  string
	act    action
	more   bool // it goes on with the line above
	inside []container
	lead   string // what stands before rich, which is the rest of text
	rich   *view.RichLine
}

// isPlace reports whether a key does something with a line, once for a text of several lines.
func isPlace(l line) bool { return l.act.kind != actNone && !l.more }

// wholeText is all that a line says, with its badges.
func wholeText(l line) string {
	text := l.text
	for _, b := range l.badges {
		text += " " + b.text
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
	pal    render.Palette
	s      page.Snapshot
	folds  folds
	checks []check
}

func pageLines(rec domain.Record, width int, pal render.Palette, s page.Snapshot, f folds) []line {
	w := max(16, width)
	if hasBlocks(rec) {
		lay := layout{rec: rec, pal: pal, s: s, folds: f, checks: checksOf(rec)}
		if lines := lay.blocks(blocksOf(rec.Props["blocks"]), nil, w, rec.ID, nil); len(lines) > 0 {
			return lines
		}
	}
	if body := rec.StringProp("body"); strings.TrimSpace(body) != "" {
		lines := markdownLines(s, body, w, pal, "")
		if hasBlocks(rec) { // there are some, but they show nothing
			return withoutTicks(lines)
		}
		return lines
	}
	if summary := strings.TrimSpace(rec.StringProp("summary")); summary != "" {
		return withoutTicks(markdownLines(s, summary, w, pal, ""))
	}
	return []line{{text: "(empty page — press e to edit or update via `bright page update`)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic}}
}

// withoutTicks is for a text that is not the one that a tick would be saved in.
func withoutTicks(lines []line) []line {
	for i := range lines {
		if lines[i].act.kind == actTick {
			lines[i].act = action{}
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

// written lays out a text that somebody wrote like wrapped, with its Markdown and its references.
func written(s page.Snapshot, lead, text string, width int, l line, act action) []line {
	in := render.StringWidth(lead)
	rows := view.Rich(s, refpill.For(s).Names(), text, max(8, width-in))
	if len(rows) == 0 {
		return wrapped(lead, text, width, l, act)
	}
	var out []line
	for i, row := range rows {
		l.text, l.lead, l.rich, l.act, l.more = lead+row.Text(), lead, &row, act, i > 0
		out = append(out, l)
		lead = strings.Repeat(" ", in)
	}
	return out
}

// cell is a text of exactly w cells, cut if it is longer.
func cell(text string, w int) string {
	return runewidth.FillRight(runewidth.Truncate(text, w, "…"), w)
}

func checkLines(c check, width int, pal render.Palette) []line {
	glyph, fg := "  ○ ", pal.Text
	if c.done {
		glyph, fg = "  ✓ ", pal.Emerald
	}
	return wrapped(glyph, c.label, width, line{fg: fg, bg: pal.Bg}, action{kind: actTick, id: c.at, label: c.label, done: c.done})
}

func countBadge(done, total int, pal render.Palette) badge {
	bg := pal.Amber
	if done == total {
		bg = pal.Emerald
	}
	return badge{text: fmt.Sprintf("%d/%d", done, total), fg: pal.Bg, bg: bg, bold: true}
}

// markdownLines lays out a text. at is the place of its block, for its checkboxes.
func markdownLines(s page.Snapshot, md string, width int, pal render.Palette, at string) []line {
	rawLines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var out []line
	inCode := false
	for idx, raw := range rawLines {
		trim := strings.TrimSpace(raw)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			if inCode {
				lang := strings.TrimSpace(strings.TrimPrefix(trim, "```"))
				lbl := "── code ──"
				if lang != "" {
					lbl = "── " + lang + " ──"
				}
				out = append(out, line{text: lbl, fg: pal.Cyan, bg: pal.Surface, attrs: vt.AttrBold})
			} else {
				out = append(out, line{text: "", fg: pal.Muted, bg: pal.Bg})
			}
			continue
		}
		if inCode {
			for _, wl := range render.Wrap("  "+raw, width) {
				out = append(out, line{text: wl, fg: pal.Emerald, bg: pal.Surface})
			}
			continue
		}
		switch {
		case trim == "":
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})
		case trim == "---" || trim == "***" || trim == "___":
			out = append(out, line{rule: true, fg: pal.Border, bg: pal.Bg})
		case strings.HasPrefix(trim, "### "):
			for _, wl := range render.Wrap(strings.TrimPrefix(trim, "### "), width) {
				out = append(out, line{text: wl, fg: pal.Cyan, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "## "):
			if len(out) > 0 && out[len(out)-1].text != "" {
				out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})
			}
			for _, wl := range render.Wrap(strings.TrimPrefix(trim, "## "), width) {
				out = append(out, line{text: wl, fg: pal.Accent, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "# "):
			for _, wl := range render.Wrap(strings.TrimPrefix(trim, "# "), width) {
				out = append(out, line{text: wl, fg: pal.Amber, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "> "):
			for _, wl := range render.Wrap("│ "+strings.TrimPrefix(trim, "> "), width) {
				out = append(out, line{text: wl, fg: pal.Amber, bg: pal.Surface})
			}
		case isBox(trim):
			label, done, _ := boxOf(trim)
			out = append(out, checkLines(check{at: fmt.Sprintf("%s#%d", at, idx), label: label, done: done}, width, pal)...)
		case strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* "):
			out = append(out, written(s, "  • ", trim[2:], width, line{fg: pal.Text, bg: pal.Bg}, linkIn(trim))...)
		case strings.HasPrefix(trim, "|") && strings.HasSuffix(trim, "|"):
			fg := pal.TextDim
			var attrs vt.Attr
			if strings.Contains(trim, "---") {
				fg = pal.Border
			}
			out = append(out, line{text: render.Truncate(trim, width), fg: fg, bg: pal.Surface, attrs: attrs})
		default:
			out = append(out, written(s, "", raw, width, line{fg: pal.Text, bg: pal.Bg}, linkIn(raw))...)
		}
	}
	return out
}

func isBox(trim string) bool { _, _, ok := boxOf(trim); return ok }

// blocks lays out a list of blocks at path. in names what they are in, for the sections and tabs
// of the list: those go by their names, so that a new block above them does not move a fold.
func (lay layout) blocks(blocks []any, path []blockStep, width int, in string, inside []container) []line {
	pal, s := lay.pal, lay.s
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
			fg := pal.Accent
			if lvl == 1 {
				fg = pal.Amber
			} else if lvl >= 3 {
				fg = pal.Cyan
			}
			if len(out) > 0 && out[len(out)-1].text != "" {
				out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})
			}
			for _, wl := range render.Wrap(txt, width) {
				out = append(out, line{text: wl, fg: fg, bg: pal.Bg, attrs: vt.AttrBold})
			}

		case "text", "markdown":
			out = append(out, markdownLines(lay.s, domain.FormatValue(blk["text"]), width, pal, pathKey(at))...)

		case "callout":
			fg := toneColor(blk["tone"], pal, pal.Cyan)
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: "▌ " + title, fg: fg, bg: pal.Surface, attrs: vt.AttrBold})
			}
			for _, wl := range render.Wrap("▌ "+domain.FormatValue(blk["text"]), width) {
				out = append(out, line{text: wl, fg: pal.Text, bg: pal.Surface})
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "metrics", "kpi":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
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
					out = append(out, line{text: wl, fg: pal.Cyan, bg: pal.Surface, attrs: vt.AttrBold})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "progress":
			title := strings.TrimSpace(domain.FormatValue(blk["title"]))
			auto := strings.ToLower(strings.TrimSpace(domain.FormatValue(blk["auto"])))
			val, maxVal := 0, 100
			if auto == "checklist" {
				val, maxVal = ticked(lay.checks)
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
			label := fmt.Sprintf("  %s  %3d%% (%d/%d)", bar, pct, val, maxVal)
			if title != "" {
				label = fmt.Sprintf("  %s  %s  %3d%% (%d/%d)", title, bar, pct, val, maxVal)
			}
			fg := pal.Cyan
			if pct == 100 && maxVal > 0 {
				fg = pal.Emerald
			}
			out = append(out, line{text: render.Truncate(label, width), fg: fg, bg: pal.Bg, attrs: vt.AttrBold})
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "kv":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			for _, it := range decodeBlocks(blk["items"]) {
				k := domain.FormatValue(it["key"])
				v := domain.FormatValue(it["value"])
				fg := pal.Text
				if tone := strings.TrimSpace(domain.FormatValue(it["tone"])); tone != "" {
					fg = pal.SemanticColor(tone)
				}
				out = append(out, wrapped("  "+cell(k, 18)+" ", v, width, line{fg: fg, bg: pal.Bg}, linkIn(v))...)
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "checklist":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			for n, raw := range blocksOf(blk["items"]) {
				if it, ok := raw.(map[string]any); ok {
					out = append(out, checkLines(check{at: checkAt(at, n), label: itemLabel(it), done: domain.Truthy(it["done"])}, width, pal)...)
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "actions":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			out = append(out, buttonLines(decodeBlocks(blk["items"]), width, pal)...)
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "section":
			title := sectionTitle(blk)
			id := name(blk, title)
			closed := lay.folds.isClosed(id, domain.Truthy(blk["collapsed"]))
			head := line{text: "▾ " + cell(title, wide), fg: pal.Accent, bg: pal.Surface, attrs: vt.AttrBold, after: strings.TrimSpace(domain.FormatValue(blk["summary"])),
				act: action{kind: actSection, id: id, label: title, closed: closed}}
			if closed {
				head.text = "▸ " + cell(title, wide)
			}
			if done, total := ticked(lay.checksIn(at)); total > 0 {
				head.badges = []badge{countBadge(done, total, pal)}
			}
			out = append(out, head)
			if closed {
				out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})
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
				out = append(out, line{badges: tabBadges(labels, open, width, pal), bg: pal.Bg, act: action{kind: actTabs, id: id, label: labels[open], tab: open, tabs: len(tabs)}})
				out = append(out, line{rule: true, fg: pal.Border, bg: pal.Bg})
			}
			for i, raw := range tabs {
				tab, ok := raw.(map[string]any)
				if !ok || i != open && !lay.folds.everything() {
					continue
				}
				if lay.folds.everything() {
					out = append(out, line{text: labels[i], fg: pal.Accent, bg: pal.Surface, attrs: vt.AttrBold})
				}
				tabAt := append(at[:len(at):len(at)], blockStep{"tabs", i})
				out = append(out, lay.blocks(blocksOf(tab["blocks"]), tabAt, width, fmt.Sprintf("%s/%d", id, i), append(inside[:len(inside):len(inside)], container{id, i}))...)
			}
			out = append(out, lay.space(out)...)

		case "table":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			cols := domain.Strings(blk["columns"])
			var rows [][]string
			if rawRows, ok := blk["rows"].([]any); ok {
				for _, rr := range rawRows {
					rows = append(rows, domain.Strings(rr))
				}
			}
			colCount := len(cols)
			for _, rr := range rows {
				if len(rr) > colCount {
					colCount = len(rr)
				}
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
					out = append(out, line{text: fmtRow(cols), fg: pal.Amber, bg: pal.Surface, attrs: vt.AttrBold})
					out = append(out, line{rule: true, fg: pal.Border, bg: pal.Bg})
				}
				for _, rr := range rows {
					out = append(out, line{text: fmtRow(rr), fg: pal.Text, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "code":
			title := strings.TrimSpace(domain.FormatValue(blk["title"]))
			lang := strings.TrimSpace(domain.FormatValue(blk["lang"]))
			hdr := "── code ──"
			if title != "" {
				hdr = "── " + title + " ──"
			} else if lang != "" {
				hdr = "── " + lang + " ──"
			}
			out = append(out, line{text: hdr, fg: pal.Cyan, bg: pal.Surface, attrs: vt.AttrBold})
			code := strings.ReplaceAll(domain.FormatValue(blk["code"]), "\r\n", "\n")
			for _, cl := range strings.Split(code, "\n") {
				for _, wl := range render.Wrap("  "+cl, width) {
					out = append(out, line{text: wl, fg: pal.Emerald, bg: pal.Surface})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "records":
			rKind := strings.TrimSpace(domain.FormatValue(blk["kind"]))
			limit := 15
			if f, ok := blk["limit"].(float64); ok && f > 0 {
				limit = int(f)
			}
			title := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), "Live "+rKind+" records")
			out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			if rKind != "" {
				if recs := queryRecords(s, rKind, limit, whereOf(blk)); len(recs) > 0 {
					for _, r := range recs {
						stLbl := cmp.Or(r.StringProp("status"), r.StringProp("runStatus"), r.Kind)
						row := "  " + cell(stLbl, 12) + " " + r.Title()
						out = append(out, line{
							text: render.Truncate(row, width),
							fg:   pal.SemanticColor(stLbl),
							bg:   pal.Bg,
							act:  action{kind: actRecord, ref: r.Ref(), label: r.Title()},
						})
					}
				} else {
					out = append(out, line{text: "  (no matching records)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "run":
			run, ok := blockRun(blk, s)
			title := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), run.Title(), "Run")
			head := line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold}
			if ok {
				head.act = action{kind: actRecord, ref: run.Ref(), label: title}
			}
			out = append(out, head)
			if !ok {
				out = append(out, line{text: "  (it has not run yet)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic})
			} else {
				for _, step := range queues.StepTexts(run, s, width) {
					out = append(out, line{text: step, fg: pal.Text, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "pipeline":
			id := domain.FormatValue(blk["id"])
			pipe, ok := s.Record(domain.Ref{Kind: "pipeline", ID: id})
			head := line{text: cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), pipe.Title(), id), fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold}
			if ok {
				head.act = action{kind: actRecord, ref: pipe.Ref(), label: head.text}
			}
			out = append(out, head)
			if !ok {
				out = append(out, line{text: "  (there is no such pipeline)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic})
			} else {
				for _, text := range queues.StartTexts(pipe, s) {
					out = append(out, line{text: "  " + text, fg: pal.Text, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "divider":
			out = append(out, line{rule: true, fg: pal.Border, bg: pal.Bg})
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
	return []line{{fg: lay.pal.Text, bg: lay.pal.Bg}}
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

// tabBadges are the tabs side by side. When there is no room for all, those before the open one
// make way for it.
func tabBadges(labels []string, open, width int, pal render.Palette) []badge {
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
	var out []badge
	if from > 0 {
		out = append(out, badge{text: "‹", fg: pal.Muted, bg: pal.Bg})
	}
	for i := from; i < len(labels); i++ {
		b := badge{text: labels[i], fg: pal.TextDim, bg: pal.SurfaceHi}
		if i == open {
			b = badge{text: labels[i], fg: pal.Bg, bg: pal.Accent, bold: true}
		}
		out = append(out, b)
	}
	return out
}

// buttonLines lays out what a page offers to run, with what the page says about it in a column.
func buttonLines(items []map[string]any, width int, pal render.Palette) []line {
	wide := 0
	for _, it := range items {
		wide = max(wide, render.StringWidth(buttonLabel(it)))
	}
	wide = min(wide, max(12, width/2))
	var out []line
	for _, it := range items {
		out = append(out, line{
			text: "  ▶ " + cell(buttonLabel(it), wide), fg: toneColor(it["tone"], pal, pal.Accent), bg: pal.Surface, attrs: vt.AttrBold,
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

func toneColor(tone any, pal render.Palette, other vt.Color) vt.Color {
	switch strings.ToLower(strings.TrimSpace(domain.FormatValue(tone))) {
	case "success", "ok", "emerald":
		return pal.Emerald
	case "warn", "warning", "amber":
		return pal.Amber
	case "danger", "error", "rose":
		return pal.Rose
	case "accent", "violet", "primary":
		return pal.Accent
	case "cyan", "info":
		return pal.Cyan
	}
	return other
}

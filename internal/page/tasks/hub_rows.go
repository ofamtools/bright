package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// hubLine is one line of the open tab. owner is the row it belongs to, or -1.
type hubLine struct {
	owner     int
	starred   bool
	prefix    string
	prefixCol vt.Color
	prefixB   bool
	text      string
	textCol   vt.Color
	textAttr  vt.Attr
	tag       string
	tagCol    vt.Color
	meta      string
	columns   bool               // the tag and meta stand in the columns of the list
	dimmed    bool               // belongs to another task, drawn muted without bold
	spans     []hubSpan          // instead of the text
	md        *view.MarkdownLine // draws the text, with its bold and code parts
	subagents domain.Record      // the line is that of the subagents of this pane
}

// rowView is what the lines of a record depend on besides the record itself.
type rowView struct {
	s        page.Snapshot
	pal      render.Palette
	w        int // cells after the star gutter
	classic  bool
	detailed bool // on the tab of its own group, not on the overview
	expanded bool
	dimmed   bool
	depth    int
	trees    laneTrees
}

func (v rowView) lines(r domain.Record) []hubLine {
	switch r.Kind {
	case "turn":
		if v.classic || v.detailed || v.expanded {
			return v.chatLines(r)
		}
		return v.turnLines(r)
	case "pane":
		return v.paneLines(r)
	case "lane", "run":
		return v.laneLines(r)
	}
	return v.artifactLines(r)
}

func stepGlyph(status string, pal render.Palette) (string, vt.Color) {
	switch status {
	case "passed", "done":
		return "✓ ", pal.StatusColor(status)
	case "merged":
		return "⎇ ", pal.StatusColor("merged")
	case "running", "working", "active", "waiting":
		return "● ", pal.StatusColor(status)
	case "review", "gate_api":
		return "◉ ", pal.StatusColor(status)
	case "failed", "blocked", "cancelled":
		return "✗ ", pal.StatusColor(status)
	case "needs_input":
		return "? ", pal.StatusColor("needs_input")
	case "parked":
		return "⏸ ", pal.StatusColor("parked")
	default:
		return "○ ", pal.Muted
	}
}

func finishedStatus(status string) bool {
	return slices.Contains([]string{"done", "merged", "passed", "cancelled", "exited", "parked"}, status)
}

type speaker struct {
	label, text string
	labelCol    vt.Color
	textCol     vt.Color
	preview     int
	markdown    bool
}

func (v rowView) speakers(r domain.Record) []speaker {
	answer := domain.AnswerWithNote(r)
	if !v.expanded {
		answer = domain.TurnAnswer(r)
	}
	all := []speaker{
		{"[You]", r.StringProp("prompt"), v.pal.Cyan, v.pal.Text, 2, false},
		{"[Agent · " + cmp.Or(r.StringProp("harness"), "agent") + "]", answer, v.pal.Emerald, v.pal.TextDim, 3, domain.AnswerFromAgent(r)},
	}
	return slices.DeleteFunc(all, func(sp speaker) bool { return strings.TrimSpace(sp.text) == "" })
}

// chatLines is a thread as a conversation: who speaks, then what they say below it.
func (v rowView) chatLines(r domain.Record) []hubLine {
	pal := v.pal
	var lines []hubLine
	for i, sp := range v.speakers(r) {
		indent, wrapped := "    ", []string(nil)
		var styled []view.MarkdownLine // of a whole answer
		if v.classic {
			indent = "  "
		}
		labelW := runewidth.StringWidth(sp.label) + 1
		switch {
		case v.expanded && sp.markdown:
			w := len(indent)
			if v.classic {
				w = labelW
			}
			styled = view.Written(view.StyleOf(v.s), refpill.For(v.s), sp.text, max(10, v.w-w), pal, sp.textCol)
			for _, ml := range styled {
				wrapped = append(wrapped, ml.Text)
			}
		case v.expanded && v.classic:
			wrapped = wrapText(sp.text, max(10, v.w-labelW))
		case v.expanded:
			wrapped = wrapText(sp.text, max(10, v.w-len(indent)))
		case v.classic:
			wrapped = []string{firstLine(sp.text)}
		default:
			wrapped = previewText(sp.text, max(10, v.w-len(indent)), sp.preview)
		}
		var attr vt.Attr
		if v.classic && i == 0 && sp.preview == 2 {
			attr = vt.AttrBold
		}
		if !v.classic {
			lines = append(lines, hubLine{prefix: "  ", text: sp.label, textCol: sp.labelCol, textAttr: vt.AttrBold, columns: i == 0})
		}
		for li, wl := range wrapped {
			ln := hubLine{prefix: indent, prefixCol: pal.Muted, text: wl, textCol: sp.textCol, textAttr: attr}
			if styled != nil {
				ln.md = &styled[li]
				if ln.textCol = styled[li].FG; styled[li].Bold {
					ln.textAttr = vt.AttrBold
				}
			}
			if v.classic && li == 0 {
				ln.prefix, ln.prefixCol, ln.prefixB = sp.label+" ", sp.labelCol, true
			}
			lines = append(lines, ln)
		}
	}
	if len(lines) == 0 {
		lines = append(lines, hubLine{text: r.Title(), textCol: pal.Text, columns: !v.classic})
		if !v.classic {
			lines[0].prefix = "  "
		}
	}
	if v.classic && !v.detailed {
		return lines
	}
	status, meta := r.StringProp("status"), v.s.PaneTitle(r.StringProp("paneId"))
	at := &lines[0]
	if v.classic {
		if meta != "" {
			meta = "· " + meta
		}
		lines = append(lines, hubLine{prefix: "  ", prefixCol: pal.Muted, prefixB: true})
		at = &lines[len(lines)-1]
	}
	at.tag, at.tagCol, at.meta = status, pal.SemanticColor(status), meta
	if r.BoolProp("unread") {
		at.prefix, at.prefixCol, at.prefixB = "● ", pal.Amber, true
		if !v.classic {
			at.text, at.textCol = at.text+" · unread", pal.Amber
		}
	}
	return lines
}

// turnLines is a thread in two lines, among the other rows of the overview.
func (v rowView) turnLines(r domain.Record) []hubLine {
	said := v.speakers(r)
	status := r.StringProp("status")
	head := hubLine{
		prefix: "≡ ", prefixCol: v.pal.Accent, prefixB: true, text: r.Title(), textCol: v.pal.Text,
		tag: status, tagCol: v.pal.SemanticColor(status), meta: v.s.PaneTitle(r.StringProp("paneId")), columns: true,
	}
	if r.BoolProp("unread") {
		head.prefix, head.prefixCol, head.textAttr = "● ", v.pal.Amber, vt.AttrBold
		head.tag, head.tagCol = "unread", v.pal.Amber
	}
	if len(said) == 0 {
		return []hubLine{head}
	}
	head.text = firstLine(said[0].text)
	lines := []hubLine{head}
	for _, sp := range said[1:] {
		lines = append(lines, hubLine{prefix: "  ↳ ", prefixCol: v.pal.Muted, text: firstLine(sp.text), textCol: v.pal.Muted})
	}
	return lines
}

func (v rowView) paneLines(r domain.Record) []hubLine {
	pal := v.pal
	status := "exited"
	if lp, ok := livePaneByID(r.ID, v.s); ok && lp.BoolProp("alive") {
		status = lp.StringProp("runStatus")
	}
	col := pal.SemanticColor(status)
	head := hubLine{
		prefix: "▸ ", prefixCol: col, prefixB: true,
		text: r.Title(), textCol: pal.Text, textAttr: vt.AttrBold,
		tag: "[" + status + "]", tagCol: col, meta: strings.TrimSpace(r.StringProp("harness") + " " + r.StringProp("model")),
	}
	cwd := r.StringProp("cwd")
	if !v.classic {
		head.prefix, head.prefixCol = stepGlyph(status, pal)
		head.tag, head.meta, head.columns = status, joinParts(r.StringProp("harness"), r.StringProp("model")), true
		if finishedStatus(status) {
			head.textCol = pal.TextDim
		}
		cwd = domain.ShortCwd(cwd)
	}
	lines := []hubLine{head}
	if dotstrip.SubagentRows(r, v.s) > 0 {
		lines = append(lines, hubLine{prefix: strings.Repeat(" ", runewidth.StringWidth(head.prefix)), subagents: r})
	}
	if v.detailed && cwd != "" {
		lines = append(lines, hubLine{prefix: "  ", prefixCol: pal.Muted, text: cwd, textCol: pal.Muted})
	}
	if status == "exited" {
		return lines
	}
	tail := v.s.RecentLines(r.ID, 4)
	if len(tail) == 0 {
		return append(lines, hubLine{prefix: "  │ ", prefixCol: pal.Border, text: "(awaiting agent output…)", textCol: pal.Muted, textAttr: vt.AttrItalic})
	}
	if !v.detailed {
		tail = tail[len(tail)-1:]
	}
	for _, tl := range tail {
		lines = append(lines, hubLine{prefix: "  │ ", prefixCol: pal.Border, text: tl, textCol: pal.TextDim})
	}
	return lines
}

func joinParts(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" }), " · ")
}

func (v rowView) laneLines(r domain.Record) []hubLine {
	pal, prop := v.pal, r.StringProp
	st, child := domain.LaneStatus(r), prop("parentId") != ""
	steps := domain.ParseStepLogs(r)
	head := hubLine{
		prefix: "∥ ", prefixCol: pal.Cyan, prefixB: true,
		text: r.Title(), textCol: pal.Text, textAttr: vt.AttrBold,
		tag: st, tagCol: pal.SemanticColor(st),
	}
	indent := ""
	if v.classic {
		if r.Kind == "run" {
			head.prefix, head.prefixCol = "⟳ ", pal.Blue
		}
		if child {
			head.prefix, head.prefixCol, head.prefixB = "  └ ", pal.Muted, false
		}
		head.meta = strings.TrimSpace(prop("currentStep") + " " + prop("branch"))
	} else {
		indent = strings.Repeat("  ", min(v.depth, max(0, v.w/8)))
		glyph, col := stepGlyph(st, pal)
		if v.dimmed {
			head.prefix, head.prefixCol, head.prefixB = indent+glyph, pal.Muted, false
			head.textCol, head.textAttr = pal.Muted, 0
			head.tagCol = pal.Muted
			head.meta = prop("branch")
			head.columns, head.dimmed = true, true
			return []hubLine{head}
		}
		head.prefix, head.prefixCol, head.columns = indent+glyph, col, true
		if finishedStatus(st) {
			head.textCol = pal.TextDim
		}
		step := prop("currentStep")
		if v.detailed && len(steps) > 0 { // the strip below shows it
			step = ""
		}
		kind := ""
		if r.Kind == "run" {
			kind = "run"
		}
		head.meta = joinParts(kind, prop("branch"), step)
	}
	lines := []hubLine{head}
	if !v.detailed {
		return lines
	}
	pane := v.s.PaneTitle(hubPaneID(r))
	if v.classic {
		for _, log := range steps {
			sg, sc := stepGlyph(log.Status, pal)
			lines = append(lines, hubLine{prefix: "  " + sg, prefixCol: sc, text: log.Name, textCol: pal.TextDim, tag: log.Status, tagCol: sc})
		}
		if pane != "" {
			lines = append(lines, hubLine{prefix: "  ▸ ", prefixCol: pal.Cyan, text: pane, textCol: pal.Cyan})
		}
		for _, wt := range v.trees.all {
			lines = append(lines, hubLine{prefix: "  ⎇ ", prefixCol: pal.Muted, text: strings.TrimSpace(wt.StringProp("branch") + " " + wt.StringProp("path")), textCol: pal.Muted})
		}
		return lines
	}
	indent += "  "
	room := max(8, v.w-len(indent))
	var strip, places [][]hubSpan
	for _, log := range steps {
		sg, sc := stepGlyph(log.Status, pal)
		name := hubSpan{text: runewidth.Truncate(firstLine(log.Name), room-2, "…"), col: pal.TextDim}
		switch log.Status {
		case "running", "failed", "blocked":
			name.col, name.attr = pal.Text, vt.AttrBold
		case "", "pending", "queued":
			name.col = pal.Muted
		}
		strip = append(strip, []hubSpan{{text: sg, col: sc, attr: vt.AttrBold}, name})
	}
	if pane != "" {
		places = append(places, []hubSpan{{text: runewidth.Truncate("▸ "+pane, room, "…"), col: pal.Cyan}})
	}
	if src, ok := v.s.(page.Releases); ok {
		if out := src.OutInShort(r.Ref()); out != "" {
			places = append(places, []hubSpan{{text: runewidth.Truncate("⬢ "+out, room, "…"), col: pal.Muted}})
		}
	}
	for _, tree := range v.places(r) {
		places = append(places, []hubSpan{{text: runewidth.Truncate(tree, room, "…"), col: pal.Muted}})
	}
	for _, chips := range [][][]hubSpan{strip, places} {
		for _, spans := range flowChips(chips, room) {
			lines = append(lines, hubLine{prefix: indent, spans: spans})
		}
	}
	return lines
}

// places names the first worktrees of a lane.
func (v rowView) places(r domain.Record) []string {
	var out []string
	for i, wt := range v.trees.own {
		if i == 2 {
			return append(out, fmt.Sprintf("+%d more", len(v.trees.own)-i))
		}
		branch := wt.StringProp("branch")
		if branch == r.StringProp("branch") { // it is in the row already
			branch = ""
		}
		if name := strings.TrimSpace(branch + " " + domain.ShortCwd(wt.StringProp("path"))); name != "" {
			out = append(out, "⎇ "+name)
		}
	}
	return out
}

func (v rowView) artifactLines(r domain.Record) []hubLine {
	pal, prop := v.pal, r.StringProp
	icon, color := v.s.Style(r.Kind)
	st := prop("status")
	head := hubLine{
		prefix: icon + " ", prefixCol: pal.SemanticColor(color), prefixB: true,
		text: r.Title(), textCol: pal.Text, textAttr: vt.AttrBold,
		tag: st, tagCol: pal.SemanticColor(st), columns: !v.classic,
	}
	prefixW := runewidth.StringWidth(head.prefix)
	room := max(8, v.w-prefixW)
	lines := []hubLine{head}
	for _, wl := range v.artifactDetail(r, room) {
		lines = append(lines, hubLine{prefix: strings.Repeat(" ", prefixW), prefixCol: pal.Muted, text: wl.text, textCol: pal.Muted, md: wl.md})
	}
	return lines
}

// artifactDetail is what an artifact says besides its title: all of it when it is expanded,
// or else the start of the first part.
func (v rowView) artifactDetail(r domain.Record, room int) []detailLine {
	prop := r.StringProp
	var parts []string
	raw := map[string]bool{} // the parts that are not Markdown
	for _, name := range []string{"path", "details", "summary", "url", "body", "answer", "notes", "code"} {
		text := strings.TrimSpace(prop(name))
		if text == "" || text == strings.TrimSpace(r.Title()) || slices.Contains(parts, text) {
			continue
		}
		parts = append(parts, text)
		raw[text] = name == "path" || name == "url" || name == "code"
	}
	if len(parts) == 0 {
		// A title that is a cut-off path or link still has to be readable.
		whole := strings.TrimSpace(cmp.Or(prop("path"), prop("url")))
		titleW := room
		if st := prop("status"); st != "" {
			titleW = max(8, room-runewidth.StringWidth(st)-2)
		}
		if runewidth.StringWidth(whole) <= titleW {
			return nil
		}
		parts, raw[whole] = []string{whole}, true
	}
	if v.expanded {
		var lines []detailLine
		for i, part := range parts {
			if i > 0 {
				lines = append(lines, detailLine{})
			}
			if raw[part] {
				lines = append(lines, plainLines(wrapText(part, room))...)
				continue
			}
			for _, ml := range view.Written(view.StyleOf(v.s), refpill.For(v.s), part, room, v.pal, v.pal.TextDim) {
				lines = append(lines, detailLine{text: ml.Text, md: &ml})
			}
		}
		return lines
	}
	if !raw[parts[0]] {
		parts[0] = view.Unmarked(parts[0])
	}
	limit := 1
	if v.classic && v.detailed {
		limit = 12
	} else if v.classic {
		limit = 4
	} else {
		parts[0] = domain.ShortCwd(parts[0])
	}
	lines := previewText(parts[0], room, limit)
	if !v.classic && len(parts) > 1 && len(lines) == 1 && !strings.HasSuffix(lines[0], "…") {
		lines[0] = runewidth.Truncate(lines[0], max(1, room-2), "") + " …"
	}
	return plainLines(lines)
}

// detailLine is a line below the title of an artifact, plain or of a Markdown text.
type detailLine struct {
	text string
	md   *view.MarkdownLine
}

func plainLines(texts []string) []detailLine {
	out := make([]detailLine, len(texts))
	for i, text := range texts {
		out[i].text = text
	}
	return out
}

package neon

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

type agentSessionRow struct {
	id     string
	file   string
	model  string
	turns  int
	tokens int
	cost   string
	status string
}

type agentToolItem struct {
	group   string
	name    string
	summary string
	enabled bool
	asks    bool
}

type agentList struct {
	tab        int // 0=sessions, 1=tools checklist
	sessions   []agentSessionRow
	archived   []agentSessionRow
	tools      []agentToolItem
	sel        int
	filtering  bool
	filterBuf  *textedit.Buffer
	statusNote string
}

func newAgentList() proto.Component {
	return &agentList{
		tab:       0,
		filterBuf: textedit.New(""),
		sessions: []agentSessionRow{
			{id: "s-01", file: "fix-pane-resize-race.jsonl", model: "claude-opus-4.7", turns: 14, tokens: 18400, cost: "$0.21", status: "active"},
			{id: "s-02", file: "pr-418-review-pass.jsonl", model: "gemini-4-neon", turns: 9, tokens: 12100, cost: "$0.14", status: "done"},
			{id: "s-03", file: "pipeline-retry-audit.jsonl", model: "gpt-5.4-codex", turns: 22, tokens: 41200, cost: "$0.48", status: "compacted"},
			{id: "s-04", file: "doc-keybind-spec.jsonl", model: "claude-opus-4.7", turns: 6, tokens: 6400, cost: "$0.07", status: "done"},
			{id: "s-05", file: "triage-q19-questions.jsonl", model: "gemini-4-neon", turns: 11, tokens: 15800, cost: "$0.19", status: "active"},
			{id: "s-06", file: "vt-color-bench.jsonl", model: "gpt-5.4-codex", turns: 17, tokens: 29500, cost: "$0.33", status: "paused"},
		},
		tools: []agentToolItem{
			{group: "Server", name: "openrouter:web_search", summary: "Domain-filtered web lookup", enabled: true},
			{group: "Server", name: "openrouter:datetime", summary: "Timezone-aware clock", enabled: true},
			{group: "Client", name: "file_read", summary: "Read files with offset/limit", enabled: true},
			{group: "Client", name: "file_edit", summary: "Search-and-replace with diff", enabled: true},
			{group: "Client", name: "grep", summary: "Regex content search", enabled: true},
			{group: "Client", name: "shell", summary: "Run commands with timeout", enabled: true, asks: true},
			{group: "Client", name: "sub_agent", summary: "Delegate task to child agent", enabled: false},
			{group: "Harness", name: "session_jsonl", summary: "Append-only JSONL history", enabled: true},
			{group: "Harness", name: "context_compaction", summary: "Summarize older turns at 80%", enabled: false},
			{group: "Harness", name: "at_file_refs", summary: "Attach @path to next prompt", enabled: true},
		},
	}
}

func (l *agentList) Title() string { return "Sessions & Tool Checklist" }
func (l *agentList) Blurb() string {
	return "Switch between JSONL conversation logs and the interactive tool/module checklist."
}
func (l *agentList) Kind() proto.Kind { return proto.KindList }

func (l *agentList) Hints() []proto.Hint {
	if l.filtering {
		return []proto.Hint{
			{Key: "type", Label: "filter"},
			{Key: "enter", Label: "apply"},
			{Key: "esc", Label: "clear"},
		}
	}
	if l.tab == 0 {
		return []proto.Hint{
			{Key: "j/k", Label: "move"},
			{Key: "enter", Label: "resume"},
			{Key: "/", Label: "filter"},
			{Key: "d/u", Label: "archive/undo"},
			{Key: "tab", Label: "tools checklist"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "move"},
		{Key: "space/enter", Label: "toggle ON/OFF"},
		{Key: "/", Label: "filter"},
		{Key: "tab", Label: "sessions"},
	}
}

func (l *agentList) filteredSessionIndices() []int {
	q := strings.ToLower(strings.TrimSpace(l.filterBuf.String()))
	var out []int
	for i, s := range l.sessions {
		if q == "" || strings.Contains(strings.ToLower(s.file+" "+s.model+" "+s.status), q) {
			out = append(out, i)
		}
	}
	return out
}

func (l *agentList) filteredToolIndices() []int {
	q := strings.ToLower(strings.TrimSpace(l.filterBuf.String()))
	var out []int
	for i, t := range l.tools {
		if q == "" || strings.Contains(strings.ToLower(t.group+" "+t.name+" "+t.summary), q) {
			out = append(out, i)
		}
	}
	return out
}

func (l *agentList) visibleCount() int {
	if l.tab == 0 {
		return len(l.filteredSessionIndices())
	}
	return len(l.filteredToolIndices())
}

func (l *agentList) Handle(k keymap.Key) bool {
	if l.filtering {
		switch k.Name {
		case "esc":
			l.filtering = false
			l.filterBuf.Clear()
			l.sel = 0
			return true
		case "enter":
			l.filtering = false
			l.clampSel()
			return true
		default:
			if l.filterBuf.HandleReadline(k) {
				l.sel = 0
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		if l.filterBuf.Len() > 0 {
			l.filterBuf.Clear()
			l.sel = 0
			return true
		}
		if l.statusNote != "" {
			l.statusNote = ""
			return true
		}
		return false
	case "tab", "backtab":
		l.tab = 1 - l.tab
		l.sel = 0
		l.statusNote = ""
		return true
	case "/":
		l.filtering = true
		return true
	case "j", "down":
		n := l.visibleCount()
		if n > 0 && l.sel < n-1 {
			l.sel++
		}
		return true
	case "k", "up":
		if l.sel > 0 {
			l.sel--
		}
		return true
	case "g", "home":
		l.sel = 0
		return true
	case "G", "end":
		if n := l.visibleCount(); n > 0 {
			l.sel = n - 1
		}
		return true
	case "enter", "space":
		if l.tab == 0 {
			idx := l.filteredSessionIndices()
			if l.sel >= 0 && l.sel < len(idx) {
				s := l.sessions[idx[l.sel]]
				l.statusNote = fmt.Sprintf("Resumed %s (%s, %d turns)", s.file, s.model, s.turns)
			}
			return true
		}
		idx := l.filteredToolIndices()
		if l.sel >= 0 && l.sel < len(idx) {
			t := &l.tools[idx[l.sel]]
			t.enabled = !t.enabled
			state := "ON"
			if !t.enabled {
				state = "OFF"
			}
			l.statusNote = fmt.Sprintf("%s set to %s", t.name, state)
		}
		return true
	case "d":
		if l.tab == 0 {
			idx := l.filteredSessionIndices()
			if l.sel >= 0 && l.sel < len(idx) {
				real := idx[l.sel]
				removed := l.sessions[real]
				l.archived = append(l.archived, removed)
				l.sessions = append(l.sessions[:real], l.sessions[real+1:]...)
				l.clampSel()
				l.statusNote = "Archived " + removed.file + " (press u to restore)"
			}
			return true
		}
	case "u":
		if l.tab == 0 && len(l.archived) > 0 {
			last := l.archived[len(l.archived)-1]
			l.archived = l.archived[:len(l.archived)-1]
			l.sessions = append(l.sessions, last)
			l.statusNote = "Restored " + last.file
			return true
		}
	}
	return false
}

func (l *agentList) clampSel() {
	n := l.visibleCount()
	if n == 0 {
		l.sel = 0
		return
	}
	if l.sel >= n {
		l.sel = n - 1
	}
}

func (l *agentList) Tick(time.Time) bool { return false }

func (l *agentList) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 12 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Agent List", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Tab header
	x := 1
	tabs := []string{
		fmt.Sprintf("JSONL Sessions (%d)", len(l.sessions)),
		fmt.Sprintf("Tool Checklist (%d/%d)", l.enabledToolCount(), len(l.tools)),
	}
	for i, label := range tabs {
		bg := pal.Bg
		fg := pal.TextDim
		bold := false
		if i == l.tab {
			bg = pal.SurfaceHi
			fg = pal.Cyan
			bold = true
		}
		x = c.badge(x, 0, c.w()-x-1, label, fg, bg, bold)
		x++
	}
	y := 1
	c.hline(1, y, c.w()-2, '─', pal.Border, pal.Bg)
	y++

	// Filter bar if active or non-empty
	if l.filtering || l.filterBuf.Len() > 0 {
		fbg := pal.Surface
		if l.filtering {
			fbg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, fbg, 0)
		c.text(2, y, 2, "/", c.focusFG(), fbg, vt.AttrBold)
		drawInputField(c, 4, y, max(1, c.w()-6), l.filterBuf, "filter by name, model, or group…", l.filtering, fbg)
		y++
	}

	footerH := 1
	if l.statusNote != "" && c.h() >= 8 {
		footerH = 2
	}
	bodyH := max(1, c.h()-y-footerH)
	bodyC := c.sub(0, y, c.w(), bodyH)

	if l.tab == 0 {
		l.drawSessions(bodyC)
	} else {
		l.drawTools(bodyC)
	}

	if l.statusNote != "" && footerH == 2 {
		c.trunc(2, c.h()-2, c.w()-4, "● "+l.statusNote, pal.Emerald, pal.Bg, 0)
	}
	c.drawHintRow(c.h()-1, l.Hints(), pal.Surface)
}

func (l *agentList) enabledToolCount() int {
	n := 0
	for _, t := range l.tools {
		if t.enabled {
			n++
		}
	}
	return n
}

func (l *agentList) drawSessions(c canvas) {
	pal := c.palette()
	idx := l.filteredSessionIndices()
	if len(l.sessions) == 0 {
		c.trunc(2, 1, c.w()-4, "All sessions archived. Press u to restore.", pal.Amber, pal.Bg, vt.AttrItalic)
		return
	}
	if len(idx) == 0 {
		c.trunc(2, 1, c.w()-4, fmt.Sprintf("No sessions match %q. Press esc to clear.", l.filterBuf.String()), pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	y := 0
	showCols := c.w() >= 68
	if c.h() >= 4 {
		c.trunc(3, y, 28, "SESSION FILE", pal.Muted, pal.Bg, vt.AttrBold)
		if showCols {
			c.trunc(33, y, 17, "MODEL", pal.Muted, pal.Bg, vt.AttrBold)
			c.trunc(51, y, 8, "TOKENS", pal.Muted, pal.Bg, vt.AttrBold)
			c.trunc(60, y, 7, "COST", pal.Muted, pal.Bg, vt.AttrBold)
			c.trunc(68, y, max(6, c.w()-69), "STATE", pal.Muted, pal.Bg, vt.AttrBold)
		}
		y++
	}

	avail := max(1, c.h()-y)
	start, end := scrollWindow(l.sel, len(idx), avail)
	for i := start; i < end; i++ {
		s := l.sessions[idx[i]]
		sel := i == l.sel && !l.filtering
		bg := pal.Bg
		fg := pal.Text
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', fg, bg, 0)
		if sel {
			c.cell(1, y, '›', c.focusFG(), bg, vt.AttrBold)
		}
		nameW := c.w() - 4
		if showCols {
			nameW = 29
		}
		c.trunc(3, y, nameW, s.file, fg, bg, vt.AttrBold)
		if showCols {
			c.trunc(33, y, 17, s.model, pal.Cyan, bg, 0)
			c.trunc(51, y, 8, fmtTokens(s.tokens), pal.TextDim, bg, 0)
			c.trunc(60, y, 7, s.cost, pal.TextDim, bg, 0)
			c.trunc(68, y, max(6, c.w()-69), s.status, pal.SemanticColor(s.status), bg, 0)
		}
		y++
	}
}

func (l *agentList) drawTools(c canvas) {
	pal := c.palette()
	idx := l.filteredToolIndices()
	if len(idx) == 0 {
		c.trunc(2, 1, c.w()-4, fmt.Sprintf("No tools match %q. Press esc to clear.", l.filterBuf.String()), pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	y := 0
	if c.h() >= 4 {
		c.trunc(3, y, 4, "ON", pal.Muted, pal.Bg, vt.AttrBold)
		c.trunc(8, y, 8, "GROUP", pal.Muted, pal.Bg, vt.AttrBold)
		c.trunc(17, y, 22, "TOOL / MODULE", pal.Muted, pal.Bg, vt.AttrBold)
		if c.w() >= 54 {
			c.trunc(40, y, c.w()-42, "DESCRIPTION", pal.Muted, pal.Bg, vt.AttrBold)
		}
		y++
	}
	avail := max(1, c.h()-y)
	start, end := scrollWindow(l.sel, len(idx), avail)
	for i := start; i < end; i++ {
		t := l.tools[idx[i]]
		sel := i == l.sel && !l.filtering
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '›', c.focusFG(), bg, vt.AttrBold)
		}

		badge := "OFF"
		badgeCol := pal.Muted
		if t.enabled {
			badge = "ON "
			badgeCol = pal.Emerald
		}
		c.text(3, y, 4, badge, badgeCol, bg, vt.AttrBold)
		c.trunc(8, y, 8, t.group, pal.Violet, bg, 0)
		c.trunc(17, y, 22, t.name, pal.Text, bg, vt.AttrBold)
		if c.w() >= 54 {
			desc := t.summary
			if t.asks {
				desc += " [asks]"
			}
			c.trunc(40, y, c.w()-42, desc, pal.TextDim, bg, 0)
		}
		y++
	}
}

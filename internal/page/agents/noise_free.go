package agents

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
)

const (
	settingNoiseFreeDefault   = "ui.pane_noise_free_default"
	settingNoiseFreePrompts   = "ui.pane_noise_free_prompts"
	settingNoiseFreeResponses = "ui.pane_noise_free_responses"
	settingNoiseFreeArtifacts = "ui.pane_noise_free_artifacts"
	settingNoiseFreeTools     = "ui.pane_noise_free_tools"
	settingNoiseFreeThinking  = "ui.pane_noise_free_thinking"

	defaultNoiseFreeScrollStep = 3
)

var (
	reThinkingBlock = regexp.MustCompile(`(?is)<(thinking|thought|reasoning)>\s*(.*?)\s*</(thinking|thought|reasoning)>`)
	reToolXMLBlock  = regexp.MustCompile(`(?is)<(tool_call|tool_use|tool_result|function_calls)>\s*(.*?)\s*</(tool_call|tool_use|tool_result|function_calls)>`)
	reToolFence     = regexp.MustCompile("(?is)```(?:tool|tool_call|tool_use|tool_result)[^\\n]*\\n(.*?)```")
)

type noiseFreeOptions struct {
	prompts   bool
	responses bool
	artifacts bool
	tools     bool
	thinking  bool
}

func readNoiseFreeOptions(s page.Snapshot) noiseFreeOptions {
	if s == nil {
		return noiseFreeOptions{prompts: true, responses: true}
	}
	return noiseFreeOptions{
		prompts:   s.Flag(settingNoiseFreePrompts, true),
		responses: s.Flag(settingNoiseFreeResponses, true),
		artifacts: s.Flag(settingNoiseFreeArtifacts, false),
		tools:     s.Flag(settingNoiseFreeTools, false),
		thinking:  s.Flag(settingNoiseFreeThinking, false),
	}
}

func (p *Page) isNoiseFree(paneID string, s page.Snapshot) bool {
	if paneID == "" {
		return false
	}
	if override, ok := p.noiseFree[paneID]; ok {
		return override
	}
	if s == nil {
		return false
	}
	return s.Flag(settingNoiseFreeDefault, false)
}

func (p *Page) toggleNoiseFree(paneID string, s page.Snapshot) bool {
	if p.noiseFree == nil {
		p.noiseFree = map[string]bool{}
	}
	if p.noiseFreeScroll == nil {
		p.noiseFreeScroll = map[string]int{}
	}
	next := !p.isNoiseFree(paneID, s)
	p.noiseFree[paneID] = next
	p.noiseFreeScroll[paneID] = 0
	return next
}

// scrollNoiseFree adjusts scrollback offset from bottom (positive scrolls up into older turns;
// negative scrolls down toward the newest turn and re-pins at 0).
func (p *Page) scrollNoiseFree(paneID string, delta int, s page.Snapshot) {
	if paneID == "" || delta == 0 {
		return
	}
	if p.noiseFreeScroll == nil {
		p.noiseFreeScroll = map[string]int{}
	}
	next := p.noiseFreeScroll[paneID] + delta
	if next <= 0 {
		p.noiseFreeScroll[paneID] = 0
		return
	}
	if p.lastW > 0 && p.lastH > 0 {
		maxOff := p.noiseFreeMaxOffset(paneID, p.lastW, p.lastH, s)
		if next > maxOff {
			next = maxOff
		}
	}
	p.noiseFreeScroll[paneID] = max(0, next)
}

func (p *Page) settleNoiseFreeScroll(w, h int, s page.Snapshot) {
	if w <= 0 || h <= 0 || len(p.noiseFreeScroll) == 0 {
		return
	}
	for paneID, off := range p.noiseFreeScroll {
		if off <= 0 {
			continue
		}
		if !p.isNoiseFree(paneID, s) {
			p.noiseFreeScroll[paneID] = 0
			continue
		}
		maxOff := p.noiseFreeMaxOffset(paneID, w, h, s)
		if off > maxOff {
			p.noiseFreeScroll[paneID] = maxOff
		}
	}
}

func (p *Page) noiseFreeMaxOffset(paneID string, w, h int, s page.Snapshot) int {
	pane, inner, ok := p.paneInnerRect(paneID, w, h, s)
	if !ok || inner.W < 4 || inner.H < 2 {
		return 0
	}
	chat, _ := noiseFreeParts(inner, pane, s)
	viewH := max(1, chat.H-1) // bottom 1 row is the Noise-Free footer
	pal := render.DefaultPalette()
	if colors, ok := s.(interface{ ProjectionPalette() render.Palette }); ok {
		pal = colors.ProjectionPalette()
	}
	lines, ready := p.chatLines(pane, inner.W, pal, s)
	if !ready {
		return p.noiseFreeScroll[paneID]
	}
	return max(0, len(lines)-viewH)
}

func (p *Page) paneInnerRect(paneID string, w, h int, s page.Snapshot) (page.Pane, render.Rect, bool) {
	if nestedNavEnabled(s) && p.shell.Tab() == "live" {
		return p.nestedPaneInnerRect(paneID, w, h, s)
	}
	termW, _, ok := p.split(w, h)
	if !ok {
		return page.Pane{}, render.Rect{}, false
	}
	panes := p.workspacePanes(s)
	if len(panes) == 0 {
		return page.Pane{}, render.Rect{}, false
	}
	body := render.Rect{X: 0, Y: 1, W: termW, H: h - 1}
	layout := p.effectiveLayout(s)
	slots := p.slotCount(len(panes), layout)
	active := clamp(p.pane, slots)
	if p.zoomed {
		layout = "focus"
		active = clamp(p.pane, len(panes))
	}
	stripMode := focusStripMode(s)
	showFocusStrip := p.shouldDrawFocusStrip(stripMode, layout, len(panes), body.H)
	if showFocusStrip {
		stripH := focusStripHeight(stripMode, len(panes), body.H)
		body.Y += stripH
		body.H -= stripH
	}
	start, end := 0, len(panes)
	if len(panes) > pageSize && layout != "focus" {
		start = active - active%pageSize
		end = min(start+pageSize, len(panes))
		if !showFocusStrip {
			body.H--
		}
	}
	if active < len(panes) && p.sideDockVisible(s) {
		kids := p.sideDockPanes(panes[active].Record.ID, s)
		if dockH := sideDockHeight(len(kids), body.H); dockH > 0 {
			body.H -= dockH
		}
	}
	count := end - start
	showSlot := p.hasEmptySlot(len(panes), layout) && end == len(panes) && count < pageSize
	tileCount := count
	if showSlot {
		tileCount = count + 1
	}
	for _, t := range tiles(body, tileCount, active-start, layout) {
		idx := start + t.row
		if idx < len(panes) && panes[idx].Record.ID == paneID {
			r := t.rect
			return panes[idx], render.Rect{X: r.X + 1, Y: r.Y + 2, W: r.W - 2, H: r.H - 3}, true
		}
	}
	return page.Pane{}, render.Rect{}, false
}

// nfLine is a single styled row inside a Noise-Free pane viewport.
// Never uses pal.Focus or pal.FocusBg so focus chrome remains exclusive.
type nfLine struct {
	bg         vt.Color
	gutter     string
	gutterFG   vt.Color
	gutterAttr vt.Attr
	prefix     string
	prefixFG   vt.Color
	prefixAttr vt.Attr
	text       string
	textFG     vt.Color
	textAttr   vt.Attr
	rule       bool
	ruleTitle  string
	ruleMeta   string
	md         *view.MarkdownLine
}

type nfToolEntry struct {
	label  string
	status string // "ok", "fail", ""
	output string
}

// The tab count, scroll limits and chat share one chronological index.
// A new snapshot drops all panes, including ones no longer present.
func (p *Page) paneTurnsChronological(paneID string, s page.Snapshot) []domain.Record {
	if s == nil || paneID == "" {
		return nil
	}
	if _, ok := page.Background(s); ok {
		return p.turnsByPane[paneID]
	}
	versions, cacheable := s.(recordVersions)
	if cacheable {
		epoch, version := page.Version(s, "turn"), versions.RecordsVersion("turn")
		if p.turnsByPane != nil && epoch == p.turnsEpoch && version == p.turnsVersion {
			return p.turnsByPane[paneID]
		}
		p.turnsEpoch, p.turnsVersion = epoch, version
	}
	groups := chronologicalTurns(s)
	if cacheable {
		p.turnsByPane = groups
	}
	return groups[paneID]
}

func chronologicalTurns(s page.Snapshot) map[string][]domain.Record {
	groups := make(map[string][]domain.Record)
	for tr := range s.Records("turn") {
		if id := strings.TrimSpace(tr.StringProp("paneId")); id != "" && !tr.BoolProp("archived") {
			groups[id] = append(groups[id], tr)
		}
	}
	for _, turns := range groups {
		slices.SortFunc(turns, func(a, b domain.Record) int {
			return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
		})
	}
	return groups
}

func (p *Page) paneHasMessage(paneID string, s page.Snapshot) bool {
	if s == nil || paneID == "" {
		return false
	}
	if _, ok := page.Background(s); ok {
		return p.hasMsgByPane[paneID]
	}
	versions, cacheable := s.(recordVersions)
	if cacheable {
		epoch, version := page.Version(s, "message"), versions.RecordsVersion("message")
		if p.hasMsgByPane != nil && epoch == p.msgEpoch && version == p.msgVersion {
			return p.hasMsgByPane[paneID]
		}
		p.msgEpoch, p.msgVersion = epoch, version
	}
	msgs := paneMessages(s)
	if cacheable {
		p.hasMsgByPane = msgs
	}
	return msgs[paneID]
}

func paneMessages(s page.Snapshot) map[string]bool {
	out := make(map[string]bool)
	for rec := range s.Records("message") {
		if id := strings.TrimSpace(rec.StringProp("paneId")); id != "" {
			out[id] = true
		}
	}
	return out
}

func extractThinkingAndCleanResponse(tr domain.Record) (cleanResp, thinking string, inlineTools []nfToolEntry) {
	raw := strings.TrimSpace(tr.StringProp("response"))
	var thoughts []string
	for _, prop := range []string{"thinking", "thought", "reasoning"} {
		if v := strings.TrimSpace(tr.StringProp(prop)); v != "" {
			thoughts = append(thoughts, v)
		}
	}
	if raw != "" {
		for _, m := range reThinkingBlock.FindAllStringSubmatch(raw, -1) {
			if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
				thoughts = append(thoughts, strings.TrimSpace(m[2]))
			}
		}
		raw = reThinkingBlock.ReplaceAllString(raw, "\n")
		for _, m := range reToolXMLBlock.FindAllStringSubmatch(raw, -1) {
			if entry, ok := summarizeToolBlob(m[1], m[2]); len(m) >= 3 && ok {
				inlineTools = append(inlineTools, entry)
			}
		}
		raw = reToolXMLBlock.ReplaceAllString(raw, "\n")
		for _, m := range reToolFence.FindAllStringSubmatch(raw, -1) {
			if entry, ok := summarizeToolBlob("tool", m[1]); len(m) >= 2 && ok {
				inlineTools = append(inlineTools, entry)
			}
		}
		raw = reToolFence.ReplaceAllString(raw, "\n")
		var kept []string
		for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
			if entry, ok := parseRawToolJSONLine(line); ok {
				inlineTools = append(inlineTools, entry)
				continue
			}
			kept = append(kept, line)
		}
		raw = collapseBlankLines(strings.Join(kept, "\n"))
	}
	return strings.TrimSpace(raw), strings.TrimSpace(strings.Join(thoughts, "\n\n")), inlineTools
}

func collapseBlankLines(text string) string {
	var out []string
	blanks := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			if blanks++; blanks <= 1 {
				out = append(out, "")
			}
			continue
		}
		blanks, out = 0, append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func summarizeToolBlob(kind, body string) (nfToolEntry, bool) {
	if body = strings.TrimSpace(body); body == "" {
		return nfToolEntry{}, false
	}
	if entry, ok := parseRawToolJSONLine(body); ok {
		return entry, true
	}
	first, _, _ := strings.Cut(body, "\n")
	return nfToolEntry{label: cmp.Or(strings.TrimSpace(first), kind)}, true
}

func parseRawToolJSONLine(line string) (nfToolEntry, bool) {
	trim := strings.TrimSpace(line)
	if len(trim) < 10 || trim[0] != '{' || trim[len(trim)-1] != '}' {
		return nfToolEntry{}, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(trim), &m); err != nil {
		return nfToolEntry{}, false
	}
	t, tool, name := strings.ToLower(strings.TrimSpace(domain.FormatValue(m["type"]))), strings.TrimSpace(domain.FormatValue(m["tool"])), strings.TrimSpace(domain.FormatValue(m["name"]))
	_, hasArgs := m["arguments"]
	_, hasInput := m["input"]
	if tool == "" && t != "tool_use" && t != "tool_call" && t != "tool_result" && !(name != "" && (hasArgs || hasInput)) {
		return nfToolEntry{}, false
	}
	out := strings.TrimSpace(cmp.Or(domain.FormatValue(m["command"]), domain.FormatValue(m["summary"])))
	return nfToolEntry{label: cmp.Or(tool, name, t, "tool_call"), output: singleLinePreview(out, 72)}, true
}

func extractTurnTools(tr domain.Record, inline []nfToolEntry) ([]nfToolEntry, []string) {
	var entries []nfToolEntry
	for _, key := range []string{"commandResults", "toolCalls", "tools"} {
		switch v := tr.Props[key].(type) {
		case []any:
			for _, item := range v {
				if e, ok := toolEntryFromAny(item); ok {
					entries = append(entries, e)
				}
			}
		case []map[string]any:
			for _, item := range v {
				if e, ok := toolEntryFromMap(item); ok {
					entries = append(entries, e)
				}
			}
		case []string:
			for _, s := range v {
				if trim := strings.TrimSpace(s); trim != "" {
					entries = append(entries, nfToolEntry{label: trim})
				}
			}
		}
	}
	if len(entries) == 0 {
		entries = append(entries, inline...)
	}
	return entries, domain.RecordStringSlice(tr.Props["touchedFiles"])
}

func toolEntryFromAny(item any) (nfToolEntry, bool) {
	switch m := item.(type) {
	case map[string]any:
		return toolEntryFromMap(m)
	case string:
		trim := strings.TrimSpace(m)
		return nfToolEntry{label: trim}, trim != ""
	default:
		var mm map[string]any
		if raw, err := json.Marshal(item); err == nil && json.Unmarshal(raw, &mm) == nil {
			return toolEntryFromMap(mm)
		}
		return nfToolEntry{}, false
	}
}

func toolEntryFromMap(m map[string]any) (nfToolEntry, bool) {
	title, cmd := strings.TrimSpace(domain.FormatValue(m["title"])), strings.TrimSpace(domain.FormatValue(m["command"]))
	label := cmp.Or(cmd, title, strings.TrimSpace(domain.FormatValue(m["name"])), strings.TrimSpace(domain.FormatValue(m["tool"])))
	if title != "" && cmd != "" && title != cmd {
		label = title + ": " + cmd
	}
	if label == "" {
		return nfToolEntry{}, false
	}
	status := ""
	switch c := m["exitCode"].(type) {
	case float64:
		status = map[bool]string{true: "ok", false: "fail"}[int(c) == 0]
	case int:
		status = map[bool]string{true: "ok", false: "fail"}[c == 0]
	}
	if st := strings.ToLower(strings.TrimSpace(domain.FormatValue(m["status"]))); status == "" {
		switch st {
		case "ok", "passed", "done", "success":
			status = "ok"
		case "failed", "error":
			status = "fail"
		}
	}
	out := strings.TrimSpace(cmp.Or(domain.FormatValue(m["output"]), domain.FormatValue(m["summary"])))
	return nfToolEntry{label: label, status: status, output: singleLinePreview(out, 80)}, true
}

func singleLinePreview(s string, maxChars int) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " ")), " ")
	if maxChars <= 0 || len([]rune(s)) <= maxChars {
		return s
	}
	return string([]rune(s)[:maxChars-1]) + "…"
}

func relativeAge(now, ts time.Time) string {
	if ts.IsZero() || now.IsZero() {
		return ""
	}
	d := max(0, now.Sub(ts))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func (p *Page) buildNoiseFreeLines(pane page.Pane, width int, pal render.Palette, s page.Snapshot) []nfLine {
	return formatChat(pane, width, pal, s, p.paneTurnsChronological(pane.Record.ID, s))
}

func formatChat(pane page.Pane, width int, pal render.Palette, s page.Snapshot, turns []domain.Record) []nfLine {
	opts := readNoiseFreeOptions(s)
	contentW := max(10, width-6) // 1 left pad + 2 gutter + 1 right pad + 2 breathing room

	var arts []domain.Record
	if opts.artifacts && s != nil {
		arts = s.Artifacts(pane.Record.ID, pane.Task)
	}

	// Map artifacts to specific turns when turnId matches; remaining artifacts attach to the latest turn
	// (or render standalone if there are no turns yet).
	turnArts := map[string][]domain.Record{}
	var unattachedArts []domain.Record
	turnIDSet := make(map[string]bool, len(turns))
	for _, tr := range turns {
		turnIDSet[tr.ID] = true
	}
	for _, art := range arts {
		tid := strings.TrimSpace(art.StringProp("turnId"))
		if tid != "" && turnIDSet[tid] {
			turnArts[tid] = append(turnArts[tid], art)
		} else {
			unattachedArts = append(unattachedArts, art)
		}
	}

	promptBG := render.BlendColor(pal.Bg, pal.Cyan, 8, pal.Surface)
	respBG := render.BlendColor(pal.Bg, pal.Emerald, 6, pal.Surface)
	thinkBG := pal.Surface
	toolBG := render.BlendColor(pal.Bg, pal.Amber, 7, pal.Surface)
	artBG := render.BlendColor(pal.Bg, pal.Violet, 8, pal.Surface)

	var lines []nfLine
	appendBlank := func() {
		if len(lines) > 0 && lines[len(lines)-1].text == "" && lines[len(lines)-1].prefix == "" && !lines[len(lines)-1].rule && lines[len(lines)-1].gutter == "" {
			return
		}
		lines = append(lines, nfLine{bg: pal.Bg})
	}
	addHead := func(bg vt.Color, gut string, fg vt.Color, gAttr vt.Attr, label string, pAttr vt.Attr) {
		lines = append(lines, nfLine{bg: bg, gutter: gut, gutterFG: fg, gutterAttr: gAttr, prefix: label, prefixFG: fg, prefixAttr: pAttr})
	}
	appendArtifactsBlock := func(items []domain.Record) {
		if !opts.artifacts || len(items) == 0 {
			return
		}
		addHead(artBG, "│ ", pal.Violet, vt.AttrBold, fmt.Sprintf("ARTIFACTS (%d)", len(items)), vt.AttrBold)
		for _, rec := range items {
			icon, colName := "◆", "violet"
			if s != nil {
				icon, colName = s.Style(rec.Kind)
			}
			col := pal.SemanticColor(colName)
			if col == pal.Focus || col == pal.FocusBg {
				col = pal.Violet
			}
			label := cmp.Or(strings.TrimSpace(rec.Title()), rec.Kind)
			wrapped, _, _ := render.WrapCells("["+rec.Kind+"] "+label, 0, max(8, contentW-3))
			for i, wl := range wrapped {
				pref, prefFG := "  ", pal.Muted
				if i == 0 {
					pref, prefFG = icon+" ", col
				}
				lines = append(lines, nfLine{bg: artBG, gutter: "│ ", gutterFG: pal.Violet, prefix: pref, prefixFG: prefFG, text: wl, textFG: pal.Text})
			}
		}
		appendBlank()
	}

	if len(turns) == 0 {
		lines = append(lines, nfLine{bg: pal.Bg})
		for _, wl := range render.Wrap("No turns captured yet — waiting for first prompt (press N for live terminal)", contentW) {
			lines = append(lines, nfLine{bg: pal.Bg, text: wl, textFG: pal.Muted, textAttr: vt.AttrItalic})
		}
		appendBlank()
		appendArtifactsBlock(unattachedArts)
		return lines
	}
	if !opts.prompts && !opts.responses && !opts.artifacts && !opts.tools && !opts.thinking {
		lines = append(lines, nfLine{bg: pal.Bg})
		cfgKey := page.ActionKey(s, "ui.contextual_settings", defaultSettingsKey)
		msg := "All Noise-Free content blocks are hidden — press " + cfgKey + " to enable prompts, responses, artifacts, tools, or thinking."
		for _, wl := range render.Wrap(msg, contentW) {
			lines = append(lines, nfLine{bg: pal.Bg, text: wl, textFG: pal.Muted, textAttr: vt.AttrItalic})
		}
		return lines
	}

	var now time.Time
	if s != nil && slices.ContainsFunc(turns, func(tr domain.Record) bool { return !tr.CreatedAt.IsZero() }) {
		now = s.Now()
	}

	for idx, tr := range turns {
		if idx > 0 {
			appendBlank()
		}
		lines = append(lines, nfLine{bg: pal.Bg, rule: true, ruleTitle: fmt.Sprintf("Turn %d", idx+1), ruleMeta: relativeAge(now, tr.CreatedAt)})
		appendBlank()

		// 1. User Prompt block (pal.Cyan accent)
		if opts.prompts {
			if prompt := strings.TrimSpace(tr.StringProp("prompt")); prompt != "" {
				addHead(promptBG, "┃ ", pal.Cyan, vt.AttrBold, "YOU", vt.AttrBold)
				for _, para := range strings.Split(strings.ReplaceAll(prompt, "\r\n", "\n"), "\n") {
					if strings.TrimSpace(para) == "" {
						lines = append(lines, nfLine{bg: promptBG, gutter: "┃ ", gutterFG: pal.Cyan, gutterAttr: vt.AttrBold})
						continue
					}
					wrapped, _, _ := render.WrapCells(para, 0, contentW)
					for _, wl := range wrapped {
						lines = append(lines, nfLine{bg: promptBG, gutter: "┃ ", gutterFG: pal.Cyan, gutterAttr: vt.AttrBold, text: wl, textFG: pal.Text, textAttr: vt.AttrBold})
					}
				}
				appendBlank()
			}
		}

		cleanResp, thinking, inlineTools := extractThinkingAndCleanResponse(tr)
		tools, touchedFiles := extractTurnTools(tr, inlineTools)

		// 2. Thinking block (muted italic, hidden by default)
		if opts.thinking && thinking != "" {
			addHead(thinkBG, "┆ ", pal.Muted, 0, "THINKING", vt.AttrBold|vt.AttrItalic)
			for _, para := range strings.Split(strings.ReplaceAll(thinking, "\r\n", "\n"), "\n") {
				if strings.TrimSpace(para) == "" {
					lines = append(lines, nfLine{bg: thinkBG, gutter: "┆ ", gutterFG: pal.Muted})
					continue
				}
				wrapped, _, _ := render.WrapCells(para, 0, contentW)
				for _, wl := range wrapped {
					lines = append(lines, nfLine{bg: thinkBG, gutter: "┆ ", gutterFG: pal.Muted, text: wl, textFG: pal.TextDim, textAttr: vt.AttrItalic})
				}
			}
			appendBlank()
		}

		// 3. Tools & Commands block (pal.Amber accent, hidden by default)
		if opts.tools && (len(tools) > 0 || len(touchedFiles) > 0) {
			addHead(toolBG, "│ ", pal.Amber, vt.AttrBold, "TOOLS", vt.AttrBold)
			for _, tl := range tools {
				mark, markFG := "⚙ ", pal.Amber
				if tl.status == "ok" {
					mark, markFG = "✓ ", pal.Emerald
				} else if tl.status == "fail" {
					mark, markFG = "✗ ", pal.Rose
				}
				wrapped, _, _ := render.WrapCells(tl.label, 0, max(8, contentW-3))
				for i, wl := range wrapped {
					pref, prefFG := "  ", pal.Muted
					if i == 0 {
						pref, prefFG = mark, markFG
					}
					lines = append(lines, nfLine{bg: toolBG, gutter: "│ ", gutterFG: pal.Amber, prefix: pref, prefixFG: prefFG, text: wl, textFG: pal.TextDim})
				}
				if tl.output != "" {
					for _, wl := range render.Wrap(tl.output, max(8, contentW-4)) {
						lines = append(lines, nfLine{bg: toolBG, gutter: "│ ", gutterFG: pal.Amber, prefix: "  ", text: wl, textFG: pal.Muted})
					}
				}
			}
			if len(touchedFiles) > 0 {
				for i, wl := range render.Wrap(strings.Join(touchedFiles, ", "), max(8, contentW-8)) {
					pref := map[bool]string{true: "files: ", false: "       "}[i == 0]
					lines = append(lines, nfLine{bg: toolBG, gutter: "│ ", gutterFG: pal.Amber, prefix: pref, prefixFG: pal.Muted, text: wl, textFG: pal.TextDim})
				}
			}
			appendBlank()
		}

		// 4. Agent Response block (pal.Emerald accent)
		if opts.responses {
			resp := cleanResp
			if resp == "" && len(inlineTools) == 0 {
				resp = strings.Join(view.Said(view.Shaped(s, tr, "answer", "turn.answer", view.Tail("agents", nil)).Lines(1<<12)), "\n")
			}
			agentLabel := "AGENT"
			if harness := strings.TrimSpace(cmp.Or(tr.StringProp("harness"), pane.Record.StringProp("harness"))); harness != "" {
				agentLabel = "AGENT · " + harness
			}
			status := strings.TrimSpace(tr.StringProp("status"))
			if resp != "" {
				addHead(respBG, "│ ", pal.Emerald, vt.AttrBold, agentLabel, vt.AttrBold)
				for _, ml := range view.Written(view.StyleOf(s), refpill.For(s), resp, contentW, pal, pal.Text) {
					if ml.FG == pal.Focus || ml.FG == pal.FocusBg {
						ml.FG = pal.Text
					}
					var attr vt.Attr
					if ml.Bold {
						attr = vt.AttrBold
					}
					lines = append(lines, nfLine{bg: respBG, gutter: "│ ", gutterFG: pal.Emerald, text: ml.Text, md: &ml, textFG: ml.FG, textAttr: attr})
				}
				appendBlank()
			} else if idx == len(turns)-1 && (status == "running" || status == "working" || status == "queued") {
				addHead(respBG, "│ ", pal.Emerald, vt.AttrBold, agentLabel, vt.AttrBold)
				lines = append(lines, nfLine{bg: respBG, gutter: "│ ", gutterFG: pal.Emerald, text: "Working…", textFG: pal.Amber, textAttr: vt.AttrItalic})
				appendBlank()
			}
		}

		// 5. Turn-linked Artifacts block (pal.Violet accent, hidden by default)
		items := turnArts[tr.ID]
		if idx == len(turns)-1 && len(unattachedArts) > 0 {
			items = append(slices.Clone(items), unattachedArts...)
		}
		appendArtifactsBlock(items)
	}

	// Trim trailing blank line so the bottom-most turn sits cleanly above the footer.
	for len(lines) > 0 && lines[len(lines)-1].text == "" && lines[len(lines)-1].prefix == "" && !lines[len(lines)-1].rule && lines[len(lines)-1].gutter == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// drawNoiseFreePane renders the scrollable Noise-Free chat view inside a pane's inner rect.
// It preserves drawPane's outer box and header chrome completely and mutates zero page state.
func (p *Page) drawNoiseFreePane(c page.Canvas, inner render.Rect, pane page.Pane, paneIdx int, focused bool, s page.Snapshot) {
	c.Screen.AddHit(render.HitZone{
		Rect:  inner,
		Scope: "page",
		Kind:  "noise_free",
		ID:    pane.Record.ID,
		Index: paneIdx,
	})
	pal := c.Palette
	c.Screen.FillRect(inner, ' ', pal.Text, pal.Bg, 0)
	if inner.W < 4 || inner.H < 2 {
		return
	}

	viewH := max(1, inner.H-1) // reserve bottom 1 row for crisp footer
	lines, _ := p.chatLines(pane, inner.W, pal, s)
	total := len(lines)
	maxOff := max(0, total-viewH)
	off := min(p.noiseFreeScroll[pane.Record.ID], maxOff)
	if off < 0 {
		off = 0
	}

	// Bottom-anchored viewport: off == 0 pins the newest turn to the bottom.
	start := max(0, total-viewH-off)
	end := min(total, start+viewH)

	for rowIdx := start; rowIdx < end; rowIdx++ {
		ln := lines[rowIdx]
		y := inner.Y + (rowIdx - start)
		rowBG := ln.bg
		if rowBG.IsDefault() {
			rowBG = pal.Bg
		}
		if rowBG != pal.Bg {
			c.Screen.FillRect(render.Rect{X: inner.X + 1, Y: y, W: max(0, inner.W-2), H: 1}, ' ', pal.Text, rowBG, 0)
		}
		if ln.rule {
			drawTurnRule(c.Screen, inner.X+1, y, max(0, inner.W-2), ln.ruleTitle, ln.ruleMeta, pal)
			continue
		}
		x := inner.X + 1
		maxX := inner.X + inner.W - 1
		if ln.gutter != "" && x < maxX {
			x = c.Screen.DrawText(x, y, maxX-x, ln.gutter, ln.gutterFG, rowBG, ln.gutterAttr)
		}
		if ln.prefix != "" && x < maxX {
			x = c.Screen.DrawText(x, y, maxX-x, ln.prefix, ln.prefixFG, rowBG, ln.prefixAttr)
		}
		if ln.md != nil && x < maxX {
			ln.md.Draw(c.Screen, x, y, maxX-x, rowBG, pal)
		} else if ln.text != "" && x < maxX {
			c.Screen.DrawTruncated(x, y, maxX-x, ln.text, ln.textFG, rowBG, ln.textAttr)
		}
	}

	if total > viewH {
		c.Screen.DrawScrollBadge(inner.X+inner.W-1, inner.Y, start, end-start, total, pal, pal.Bg)
	}

	// Bottom 1-line Noise-Free footer bar.
	footerY := inner.Y + inner.H - 1
	c.Screen.FillRect(render.Rect{X: inner.X, Y: footerY, W: inner.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	fx := inner.X + 1
	fmax := inner.X + inner.W - 1
	if off > 0 && fx < fmax {
		badge := fmt.Sprintf("↓ %d lines below", off)
		fx = c.Screen.DrawBadge(fx, footerY, fmax, badge, pal.Bg, pal.Amber, true) + 1
	}
	hint, hintFG := noiseFreeHint(pane, focused, pal, s)
	if fx < fmax {
		c.Screen.DrawTruncated(fx, footerY, fmax-fx, hint, hintFG, pal.Surface, 0)
	}
}

func drawTurnRule(scr *render.Screen, x, y, w int, title, meta string, pal render.Palette) {
	if w <= 0 {
		return
	}
	maxX := x + w
	cur := scr.DrawText(x, y, min(3, w), "── ", pal.Border, pal.Bg, 0)
	if title != "" && cur < maxX {
		cur = scr.DrawTruncated(cur, y, maxX-cur, title, pal.Muted, pal.Bg, vt.AttrBold)
	}
	if meta != "" && cur < maxX {
		cur = scr.DrawTruncated(cur, y, maxX-cur, " · "+meta, pal.Muted, pal.Bg, 0)
	}
	if cur < maxX {
		cur = scr.DrawText(cur, y, min(1, maxX-cur), " ", pal.Border, pal.Bg, 0)
	}
	if rem := maxX - cur; rem > 0 {
		scr.DrawText(cur, y, rem, strings.Repeat("─", rem), pal.Border, pal.Bg, 0)
	}
}

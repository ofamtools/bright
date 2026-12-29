package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type cmdStripMode uint8

const (
	cmdStripFocused cmdStripMode = iota
	cmdStripAlways
	cmdStripOff
)

// cmdPaneDot is one live/running agent pane icon rendered under a task.
type cmdPaneDot struct {
	paneRef      domain.Ref
	paneTitle    string
	status       string
	icon         string
	projectColor string
	projectTitle string
	bold         bool
}

// cmdKindChip is one grouped count+noun-icon chip rendered on the command-center micro-strip.
type cmdKindChip struct {
	kind       string
	icon       string
	colorToken string
	count      int
	bold       bool
	label      string
}

// cmdStripData holds pre-indexed under-task command-center indicators for one task.
type cmdStripData struct {
	panes []cmdPaneDot
	chips []cmdKindChip
}

func tasksCmdStripMode(s page.Snapshot) cmdStripMode {
	switch strings.ToLower(strings.TrimSpace(settingText(s, "ui.tasks_cmd_strip"))) {
	case "always":
		return cmdStripAlways
	case "off", "false", "none":
		return cmdStripOff
	default:
		return cmdStripFocused
	}
}

func showCmdChips(mode cmdStripMode, selected bool) bool {
	return mode == cmdStripAlways || (mode == cmdStripFocused && selected)
}

func hasCmdStripSubLine(data cmdStripData, mode cmdStripMode, selected bool) bool {
	if mode == cmdStripOff {
		return false
	}
	if len(data.panes) > 0 {
		return true
	}
	return showCmdChips(mode, selected) && len(data.chips) > 0
}

func isLiveCmdPane(rec domain.Record) bool {
	if !rec.BoolProp("alive") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(rec.StringProp("runStatus"))) {
	case "exited", "stopped", "dead", "closed":
		return false
	}
	return true
}

func isActiveCmdPaneStatus(status string) bool {
	switch status {
	case "running", "working", "needs_input", "in_progress":
		return true
	}
	return false
}

func firstProject(s page.Snapshot, rec domain.Record) (domain.Record, bool) {
	if projs := s.Projects(rec.Ref()); len(projs) > 0 {
		for _, pr := range projs {
			if strings.TrimSpace(pr.StringProp("color")) != "" {
				return pr, true
			}
		}
		return projs[0], true
	}
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
		if pr, ok := s.Record(domain.Ref{Kind: "project", ID: pid}); ok {
			return pr, true
		}
	}
	return domain.Record{}, false
}

func resolvePaneProject(s page.Snapshot, pane domain.Record, taskProj domain.Record, hasTaskProj bool) (colorName, title string) {
	if pr, ok := firstProject(s, pane); ok {
		return strings.TrimSpace(pr.StringProp("color")), pr.Title()
	}
	if hasTaskProj {
		return strings.TrimSpace(taskProj.StringProp("color")), taskProj.Title()
	}
	return "", ""
}

func cmdKindPriority(kind string) int {
	switch kind {
	case "decision", "question":
		return 0
	case "document":
		return 1
	case "link":
		return 2
	case "pr":
		return 3
	case "snippet":
		return 4
	case "service":
		return 5
	case "page":
		return 6
	case "context":
		return 7
	case "video":
		return 8
	default:
		return 100
	}
}

func cmdKindLabel(kind string, schemaPlurals map[string]string) string {
	if p := schemaPlurals[kind]; p != "" {
		return p
	}
	switch kind {
	case "note":
		return "Notes"
	case "turn":
		return "Turns"
	case "decision":
		return "Decisions"
	case "question":
		return "Questions"
	case "document":
		return "Documents"
	case "link":
		return "Links"
	case "pr":
		return "Pull requests"
	case "snippet":
		return "Snippets"
	case "service":
		return "Services"
	case "page":
		return "Pages"
	case "context":
		return "Context"
	case "video":
		return "Videos"
	default:
		return strings.ReplaceAll(kind, "_", " ")
	}
}

// buildCmdStripIndex pre-computes under-task running pane dots and grouped noun-count chips
// once per hubMemo rebuild so steady outline measure/draw stays O(1) per row.
func buildCmdStripIndex(s page.Snapshot, groups map[string]hubGroups) map[string]cmdStripData {
	paneIcon, _ := s.Style("pane")
	if strings.TrimSpace(paneIcon) == "" {
		paneIcon = "▸"
	}
	_, turnColor := s.Style("turn")
	if strings.TrimSpace(turnColor) == "" {
		turnColor = "cyan"
	}

	schemaPlurals := map[string]string{}
	noteIcon, noteColor := "✎", "amber"
	for _, sc := range s.Schemas() {
		if sc.Plural != "" {
			schemaPlurals[sc.Kind] = sc.Plural
		}
		if sc.Kind == "note" {
			if strings.TrimSpace(sc.Icon) != "" {
				noteIcon = sc.Icon
			}
			if strings.TrimSpace(sc.Color) != "" {
				noteColor = sc.Color
			}
		}
	}

	type cachedStyle struct {
		icon  string
		color string
	}
	styles := map[string]cachedStyle{}
	styleOf := func(kind string) cachedStyle {
		if st, ok := styles[kind]; ok {
			return st
		}
		ic, col := s.Style(kind)
		if strings.TrimSpace(ic) == "" {
			ic = "◆"
		}
		if strings.TrimSpace(col) == "" {
			col = "muted"
		}
		st := cachedStyle{icon: ic, color: col}
		styles[kind] = st
		return st
	}

	tasksByID := map[string]domain.Record{}
	for _, t := range s.TaskTree() {
		tasksByID[t.ID] = t
	}

	out := map[string]cmdStripData{}
	visitTask := func(taskID string, t domain.Record, hasTask bool) {
		g := groups[taskID]
		var data cmdStripData

		// 1) Running / alive panes linked to this task (one icon per live pane).
		if len(g[1]) > 0 {
			var taskProj domain.Record
			hasTaskProj := false
			if hasTask {
				taskProj, hasTaskProj = firstProject(s, t)
			}
			seenPanes := map[string]bool{}
			for _, pane := range g[1] {
				if seenPanes[pane.ID] || !isLiveCmdPane(pane) {
					continue
				}
				seenPanes[pane.ID] = true
				st := strings.ToLower(strings.TrimSpace(pane.StringProp("runStatus")))
				projCol, projTitle := resolvePaneProject(s, pane, taskProj, hasTaskProj)
				data.panes = append(data.panes, cmdPaneDot{
					paneRef:      pane.Ref(),
					paneTitle:    pane.Title(),
					status:       st,
					icon:         paneIcon,
					projectColor: projCol,
					projectTitle: projTitle,
					bold:         isActiveCmdPaneStatus(st),
				})
			}
		}

		// 2) Notes (task.notes prop + linked kind=="note" records).
		noteCount := 0
		if hasTask && strings.TrimSpace(t.StringProp("notes")) != "" {
			noteCount++
		}
		kindCounts := map[string]int{}
		openQuestions := 0
		if len(g[2]) > 0 {
			seenArts := map[domain.Ref]bool{}
			for _, rec := range g[2] {
				ref := rec.Ref()
				if seenArts[ref] {
					continue
				}
				seenArts[ref] = true
				if rec.Kind == "note" {
					noteCount++
					continue
				}
				kindCounts[rec.Kind]++
				if domain.NeedsAnswer(rec) {
					openQuestions++
				}
			}
		}
		if noteCount > 0 {
			data.chips = append(data.chips, cmdKindChip{
				kind:       "note",
				icon:       noteIcon,
				colorToken: noteColor,
				count:      noteCount,
				label:      cmdKindLabel("note", schemaPlurals),
			})
		}

		// 3) Conversations / turns (grouped count + icon; bold amber if any unread).
		if len(g[3]) > 0 {
			seenTurns := map[string]bool{}
			turnCount := 0
			hasUnread := false
			for _, tr := range g[3] {
				if seenTurns[tr.ID] {
					continue
				}
				seenTurns[tr.ID] = true
				turnCount++
				if tr.BoolProp("unread") {
					hasUnread = true
				}
			}
			if turnCount > 0 {
				col := turnColor
				if hasUnread {
					col = "amber"
				}
				data.chips = append(data.chips, cmdKindChip{
					kind:       "turn",
					icon:       "≡",
					colorToken: col,
					count:      turnCount,
					bold:       hasUnread,
					label:      cmdKindLabel("turn", schemaPlurals),
				})
			}
		}

		// 4) Other linked nouns grouped by kind in deterministic order.
		if len(kindCounts) > 0 {
			kinds := make([]string, 0, len(kindCounts))
			for k := range kindCounts {
				kinds = append(kinds, k)
			}
			slices.SortFunc(kinds, func(a, b string) int {
				return cmp.Or(cmp.Compare(cmdKindPriority(a), cmdKindPriority(b)), cmp.Compare(a, b))
			})
			for _, k := range kinds {
				st := styleOf(k)
				col := st.color
				bold := false
				if k == "decision" && openQuestions > 0 {
					col = "amber"
					bold = true
				}
				data.chips = append(data.chips, cmdKindChip{
					kind:       k,
					icon:       st.icon,
					colorToken: col,
					count:      kindCounts[k],
					bold:       bold,
					label:      cmdKindLabel(k, schemaPlurals),
				})
			}
		}

		if len(data.panes) > 0 || len(data.chips) > 0 {
			out[taskID] = data
		}
	}

	for id, t := range tasksByID {
		visitTask(id, t, true)
	}
	for id := range groups {
		if _, ok := tasksByID[id]; !ok {
			visitTask(id, domain.Record{}, false)
		}
	}
	return out
}

func resolveCmdColor(name string, fallback vt.Color, pal render.Palette) (vt.Color, string) {
	raw := strings.TrimSpace(name)
	if raw == "" {
		return fallback, "muted"
	}
	if strings.HasPrefix(raw, "#") {
		if c := render.Hex(raw); !c.IsDefault() && c != pal.Focus && c != pal.FocusBg {
			return c, raw
		}
		return fallback, "muted"
	}
	c := pal.SemanticColor(raw)
	if c.IsDefault() || c == pal.Focus || c == pal.FocusBg {
		return fallback, "muted"
	}
	return c, raw
}

func cmdStripChipText(ch cmdKindChip) string {
	if ch.count > 1 {
		return fmt.Sprintf("%d%s", ch.count, ch.icon)
	}
	return ch.icon
}

// inlineRowEndX returns the first column past the rightmost non-blank cell in [startX, endX) on row y.
func inlineRowEndX(scr *render.Screen, startX, endX, y int) int {
	for x := endX - 1; x >= startX; x-- {
		c := scr.CellAt(x, y)
		if c.Rune != 0 && c.Rune != ' ' {
			return x + max(1, int(c.Width))
		}
	}
	return startX
}

// drawCmdStrip renders live agent pane icons (styled by project, or neutral when unprojected)
// and focus-revealed (or always-shown) grouped noun-count chips on the under-task sub-line.
func drawCmdStrip(scr *render.Screen, x, y, maxX int, ownerRect render.Rect, task domain.Record, data cmdStripData, mode cmdStripMode, selected bool, pal render.Palette) int {
	if mode == cmdStripOff || x >= maxX {
		return x
	}
	drewPanes := false
	for _, pd := range data.panes {
		w := max(1, runewidth.StringWidth(pd.icon))
		if x+w > maxX {
			break
		}
		fg, colorTok := resolveCmdColor(pd.projectColor, pal.TextDim, pal)
		var attr vt.Attr
		if pd.bold {
			attr = vt.AttrBold
		}
		startX := x
		x = scr.DrawText(x, y, maxX-x, pd.icon, fg, pal.Bg, attr)
		if x > startX {
			drewPanes = true
			meaning := "Live agent pane linked to this task"
			if pd.projectTitle != "" {
				meaning = "Live agent pane (" + pd.projectTitle + ")"
			}
			if pd.status != "" {
				meaning += " — " + pd.status
			}
			scr.RecordIndicator(render.RenderedIndicator{
				Key:        "tasks.cmd_strip.pane." + cmp.Or(pd.status, "live"),
				Label:      "Running agent pane",
				Glyph:      pd.icon,
				ColorToken: colorTok,
				Category:   "pane",
				Meaning:    meaning,
				BadgeRect:  render.Rect{X: startX, Y: y, W: x - startX, H: 1},
				OwnerRect:  ownerRect,
				OwnerRef:   pd.paneRef,
				OwnerLabel: cmp.Or(pd.paneTitle, pd.paneRef.ID),
			})
		}
	}

	if !showCmdChips(mode, selected) || len(data.chips) == 0 {
		return x
	}
	if drewPanes {
		x += 2
	}
	for i, ch := range data.chips {
		if i > 0 {
			x++
		}
		txt := cmdStripChipText(ch)
		w := runewidth.StringWidth(txt)
		if w <= 0 || x+w > maxX {
			break
		}
		fg, colorTok := resolveCmdColor(ch.colorToken, pal.TextDim, pal)
		var attr vt.Attr
		if ch.bold {
			attr = vt.AttrBold
		}
		startX := x
		x = scr.DrawText(x, y, maxX-x, txt, fg, pal.Bg, attr)
		if x > startX {
			scr.RecordIndicator(render.RenderedIndicator{
				Key:        "tasks.cmd_strip.kind." + ch.kind,
				Label:      ch.label,
				Glyph:      ch.icon,
				ColorToken: colorTok,
				Category:   "badge",
				Meaning:    fmt.Sprintf("%d %s linked to this task", ch.count, strings.ToLower(ch.label)),
				BadgeRect:  render.Rect{X: startX, Y: y, W: x - startX, H: 1},
				OwnerRect:  ownerRect,
				OwnerRef:   task.Ref(),
				OwnerLabel: task.Title(),
			})
		}
	}
	return x
}

// Package prompts is the Saved Prompts page: hierarchical folder drill-down
// navigation over first-class `prompt` records with inline CRUD, execution,
// search filtering, and a live preview pane. How it looks is in view.json.
package prompts

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewJSON []byte

const (
	minW, minH      = 28, 10
	rowsTop         = 4 // header + subtitle/breadcrumbs + rule + spacer
	previewMinWidth = 84
)

// Page owns all mutable state for the Saved Prompts nested-nav page.
// Zero exported fields and zero anonymous struct embedding.
type Page struct {
	host          *declarative.Host
	levelKinds    []navLevelKind
	levelKeys     []string
	levelLabels   []string
	levelCursors  []list.Kept
	search        *searchbox.Box
	previewScroll int
	lastW, lastH  int
	shown         []navRow
	ruler         *render.Screen
}

// Spec registers the Saved Prompts page; all normal-mode keys live in minor.page.prompts.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return newPage() }}
}

func newPage() *Page {
	p := &Page{}
	p.ensure()
	return p
}

func (p *Page) ensure() {
	if p.search == nil {
		p.search = searchbox.New()
	}
	if p.ruler == nil {
		p.ruler = render.NewScreen(1, 1)
	}
	if p.host != nil {
		return
	}
	p.host = declarative.New(declarative.Spec{
		View: viewJSON, Arrange: presenter.NewList,
		HeadingLines: 1, Gap: 1, Sticky: true, MinW: minW, MinH: minH, Chrome: rowsTop + 1, Stays: true,
		Read: p.read, Do: p.do, Moved: func() { p.previewScroll = 0 },
		Painters: map[string]declarative.Painter{
			"dots":       p.drawDots,
			"detailDots": p.drawDetailDots,
			"promptBody": p.drawPromptBody,
		},
	})
}

func (p *Page) currentLevel() (navLevelKind, string, string) {
	n := len(p.levelKinds)
	if n == 0 {
		return levelRoot, "", ""
	}
	parent := "Prompts"
	if n >= 2 {
		parent = p.levelLabels[n-2]
	}
	return p.levelKinds[n-1], p.levelKeys[n-1], parent
}

func (p *Page) breadcrumbs() []string {
	out := make([]string, 0, len(p.levelLabels)+1)
	out = append(out, "Prompts")
	out = append(out, p.levelLabels...)
	return out
}

func (p *Page) pathID() string {
	if len(p.levelKinds) == 0 {
		return "root"
	}
	parts := make([]string, 0, len(p.levelKinds))
	for i, lk := range p.levelKinds {
		if k := p.levelKeys[i]; k != "" {
			parts = append(parts, k)
		} else {
			parts = append(parts, string(lk))
		}
	}
	return strings.Join(parts, "/")
}

func (p *Page) nestedEnabled(s page.Snapshot) bool {
	return s.Flag("ui.prompts_page", true)
}

func (p *Page) rows(s page.Snapshot) []navRow {
	return p.rowsBy(s, p.search.Matcher(s, "prompt"))
}

func (p *Page) rowsBy(s page.Snapshot, match domain.FilterMatcher) []navRow {
	lk, key, parent := p.currentLevel()
	return buildRows(s, lk, key, parent, lookup{text: p.search.Text(), match: match}, p.nestedEnabled(s))
}

func rowKey(r navRow) string {
	return string(r.target.level) + " " + r.target.key + " " + r.rec.ID
}

// Found are the folders and prompts that the filter would leave.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	p.ensure()
	left := map[string]bool{}
	for _, r := range p.rowsBy(s, match) {
		left[rowKey(r)] = r.kind != rowBack
	}
	var found []int
	for i, r := range p.rows(s) {
		if left[rowKey(r)] {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) listContentW() int {
	w := p.lastW
	if w >= previewMinWidth {
		w = max(34, min(56, (w*44)/100))
	}
	return max(10, w-5)
}

func (p *Page) previewContentW() int {
	if p.lastW < previewMinWidth {
		return 0
	}
	leftW := max(34, min(56, (p.lastW*44)/100))
	return max(12, p.lastW-leftW-1-4)
}

func (p *Page) pushLevel(t navTarget, s page.Snapshot) {
	c := p.host.Facts(s).Cursor
	p.levelCursors = append(p.levelCursors, list.Kept{At: c.At, Top: c.ViewTop})
	p.levelKinds = append(p.levelKinds, t.level)
	p.levelKeys = append(p.levelKeys, t.key)
	p.levelLabels = append(p.levelLabels, t.label)
	p.previewScroll = 0
	p.host.Reset()
	p.host.Refresh(s)
}

func (p *Page) popLevel(s page.Snapshot) bool {
	n := len(p.levelKinds)
	if n == 0 {
		return false
	}
	p.levelKinds = p.levelKinds[:n-1]
	p.levelKeys = p.levelKeys[:n-1]
	p.levelLabels = p.levelLabels[:n-1]
	var prev list.Kept
	if len(p.levelCursors) >= n {
		prev = p.levelCursors[n-1]
		p.levelCursors = p.levelCursors[:n-1]
	}
	p.previewScroll = 0
	p.host.Reset()
	raw, _ := json.Marshal(struct {
		Row list.Kept `json:"row"`
	}{Row: prev})
	p.host.Resume(raw, s)
	return true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.ensure()
	f := p.host.Facts(s)
	nested := p.nestedEnabled(s)
	layout := "nested"
	if !nested {
		layout = "flat"
	}
	extra := map[string]string{
		"depth":     strconv.Itoa(len(p.levelKinds)),
		"path":      p.pathID(),
		"layout":    layout,
		"rowKind":   "empty",
		"hasPrompt": "false",
	}
	f.Badge = page.Badge{Text: "✦ Prompts", Color: "violet"}
	f.Search = p.search.Facts()
	f.ModeFor = "prompt"
	f.NewKind = "prompt"
	f.Extra = extra
	f.Focused, f.HasFocused = domain.Record{}, false
	if i, ok := p.host.Current(); ok && i < len(p.shown) {
		cur := p.shown[i]
		switch cur.kind {
		case rowBack:
			extra["rowKind"] = "back"
			f.About = p.aboutRow(cur, s)
		case rowFolder:
			extra["rowKind"] = "folder"
			f.About = p.aboutRow(cur, s)
		case rowPrompt:
			extra["rowKind"] = "prompt"
			extra["hasPrompt"] = "true"
			f.Focused, f.HasFocused = cur.rec, true
		}
	} else {
		f.About = p.aboutEmpty(s)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.ensure()
	return p.host.Do(in, s)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.ensure()
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

type keptLevel struct {
	Kind  navLevelKind `json:"kind"`
	Key   string       `json:"key,omitempty"`
	Label string       `json:"label,omitempty"`
	From  list.Kept    `json:"from"`
}

func (p *Page) Keep(s page.Snapshot) any {
	p.ensure()
	var own []value.Field
	if len(p.levelKinds) > 0 {
		levels := make([]keptLevel, len(p.levelKinds))
		for i, kind := range p.levelKinds {
			levels[i] = keptLevel{kind, p.levelKeys[i], p.levelLabels[i], p.levelCursors[i]}
		}
		if raw, err := json.Marshal(levels); err == nil {
			var fv value.FieldValue
			if fv.UnmarshalJSON(raw) == nil {
				own = append(own, value.Field{Name: "levels", Value: fv})
			}
		}
	}
	if q := p.search.Text(); q != "" {
		own = append(own, declarative.Text("search", q))
	}
	if p.previewScroll > 0 {
		own = append(own, value.Field{Name: "preview", Value: value.IntOf(p.previewScroll)})
	}
	return p.host.Keep(s, own...)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	p.ensure()
	var k struct {
		Levels  []keptLevel `json:"levels"`
		Search  string      `json:"search"`
		Preview int         `json:"preview"`
	}
	ok := page.ReadKept(raw, &k)
	if ok {
		p.levelKinds, p.levelKeys, p.levelLabels, p.levelCursors = nil, nil, nil, nil
		for _, l := range k.Levels {
			p.levelKinds = append(p.levelKinds, l.Kind)
			p.levelKeys = append(p.levelKeys, l.Key)
			p.levelLabels = append(p.levelLabels, l.Label)
			p.levelCursors = append(p.levelCursors, l.From)
		}
		p.search.Return(k.Search)
	}
	p.host.Resume(raw, s)
	if ok { // last, since the host starts the preview at its top when it finds the row
		p.previewScroll = max(0, k.Preview)
	}
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
	case page.Wheel:
		return nil, true
	case page.Click:
		switch in.Kind {
		case "row", "section":
			if in.Double {
				p.host.Do(page.Select{Index: in.Index}, s)
				return nil, true
			}
		case "crumb":
			if p.nestedEnabled(s) {
				idx, err := strconv.Atoi(in.ID)
				if err != nil {
					idx = in.Index
				}
				if idx >= 0 {
					for len(p.levelKinds) > idx {
						p.popLevel(s)
					}
				}
			}
			return nil, true
		default:
			return nil, true
		}
	case page.Column:
		if !p.nestedEnabled(s) {
			return nil, true
		}
		if in.Step > 0 {
			p.drillSelected(s)
		} else if in.Step < 0 {
			p.popLevel(s)
		}
		return nil, true
	case page.Search:
		if p.search.Do(in) || in.Op == "clear" {
			p.previewScroll = 0
			p.host.Reset()
		}
		return nil, true
	case page.Show:
		p.focusRecord(in.Record, s)
		return nil, true
	case page.Reveal:
		p.focusRecord(in.Record, s)
		if f := p.Facts(s); f.Focused.Ref() != in.Record.Ref() && p.search.Text() != "" {
			p.search.Do(page.Search{Op: "clear"})
			p.focusRecord(in.Record, s)
		}
		return nil, true
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

func (p *Page) focusRecord(rec domain.Record, s page.Snapshot) {
	if (rec.Kind != "prompt" && rec.Kind != domain.DictationKind) || rec.ID == "" {
		return
	}
	find := func() bool {
		p.host.Refresh(s)
		if idx := slices.IndexFunc(p.shown, func(r navRow) bool {
			return r.kind == rowPrompt && r.rec.Ref() == rec.Ref()
		}); idx >= 0 {
			p.host.Focus(rowKey(p.shown[idx]))
			p.previewScroll = 0
			return true
		}
		return false
	}
	if find() || !p.nestedEnabled(s) {
		return
	}
	p.levelKinds, p.levelKeys, p.levelLabels, p.levelCursors = nil, nil, nil, nil
	p.host.Reset()
	p.pushLevel(navTarget{level: levelAll, key: "all", label: "All Prompts"}, s)
	find()
}

func (p *Page) drillSelected(s page.Snapshot) bool {
	if i, ok := p.host.Current(); ok && i < len(p.shown) && p.shown[i].kind == rowFolder {
		p.pushLevel(p.shown[i].target, s)
		return true
	}
	return false
}

func (p *Page) command(cmd page.Command, s page.Snapshot) []page.Effect {
	var cur *navRow
	if i, ok := p.host.Current(); ok && i < len(p.shown) {
		r := p.shown[i]
		cur = &r
	}
	switch cmd.Name {
	case "activate":
		if cur == nil {
			return nil
		}
		switch cur.kind {
		case rowBack:
			p.popLevel(s)
		case rowFolder:
			p.pushLevel(cur.target, s)
		case rowPrompt:
			return []page.Effect{page.Open{Ref: cur.rec.Ref()}}
		}
	case "drill":
		if cur == nil {
			return nil
		}
		switch cur.kind {
		case rowBack:
			p.popLevel(s)
		case rowFolder:
			p.pushLevel(cur.target, s)
		}
	case "back":
		if p.nestedEnabled(s) {
			p.popLevel(s)
		}
	case "create":
		lk, key, _ := p.currentLevel()
		return []page.Effect{page.Ask{
			Action: "record.create",
			Args:   map[string]any{"kind": "prompt", "props": prefillPropsForContext(lk, key, cur)},
		}}
	case "edit":
		if cur == nil || cur.kind != rowPrompt {
			return []page.Effect{page.Status{Text: "Select a prompt to edit (press l/enter to open folder)"}}
		}
		return []page.Effect{page.Form{Record: cur.rec}}
	case "run":
		if cur == nil || cur.kind != rowPrompt {
			return []page.Effect{page.Status{Text: "Select a prompt to run (press l/enter to open folder)"}}
		}
		return runPromptEffects(cur.rec)
	case "preview_down":
		p.previewScroll += max(1, cmd.N)
	case "preview_up":
		p.previewScroll = max(0, p.previewScroll-max(1, cmd.N))
	}
	return nil
}

func runPromptEffects(rec domain.Record) []page.Effect {
	body := strings.TrimSpace(promptBody(rec))
	if body == "" {
		body = rec.Title()
	}
	args := map[string]any{"title": rec.Title(), "prompt": body, "promptId": rec.ID}
	if pid := promptProjectID(rec); pid != "" {
		args["projectId"] = pid
	}
	if tk := promptTargetKind(rec); tk != "" {
		args["targetKind"] = tk
	}
	if model := promptModel(rec); model != "" {
		args["model"] = model
	}
	if harness := strings.TrimSpace(rec.StringProp("harness")); harness != "" {
		args["harness"] = harness
	}
	return []page.Effect{page.Ask{Action: "pane.spawn", Args: args}}
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	p.shown = p.rows(s)
	rows := p.shown
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(s) }}
	for _, r := range rows {
		cur := r
		var rec domain.Record
		if cur.kind == rowPrompt {
			rec = cur.rec
		}
		out.Lines = append(out.Lines, declarative.Line{
			Key: rowKey(cur), Section: cur.section, Heading: cur.section != "", Record: rec,
			Values: func() []value.Field { return p.rowValues(cur, s) },
		})
	}
	return out
}

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	nested := p.nestedEnabled(s)
	q := strings.TrimSpace(p.search.Text())
	pk := func(cmd, fb string) string { return page.CommandKey(s, "prompts", cmd, 0, fb) }
	newKey, altNew := pk("create", "n"), page.OtherCommandKey(s, "prompts", "create", 0, "a")
	if altNew == newKey {
		altNew = ""
	}
	editKey, runKey := pk("edit", "e"), pk("run", "r")
	searchKey := page.ActionKey(s, "ui.search.open", "/")
	hint := page.JoinHints(
		page.Hint("drill", "l", pk("drill", "space"), pk("activate", "enter")),
		page.Hint("back", "h", pk("back", "bksp")),
		page.Hint("open", "enter"),
		page.Hint("new", newKey, altNew),
		page.Hint("edit", editKey),
		page.Hint("run", runKey),
		page.Hint("filter", searchKey),
	)
	if !nested {
		hint = page.JoinHints(
			page.Hint("open", "enter"),
			page.Hint("new", newKey, altNew),
			page.Hint("edit", editKey),
			page.Hint("run", runKey),
			page.Hint("star", page.ActionKey(s, "record.toggle_star", "*")),
			page.Hint("filter (ui.prompts_page=false)", searchKey),
		)
	}
	emptyMsg := "No saved prompts match. Press n to create one."
	if q != "" {
		emptyMsg = "No matching folders or prompts. Press esc to clear filter."
	}
	crumbs := p.breadcrumbs()
	fields := []value.Field{
		declarative.Flag("nested", nested),
		{Name: "depth", Value: value.IntOf(len(p.levelKinds))},
		declarative.Flag("searching", q != ""),
		declarative.Text("filterBadge", fmt.Sprintf(" FILTER: %s ", q)),
		declarative.Text("hint", hint),
		declarative.Text("emptyMsg", emptyMsg),
		declarative.Text("crumbPath", "Path: "+strings.Join(crumbs, " › ")),
	}
	for i := 0; i < len(crumbs) && i < 4; i++ {
		fields = append(fields, declarative.Text(fmt.Sprintf("c%d", i), crumbs[i]))
	}
	return fields
}

func (p *Page) rowValues(row navRow, s page.Snapshot) []value.Field {
	cw := p.listContentW()
	kindStr := "back"
	switch row.kind {
	case rowFolder:
		kindStr = "folder"
	case rowPrompt:
		kindStr = "prompt"
	}
	starred := row.kind == rowPrompt && s.Starred(row.rec)
	colTone := cmp.Or(row.color, "dim")
	fields := []value.Field{
		declarative.Text("rowKind", kindStr),
		declarative.Flag("isPrompt", row.kind == rowPrompt),
		declarative.Flag("starred", starred),
		declarative.Toned("icon", row.icon, colTone),
		declarative.Text("rawLabel", row.label),
		declarative.Text("detail", row.detail),
	}

	switch row.kind {
	case rowBack:
		fields = append(fields, declarative.Text("label", row.label))
	case rowFolder:
		labelW := max(10, min(24, cw/2))
		fields = append(fields,
			declarative.Text("label", runewidth.Truncate(row.label, labelW, "…")),
			value.Field{Name: "labelW", Value: value.IntOf(labelW)},
		)
		var tail []declarative.Word
		used := 4 + labelW + 1
		if row.badge != "" {
			b := "[" + row.badge + "] "
			tail = append(tail, declarative.Word{Text: b, Tone: colTone, Cut: true})
			used += runewidth.StringWidth(b)
		}
		if cw-used > 4 {
			tail = append(tail, declarative.Word{Text: "› " + row.detail, Tone: "dim"})
		}
		fields = append(fields, declarative.Words("folderTail", tail...))

		if p.previewContentW() > 0 {
			childRows := buildRows(s, row.target.level, row.target.key, row.label, lookup{}, true)
			var previewRows []navRow
			for _, cr := range childRows {
				if cr.kind != rowBack {
					previewRows = append(previewRows, cr)
				}
			}
			fields = append(fields,
				declarative.Text("contentsHeading", fmt.Sprintf("CONTENTS (%d)", len(previewRows))),
				declarative.Flag("folderEmpty", len(previewRows) == 0),
			)
			for i, cr := range previewRows {
				if i >= 45 {
					break
				}
				suffix := ""
				if cr.badge != "" {
					suffix = " [" + cr.badge + "]"
				}
				ic := cmp.Or(cr.icon, "·")
				pad := " "
				if runewidth.StringWidth(ic) >= 2 {
					pad = ""
				}
				fields = append(fields, declarative.Words(fmt.Sprintf("fc%d", i),
					declarative.Word{Text: ic + pad, Tone: cmp.Or(cr.color, "dim"), Bold: true, Cut: true},
					declarative.Word{Text: cr.label + suffix, Tone: "text"},
				))
			}
		}
	case rowPrompt:
		end := page.DrawRightDots(p.ruler, 16, cw, -1, row.rec, 0, render.Palette{}, s)
		dotsW := max(0, cw-end)
		titleW := max(10, min(26, (end-4)*55/100))
		titleW = min(titleW, max(4, end-4))
		fields = append(fields,
			declarative.Text("label", runewidth.Truncate(row.label, titleW, "…")),
			value.Field{Name: "labelW", Value: value.IntOf(titleW)},
			value.Field{Name: "dotsW", Value: value.IntOf(dotsW)},
		)
		if pw := p.previewContentW(); pw > 0 {
			fields = append(fields, p.promptPreviewFields(row.rec, pw, s)...)
		}
	}
	return fields
}

func (p *Page) promptPreviewFields(rec domain.Record, pw int, s page.Snapshot) []value.Field {
	projByID, _ := projectIndex(s)
	cat := promptCategory(rec)
	catTone := "violet"
	catBadge := " " + strings.ToUpper(cat) + " "
	if isDictationPrompt(rec) {
		catTone = "emerald"
		catBadge = " 🎙 DICTATION "
	} else if isSummarizePrompt(rec) {
		catTone = "cyan"
	} else if cat == "review" {
		catTone = "amber"
	}
	var metaParts []string
	if projLabel := resolveProjectLabel(rec, projByID, s); projLabel != "" {
		metaParts = append(metaParts, "Project: "+projLabel)
	}
	if model := promptModel(rec); model != "" {
		metaParts = append(metaParts, "Model: "+model)
	}
	if tags := rec.Tags(); len(tags) > 0 {
		var tagStrs []string
		for _, tg := range tags {
			tagStrs = append(tagStrs, "#"+tg)
		}
		metaParts = append(metaParts, strings.Join(tagStrs, " "))
	}
	pills := refpill.For(s)
	lines := view.Rich(s, pills, promptBody(rec), max(12, pw))
	scroll := min(p.previewScroll, max(0, len(lines)-1))
	heading := "PROMPT TEMPLATE"
	if scroll > 0 {
		heading = fmt.Sprintf("PROMPT TEMPLATE (%s)", page.JoinHints(
			fmt.Sprintf("line %d/%d", scroll+1, len(lines)),
			page.Hint("scroll", page.CommandKey(s, "prompts", "preview_down", 0, "J"), page.CommandKey(s, "prompts", "preview_up", 0, "K")),
		))
	}
	fields := []value.Field{
		declarative.Text("rawTitle", rec.Title()),
		declarative.Text("refStr", rec.Ref().String()),
		declarative.Text("catTone", catTone),
		declarative.Text("catBadge", catBadge),
		declarative.Text("metaLine", strings.Join(metaParts, " · ")),
		declarative.Text("bodyHeading", heading),
		declarative.Flag("bodyEmpty", len(lines) == 0),
	}
	if sk := promptScopeKind(rec); sk != "" {
		fields = append(fields, declarative.Text("scopeBadge", " scope:"+sk+" "))
	}
	if tk := promptTargetKind(rec); tk != "" {
		fields = append(fields, declarative.Text("kindBadge", " kind:"+tk+" "))
	}
	if m := promptModel(rec); m != "" {
		fields = append(fields, declarative.Text("modelBadge", " model:"+m+" "))
	}
	if n := dotstrip.RecordRows(rec, s); n > 0 {
		fields = append(fields, declarative.Flag("hasDetailDots", true), declarative.Text("dotsPad", dotstrip.PadLines(n)))
	}
	return fields
}

func (p *Page) drawDots(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.shown) || p.shown[at.Line].kind != rowPrompt {
		return
	}
	page.DrawRightDots(at.Canvas.Screen, at.Rect.X+16, at.Rect.X+at.Rect.W, at.Rect.Y, p.shown[at.Line].rec, at.Back, at.Canvas.Palette, at.Snapshot)
}

func (p *Page) drawDetailDots(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.shown) || p.shown[at.Line].kind != rowPrompt || at.Clip.W <= 0 || at.Clip.H <= 0 {
		return
	}
	dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, p.shown[at.Line].rec, at.Back, at.Canvas.Palette, at.Snapshot)
}

func (p *Page) drawPromptBody(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.shown) || p.shown[at.Line].kind != rowPrompt || at.Rect.W < 8 || at.Rect.H < 1 {
		return
	}
	rec := p.shown[at.Line].rec
	pal := at.Canvas.Palette
	pills := refpill.For(at.Snapshot)
	lines := view.Rich(at.Snapshot, pills, promptBody(rec), max(12, at.Rect.W))
	scroll := min(p.previewScroll, max(0, len(lines)-1))
	for i := 0; scroll+i < len(lines) && i < at.Rect.H; i++ {
		lines[scroll+i].Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y+i, at.Rect.W, pills, refpill.Look{FG: pal.Text, BG: at.Back}, pal)
	}
}

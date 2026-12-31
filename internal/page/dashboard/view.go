package dashboard

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	maxHeaderSections = 12
	maxInspectLinks   = 12
	headerHintMinW    = 80
)

func (p *Page) withHosts() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("dashboard view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p.pageHost = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, MinW: 30, MinH: 6,
		Read: p.readPage, Do: noop,
		Painters: map[string]declarative.Painter{
			"sheet":         p.drawSheet,
			"inspector":     p.drawInspector,
			"expanded_card": p.drawExpandedCard,
		},
	})
	p.inspectHost = declarative.New(declarative.Spec{
		View: parts["inspector"], Arrange: presenter.NewList,
		Read: p.readInspector, Do: noop,
		Painters: map[string]declarative.Painter{
			"inspect_pills": p.drawInspectPills,
			"inspect_dots":  p.drawInspectDots,
		},
	})
	return p
}

func (p *Page) drawView() sheet.View {
	v := p.view
	if p.edit != nil {
		v.Draft, v.Caret = p.edit.String(), p.edit.Cursor()
	}
	v.ComposerEditing = p.composerEditing
	if p.composer != nil {
		v.ComposerText, v.ComposerCursor = p.composer.String(), p.composer.Cursor()
	}
	return v
}

func (p *Page) readPage(s page.Snapshot) declarative.Reading {
	return declarative.Reading{
		Values: func() []value.Field { return p.pageValues(p.drawView(), s) },
	}
}

func (p *Page) pageValues(v sheet.View, s page.Snapshot) []value.Field {
	noiseOn := s != nil && s.Flag(domain.DashboardShowNoiseSetting, false)
	noiseText := domain.NoiseTitle + " off"
	if noiseOn {
		noiseText = domain.NoiseTitle + " on"
	}
	in := v.Inspector(v.Hidden)
	inspOn := in.W > 0 && in.H > 0 && (!v.Small() || v.Peek)
	inspText := "Inspector off"
	if inspOn {
		inspText = "Inspector on"
	}
	layout := "full"
	if inspOn {
		switch {
		case v.Small():
			layout = "peek"
		case in.X > 0:
			layout = "side"
		default:
			layout = "below"
		}
	}
	showHints := chromeKeyHints(s) && v.W >= headerHintMinW
	noiseKey := ""
	if showHints {
		if k := page.CompactKey(page.KeyForMode(s, "ui.dashboard.toggle_noise", sheet.Mode)); k != "" {
			noiseKey = " " + k + " "
		}
	}
	inspKey := ""
	if showHints {
		k := cmp.Or(
			page.KeyForMode(s, "ui.dashboard.toggle_inspector", sheet.Mode),
			page.KeyFor(s, "ui.inspector.toggle"),
		)
		if k = page.CompactKey(k); k != "" {
			inspKey = " " + k + " "
		}
	}
	searchActive := v.Search != ""
	searchPill, searchKey := "", ""
	if searchActive {
		searchPill = " /" + v.Search + " "
	}
	if showHints {
		if sk := page.CompactKey(page.KeyFor(s, "ui.search.open")); sk != "" {
			searchKey = " " + sk + " "
			if !searchActive {
				searchPill = " Search "
			}
		}
	}
	noiseLabel := " " + noiseText + " "
	inspLabel := " " + inspText + " "
	out := []value.Field{
		declarative.Flag("loading", v.Board == nil),
		declarative.Flag("cardOpen", p.cardOpen),
		declarative.Text("layout", layout),
		{Name: "inspectorW", Value: value.IntOf(in.W)},
		{Name: "inspectorH", Value: value.IntOf(in.H)},
		declarative.Flag("noiseOn", noiseOn),
		declarative.Text("noiseLabel", noiseLabel),
		declarative.Flag("inspectorOn", inspOn),
		declarative.Text("inspectorLabel", inspLabel),
		declarative.Flag("hasSearch", searchPill != ""),
		declarative.Flag("searchActive", searchActive),
		declarative.Text("searchPill", searchPill),
	}
	if noiseKey != "" {
		out = append(out, declarative.Text("noiseKey", noiseKey))
	}
	if inspKey != "" {
		out = append(out, declarative.Text("inspectorKey", inspKey))
	}
	if searchKey != "" {
		out = append(out, declarative.Text("searchKey", searchKey))
	}

	scrollW := 0
	if room := v.Height - v.ViewHeight(); room > 0 {
		share := min(100, v.Scroll*100/room)
		out = append(out,
			declarative.Flag("hasScroll", true),
			slantedBar("scrollBar", 10, share, "accent"),
			declarative.Text("scrollPct", fmt.Sprintf("%3d%%", share)),
		)
		scrollW = 16
	}

	availW := max(0, v.W-2-runewidth.StringWidth("◈ Dashboard")-2-
		runewidth.StringWidth(noiseLabel)-runewidth.StringWidth(noiseKey)-1-
		runewidth.StringWidth(inspLabel)-runewidth.StringWidth(inspKey)-1-
		runewidth.StringWidth(searchPill)-runewidth.StringWidth(searchKey)-2-scrollW)
	used := 0
	for i, sec := range v.Sections() {
		if i >= maxHeaderSections {
			break
		}
		label := sec.Title
		if sec.Unread > 0 {
			label += fmt.Sprintf(" (%d)", sec.Unread)
		}
		need := runewidth.StringWidth(label)
		if i > 0 {
			need += 2
		}
		if used+need > availW {
			break
		}
		used += need
		tone := "muted"
		if sec.ID == v.Section && !v.OnStrip() {
			tone = cmp.Or(sec.Tone, "text")
		}
		k := strconv.Itoa(i)
		out = append(out,
			declarative.Toned("s"+k, label, tone),
			declarative.Text("s"+k+"id", sec.ID),
		)
	}
	return out
}

func (p *Page) drawSheet(at declarative.Place) {
	p.sheetArea = at.Rect
	sub := at.Canvas
	sub.Area = at.Rect
	p.drawView().DrawSheet(sub, at.Snapshot)
}

func (p *Page) drawInspector(at declarative.Place) {
	p.inspectArea = at.Rect
	sub := at.Canvas
	sub.Area = at.Rect
	p.inspectHost.Draw(sub, at.Snapshot)
}

func (p *Page) readInspector(s page.Snapshot) declarative.Reading {
	v := p.drawView()
	row, ok := inspectRow(v)
	if !ok {
		return declarative.Reading{
			Values: func() []value.Field { return []value.Field{declarative.Flag("hasRow", false)} },
		}
	}
	w := max(1, p.inspectArea.W-4)
	h := max(4, p.inspectArea.H-2)
	titleLines := board.Title(row.Title, w)
	dotsH := p.inspectDotsHeight(v, row, s, w, h)
	bodyLines := board.Lines(row, w)
	approxHeader := len(titleLines) + 1 + boolInt(row.Share >= 0) + 1 + 2 + dotsH
	availBody := max(1, h-approxHeader)
	first := max(0, min(v.Inspect, len(bodyLines)-availBody))
	visible := bodyLines[first:]
	lines := make([]declarative.Line, len(visible))
	for i, line := range visible {
		l := line
		lines[i] = declarative.Line{
			Key: strconv.Itoa(first + i),
			Values: func() []value.Field {
				return []value.Field{
					declarative.Toned("line", l.Text, cmp.Or(l.Tone, "dim")),
					declarative.Flag("head", l.Head),
				}
			},
		}
	}
	return declarative.Reading{
		Lines:  lines,
		Values: func() []value.Field { return p.inspectorValues(v, row, titleLines, dotsH, w, s) },
	}
}

func (p *Page) inspectorValues(v sheet.View, row board.Row, titleLines []string, dotsH, w int, s page.Snapshot) []value.Field {
	hasRead := false
	switch row.Record.Kind {
	case "turn", "question", "link", "pr", "document", "page", "agent_task", "topic":
		hasRead = true
	}
	readLabel := "Mark unread"
	if row.Unread {
		readLabel = "Mark read"
	}
	openLabel := labelled(s, "", "Open")
	if v.OnUpdate && v.HasUpdateButton() {
		openLabel = "⬆ Update"
		if s != nil && chromeKeyHints(s) {
			if k := page.CompactKey(page.KeyFor(s, "app.upgrade")); k != "" {
				openLabel = k + " ⬆ Update"
			}
		}
	}
	out := []value.Field{
		declarative.Flag("hasRow", true),
		declarative.Text("title", strings.Join(titleLines, "\n")),
		declarative.Flag("hasShare", row.Share >= 0),
		slantedBar("shareBar", max(1, w-8), row.Share, cmp.Or(row.Tone, "accent")),
		declarative.Text("shareCount", row.Count),
		declarative.Text("btnOpen", " "+openLabel+" "),
		declarative.Flag("hasPrompt", row.Pane != ""),
		declarative.Text("btnPrompt", " "+labelled(s, "ui.dashboard.prompt_pane", "Prompt")+" "),
		declarative.Flag("hasRead", hasRead),
		declarative.Text("btnRead", " "+labelled(s, "ui.dashboard.toggle_read", readLabel)+" "),
		declarative.Flag("hasRetry", row.Prompt != "" || row.Record.Kind == "run" || row.Record.Kind == "lane"),
		declarative.Text("btnRetry", " "+labelled(s, "ui.dashboard.retry", "Retry")+" "),
		declarative.Flag("hasCancel", row.Call != 0 || row.Pane != "" || row.Record.Kind == "run"),
		declarative.Text("btnCancel", " "+labelled(s, "ui.dashboard.cancel", "Cancel")+" "),
		declarative.Flag("hasDots", dotsH > 0),
		{Name: "dotsH", Value: value.IntOf(dotsH)},
	}
	return out
}

func (p *Page) drawInspectPills(at declarative.Place) {
	v := p.drawView()
	row, ok := inspectRow(v)
	if !ok {
		return
	}
	scr, pal, x, y, right := at.Canvas.Screen, at.Canvas.Palette, at.Rect.X, at.Rect.Y, at.Rect.X+at.Rect.W
	pills := append([]board.Pill{{Text: row.Glyph + " " + strings.ReplaceAll(row.Status, "_", " "), Tone: row.Tone}}, row.Pills...)
	for _, pill := range pills {
		fg := pal.SemanticColor(pill.Tone)
		if end := scr.DrawBadge(x, y, right, pill.Text, fg, render.BlendColor(at.Back, fg, 18, pal.SurfaceHi), false); end > x {
			x = end + 1
		}
	}
	if at.Snapshot != nil {
		if age := domain.Since(row.Since, at.Snapshot.Now()); age != "" && x < right {
			scr.DrawTruncated(x, y, right-x, age, pal.Muted, at.Back, 0)
		}
	}
}

func (p *Page) inspectDotsHeight(v sheet.View, row board.Row, s page.Snapshot, w, h int) int {
	if len(row.Dots) == 0 {
		return 0
	}
	dots, _ := v.Strip(row, s)
	if len(dots) == 0 {
		return 0
	}
	stripRows := 1
	if w > 0 && len(dots)*2 > w {
		stripRows = min(4, (len(dots)*2+w-1)/w)
	}
	room := min(maxInspectLinks, max(1, (h-6)/3))
	legendRows := min(len(dots), room)
	if len(dots) > room {
		legendRows = room + 1
	}
	return stripRows + 1 + legendRows + 1
}

func (p *Page) drawInspectDots(at declarative.Place) {
	v := p.drawView()
	row, ok := v.Row()
	if !ok || len(row.Dots) == 0 {
		return
	}
	scr, pal, r := at.Canvas.Screen, at.Canvas.Palette, at.Rect
	dots, style := v.Strip(row, at.Snapshot)
	style.RowBG = at.Back
	y := r.Y
	stripMax := max(1, min(4, r.H))
	y += dotstrip.Draw(scr, r.X, y, r.W, stripMax, dots, pal, style) + 1
	room := min(maxInspectLinks, max(1, r.H-(y-r.Y)-1))
	focused, has := at.Snapshot.FocusedDot()
	for i, dot := range dots {
		if y >= r.Y+r.H {
			break
		}
		if i >= room {
			scr.DrawTruncated(r.X, y, r.W, "and "+fmt.Sprint(len(dots)-i)+" more", pal.Muted, at.Back, 0)
			break
		}
		fg := pal.TextDim
		if has && focused.Ref == dot.Ref && at.Canvas.Live {
			fg = pal.Focus
		}
		scr.DrawTruncated(r.X, y, 2, string(render.DotGlyphRune(dot.Glyph)), pal.DotBlockBg(dot.Status, dot.Color), at.Back, 0)
		scr.DrawTruncated(r.X+2, y, max(0, r.W-2), dot.Label, fg, at.Back, 0)
		y++
	}
}

func chromeKeyHints(s page.Snapshot) bool {
	return s != nil && s.Flag(domain.ChromeKeyHintsSetting, true)
}

func labelled(s page.Snapshot, action, label string) string {
	if s == nil || action == "" || !chromeKeyHints(s) {
		return label
	}
	return strings.TrimSpace(page.KeyForMode(s, action, sheet.Mode) + " " + label)
}

func slantedBar(name string, width, share int, tone string) value.Field {
	if width <= 0 {
		return declarative.Text(name, "")
	}
	filled := min(max(share, 0), 100) * width / 100
	if share > 0 && filled == 0 {
		filled = 1
	}
	if share >= 100 {
		filled = width
	}
	return declarative.Words(name,
		declarative.Word{Text: strings.Repeat("▰", filled), Tone: tone, Cut: true},
		declarative.Word{Text: strings.Repeat("▱", width-filled), Tone: "muted", Cut: true},
	)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func inspectRow(v sheet.View) (board.Row, bool) {
	if v.OnUpdate && v.HasUpdateButton() {
		return updateInspectorRow(v.Update), true
	}
	return v.Row()
}

func updateInspectorRow(u page.PendingUpdate) board.Row {
	title := "Update Mabuchii"
	if u.InstalledVersion != "" {
		title = "Update to " + u.InstalledVersion
	}
	var pills []board.Pill
	switch {
	case u.ClientOutdated && u.DaemonOutdated:
		pills = append(pills, board.Pill{Text: "client + daemon", Tone: "amber"})
	case u.DaemonOutdated:
		pills = append(pills, board.Pill{Text: "daemon", Tone: "amber"})
	case u.ClientOutdated:
		pills = append(pills, board.Pill{Text: "client", Tone: "cyan"})
	}
	from := u.RunningVersion
	if !u.ClientOutdated && u.DaemonOutdated {
		from = u.DaemonVersion
	}
	if from != "" && u.InstalledVersion != "" && from != u.InstalledVersion {
		pills = append(pills, board.Pill{Text: from + " → " + u.InstalledVersion, Tone: "sky"})
	}

	var body []board.Line
	if u.RunningVersion != "" && u.InstalledVersion != "" {
		body = append(body, board.Line{Text: fmt.Sprintf("Running %s → Installed %s", u.RunningVersion, u.InstalledVersion), Tone: "text"})
	}
	if u.DaemonOutdated && u.DaemonVersion != "" {
		body = append(body, board.Line{Text: "Daemon running " + u.DaemonVersion, Tone: "amber"})
	}
	if u.Later != "" {
		body = append(body, board.Line{Text: u.Later, Tone: "amber"})
	}
	if len(u.Releases) > 0 {
		for _, rel := range u.Releases {
			body = append(body, board.Line{Text: rel.Version, Tone: "sky", Head: true})
			if len(rel.Changes) == 0 {
				body = append(body, board.Line{Text: "Release details pending", Tone: "muted"})
				continue
			}
			for _, ch := range rel.Changes {
				t := strings.TrimSpace(ch.Title)
				d := strings.TrimSpace(ch.Text)
				if t != "" {
					body = append(body, board.Line{Text: "• " + t, Tone: "text"})
				}
				if d != "" && d != t {
					body = append(body, board.Line{Text: "  " + d, Tone: "dim"})
				}
			}
		}
	} else {
		if len(u.Versions) > 0 {
			body = append(body, board.Line{Text: "Pending releases", Tone: "sky", Head: true})
			for _, ver := range u.Versions {
				body = append(body, board.Line{Text: "• " + ver, Tone: "text"})
			}
		}
		if u.Summary != "" {
			body = append(body, board.Line{Text: u.Summary, Tone: "dim"})
		}
	}
	return board.Row{
		Title:  title,
		Glyph:  "⬆",
		Status: "update ready",
		Tone:   "emerald",
		Pills:  pills,
		Share:  -1,
		Body:   body,
	}
}

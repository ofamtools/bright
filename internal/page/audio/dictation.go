package audio

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

// Plain-data dialog answers emitted through page.Result for Bright's reusable dialogStack.
type (
	DictationToggleRecord struct {
		Device string
	}
	DictationPickPane struct{}
	DictationPickBank struct{}
	DictationSubmit   struct {
		Route        string
		Transcript   string
		TargetPaneID string
		Device       string
		Backend      string
		AudioPath    string
		DurationSec  int
		RecordID     string
	}
	DictationCancel struct{}
)

// DictationPage is the Phase-1 Dictation view hosted directly inside Bright's single
// reusable modal container (dialogStack) — no bespoke *_modal.go wrapper.
type DictationPage struct {
	session domain.DictationSession
	buf     *textedit.Buffer
	editing bool
	w, h    int
}

// DictationSpec builds a page.Spec for the global Dictation dialog. KeysFirst lets 1, 2 and 3
// choose the route instead of starting a count.
func DictationSpec(initial domain.DictationSession) page.Spec {
	key := func(name, mode, cmd string) page.Key {
		return page.Key{Name: name, Mode: mode, Intent: page.Command{Name: cmd}}
	}
	return page.Spec{
		New: func() page.Page {
			return &DictationPage{
				session: initial,
				buf:     textedit.New(initial.Transcript),
			}
		},
		KeysFirst: true,
		Keys: []page.Key{
			// Normal mode controls
			key("space", "normal", "toggle_record"),
			key("r", "normal", "toggle_record"),
			key("1", "normal", "route_focused"),
			key("2", "normal", "route_pane"),
			key("3", "normal", "route_bank"),
			key("tab", "normal", "route_next"),
			key("backtab", "normal", "route_prev"),
			key("l", "normal", "route_next"),
			key("right", "normal", "route_next"),
			key("h", "normal", "route_prev"),
			key("left", "normal", "route_prev"),
			key("p", "normal", "pick_pane"),
			key("b", "normal", "pick_bank"),
			key("i", "normal", "edit"),
			key("a", "normal", "edit"),
			key("y", "normal", "copy"),
			key("enter", "normal", "submit"),
			key("esc", "normal", "cancel"),
			key("q", "normal", "cancel"),

			// Insert mode controls (for editing/typing transcript directly)
			key("esc", "insert", "normal"),
			key("enter", "insert", "normal"),
			key("alt+enter", "insert", "submit"),
		},
	}
}

// WakeAt ticks the live recording / transcribing elapsed timer inside the modal.
func (d *DictationPage) WakeAt() time.Time {
	if d.session.State == domain.DictationRecording || d.session.State == domain.DictationTranscribing {
		return time.Now().Add(250 * time.Millisecond)
	}
	return time.Time{}
}

func (d *DictationPage) Facts(page.Snapshot) page.Facts {
	txt := d.buf.String()
	extra := map[string]string{
		"state": d.session.State,
		"route": d.session.Route,
	}
	if d.editing {
		extra["editing"] = "true"
	}
	return page.Facts{
		Editing:  d.editing,
		Caret:    d.buf.Cursor(),
		TextLen:  utf8.RuneCountInString(txt),
		EditText: txt,
		Badge:    page.Badge{Text: "♪ Dictation", Color: "emerald"},
		Extra:    extra,
	}
}

func (d *DictationPage) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		d.w, d.h = in.W, in.H
	case page.Column:
		d.stepRoute(in.Step)
	case page.DictationProgress:
		d.session.State = in.State
		d.session.Error = in.Error
		d.session.Device = cmp.Or(in.Device, d.session.Device)
		d.session.AudioPath = cmp.Or(in.AudioPath, d.session.AudioPath)
		if !in.StartedAt.IsZero() {
			d.session.StartedAt = in.StartedAt
		}
	case page.DictationTranscribed:
		d.session.State = domain.DictationReady
		d.session.Error = ""
		d.session.Backend = in.Backend
		d.session.Device = cmp.Or(in.Device, d.session.Device)
		d.session.AudioPath = in.AudioPath
		d.session.DurationSec = in.DurationSec
		if in.Transcript != "" {
			d.buf.Set(in.Transcript)
			d.session.Transcript = in.Transcript
		}
	case page.DictationPaneChosen:
		d.session.TargetPaneID = in.PaneID
		d.session.TargetPane = in.Title
		d.setRoute(domain.DictationRoutePane)
	case page.DictationLoaded:
		d.session.RecordID = in.RecordID
		d.session.Transcript = in.Transcript
		d.session.State = domain.DictationReady
		d.session.Error = ""
		d.buf.Set(in.Transcript)
	case page.Type:
		if d.editing {
			d.buf.TypeRune(in.Rune)
			d.session.Transcript = d.buf.String()
		}
	case page.Edit:
		if d.editing {
			d.buf.ApplyReadline(in.Op)
			d.session.Transcript = d.buf.String()
		}
	case page.ReplaceText:
		if d.editing {
			d.buf.ReplaceBeforeCaret(in.Back, in.Text)
			d.session.Transcript = d.buf.String()
		}
	case page.Click:
		switch in.Kind {
		case "route":
			d.setRoute(in.ID)
		case "action":
			return d.command(in.ID)
		}
	case page.Command:
		return d.command(in.Name)
	}
	return nil
}

var routeOrder = []string{
	domain.DictationRouteFocused,
	domain.DictationRoutePane,
	domain.DictationRouteBank,
}

func (d *DictationPage) setRoute(route string) {
	d.session.Route = domain.NormalizeDictationRoute(route)
}

func (d *DictationPage) stepRoute(delta int) {
	idx := 0
	for i, r := range routeOrder {
		if r == d.session.Route {
			idx = i
			break
		}
	}
	next := ((idx+delta)%len(routeOrder) + len(routeOrder)) % len(routeOrder)
	d.session.Route = routeOrder[next]
}

func (d *DictationPage) command(name string) []page.Effect {
	switch name {
	case "toggle_record":
		d.editing = false
		return []page.Effect{page.Result{Value: DictationToggleRecord{Device: d.session.Device}}}
	case "route_focused":
		d.setRoute(domain.DictationRouteFocused)
	case "route_pane":
		d.setRoute(domain.DictationRoutePane)
	case "route_bank":
		d.setRoute(domain.DictationRouteBank)
	case "route_next":
		d.stepRoute(1)
	case "route_prev":
		d.stepRoute(-1)
	case "pick_pane":
		d.editing = false
		return []page.Effect{page.Result{Value: DictationPickPane{}}}
	case "pick_bank":
		d.editing = false
		return []page.Effect{page.Result{Value: DictationPickBank{}}}
	case "edit":
		d.editing = true
		d.buf.SetCursor(d.buf.Len())
	case "normal":
		d.editing = false
	case "copy":
		txt := strings.TrimSpace(d.buf.String())
		if txt == "" {
			return []page.Effect{page.Status{Text: "Nothing to copy yet"}}
		}
		return []page.Effect{page.Copy{Text: txt, What: "dictation transcript"}}
	case "submit":
		if d.session.State == domain.DictationRecording {
			return []page.Effect{page.Result{Value: DictationToggleRecord{Device: d.session.Device}}}
		}
		txt := strings.TrimSpace(d.buf.String())
		if txt == "" {
			return []page.Effect{page.Status{Text: "Record audio (space) or press i to type a transcript first", IsErr: true}}
		}
		d.editing = false
		return []page.Effect{
			page.Result{Value: DictationSubmit{
				Route:        d.session.Route,
				Transcript:   txt,
				TargetPaneID: d.session.TargetPaneID,
				Device:       d.session.Device,
				Backend:      cmp.Or(d.session.Backend, "manual"),
				AudioPath:    d.session.AudioPath,
				DurationSec:  d.session.DurationSec,
				RecordID:     d.session.RecordID,
			}},
			page.Close{},
		}
	case "cancel":
		d.editing = false
		return []page.Effect{
			page.Result{Value: DictationCancel{}},
			page.Close{},
		}
	}
	return nil
}

func (d *DictationPage) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	c.Screen.DrawBox(r, pal.Border, pal.Bg, true)
	c.Screen.DrawText(r.X+2, r.Y, max(0, r.W-4), " ♪ Dictation ", pal.Cyan, pal.Bg, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: max(1, r.W-4), H: max(1, r.H-2)}
	c.Screen.FillRect(inner, ' ', pal.Text, pal.Bg, 0)
	if inner.W < 30 || inner.H < 9 {
		c.Screen.DrawTruncated(inner.X, inner.Y, inner.W, "Dictation modal needs more room", pal.Muted, pal.Bg, 0)
		return
	}

	y := inner.Y
	// Row 1: Live status badge + device + backend readiness
	stLabel, stCol := d.statusHeader(s, pal)
	end := c.Screen.DrawBadge(inner.X, y, inner.X+inner.W, stLabel, pal.Bg, stCol, true)
	micLabel := "  Mic: " + cmp.Or(d.session.Device, "System Default")
	if d.session.Capability.STTBackend != "" {
		micLabel += "  ·  STT: " + d.session.Capability.STTBackend
		if d.session.Capability.Model != "" {
			micLabel += " (" + d.session.Capability.Model + ")"
		}
	}
	c.Screen.DrawTruncated(end+1, y, max(0, inner.X+inner.W-end-1), micLabel, pal.TextDim, pal.Bg, 0)
	y += 2

	// Row 2: Routing destination selector pills (Focused Element / Agent Pane / Dictation Bank)
	c.Screen.DrawText(inner.X, y, 10, "ROUTE TO:", pal.Cyan, pal.Bg, vt.AttrBold)
	px := inner.X + 10
	type routeOpt struct {
		id, num, label string
		col            vt.Color
	}
	focusLbl := "Focused Element"
	if d.session.HasFocused && d.session.TargetLabel != "" {
		focusLbl = "Focused (" + d.session.TargetLabel + ")"
	} else if !d.session.HasFocused {
		focusLbl = "Focused (none)"
	}
	paneLbl := "Agent Pane"
	if d.session.TargetPane != "" {
		paneLbl = "Pane (" + d.session.TargetPane + ")"
	}
	opts := []routeOpt{
		{domain.DictationRouteFocused, "1", focusLbl, pal.Cyan},
		{domain.DictationRoutePane, "2", paneLbl, pal.Violet},
		{domain.DictationRouteBank, "3", "Dictation Bank", pal.Amber},
	}
	for _, opt := range opts {
		active := d.session.Route == opt.id
		fg, bg := pal.TextDim, pal.Surface
		if active {
			fg, bg = pal.Bg, opt.col
		}
		pill := fmt.Sprintf(" %s %s ", opt.num, opt.label)
		if px+len(pill) > inner.X+inner.W {
			break
		}
		nx := c.Screen.DrawBadge(px, y, inner.X+inner.W, pill, fg, bg, active)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: px, Y: y, W: nx - px, H: 1}, Scope: "modal", Kind: "route", ID: opt.id, Index: -1})
		px = nx + 1
	}
	y += 2

	// Setup warning / error banner if applicable
	if d.session.Error != "" {
		c.Screen.DrawTruncated(inner.X, y, inner.W, "Error: "+d.session.Error, pal.Rose, pal.Bg, vt.AttrBold)
		y++
	} else if !d.session.Capability.Available && d.session.Capability.SetupHint != "" {
		c.Screen.DrawTruncated(inner.X, y, inner.W, "Setup: "+d.session.Capability.SetupHint, pal.Amber, pal.Bg, 0)
		y++
	}

	// Transcript editor box
	boxH := max(3, inner.Y+inner.H-y-3)
	boxRect := render.Rect{X: inner.X, Y: y, W: inner.W, H: boxH}
	borderCol := pal.Border
	boxTitle := " Transcript (press i to edit · space to record) "
	if d.editing {
		borderCol = pal.Focus
		boxTitle = " Transcript [INSERT — esc done · alt+enter route] "
	} else if d.session.State == domain.DictationRecording {
		borderCol = pal.Rose
		boxTitle = " Recording… press space or r to stop & transcribe "
	}
	c.Screen.DrawBox(boxRect, borderCol, pal.Surface, true)
	c.Screen.DrawText(boxRect.X+2, boxRect.Y, max(0, boxRect.W-4), boxTitle, pal.TextDim, pal.Surface, 0)

	txt := d.buf.String()
	textArea := render.Rect{X: boxRect.X + 2, Y: boxRect.Y + 1, W: max(1, boxRect.W-4), H: max(1, boxRect.H-2)}
	if txt == "" && !d.editing {
		placeholder := "Press space to start recording, b to pull from Dictation Bank, or i to type text."
		c.Screen.DrawTruncated(textArea.X, textArea.Y, textArea.W, placeholder, pal.Muted, pal.Surface, 0)
	} else {
		lines := wrapLines(txt, textArea.W)
		for i := 0; i < min(len(lines), textArea.H); i++ {
			c.Screen.DrawTruncated(textArea.X, textArea.Y+i, textArea.W, lines[i], pal.Text, pal.Surface, 0)
		}
		if d.editing {
			cx, cy := caretXY(txt, d.buf.Cursor(), textArea.W)
			if cy >= 0 && cy < textArea.H && cx >= 0 && cx < textArea.W {
				c.Screen.SetCell(textArea.X+cx, textArea.Y+cy, vt.Cell{Rune: '▎', FG: pal.Focus, BG: pal.Surface, Width: 1})
			}
		}
	}

	// Bottom info + key hints
	footY := inner.Y + inner.H - 2
	bankCount := 0
	if s != nil {
		bankCount = s.Count(domain.DictationKind)
	}
	c.Screen.DrawTruncated(inner.X, footY, inner.W,
		fmt.Sprintf("Every confirmed dictation is also archived in the Dictation History Bank (%d saved).", bankCount),
		pal.Muted, pal.Bg, 0)

	hints := "space/r rec · 1/2/3 route · p pick pane · b history bank · i edit · y copy · enter send/save · esc close"
	if d.editing {
		hints = "Type or paste transcript · esc back to modal controls · alt+enter route now"
	} else if d.session.State == domain.DictationRecording {
		hints = "● RECORDING — press space, r, or enter to stop and transcribe · esc cancel"
	}
	c.Screen.DrawTruncated(inner.X, footY+1, inner.W, hints, pal.Cyan, pal.Bg, 0)
}

func (d *DictationPage) statusHeader(s page.Snapshot, pal render.Palette) (string, vt.Color) {
	now := time.Now()
	if s != nil {
		now = s.Now()
	}
	switch d.session.State {
	case domain.DictationRecording:
		elapsed := 0
		if !d.session.StartedAt.IsZero() {
			elapsed = max(0, int(now.Sub(d.session.StartedAt).Seconds()))
		}
		return fmt.Sprintf(" ● REC %02d:%02d ", elapsed/60, elapsed%60), pal.Rose
	case domain.DictationTranscribing:
		return " ◌ TRANSCRIBING… ", pal.Amber
	case domain.DictationReady:
		return " ✓ READY TO ROUTE ", pal.Emerald
	case domain.DictationFailed:
		return " ✗ ERROR ", pal.Rose
	default:
		if d.session.Capability.Available {
			return " ♪ READY ", pal.Emerald
		}
		return " ♪ MANUAL / SETUP ", pal.Amber
	}
}

func wrapLines(s string, width int) []string {
	if width <= 1 {
		return []string{s}
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		runes := []rune(para)
		if len(runes) == 0 {
			out = append(out, "")
			continue
		}
		for len(runes) > width {
			out = append(out, string(runes[:width]))
			runes = runes[width:]
		}
		out = append(out, string(runes))
	}
	return out
}

func caretXY(s string, cursor, width int) (x, y int) {
	if width <= 1 {
		return 0, 0
	}
	runes := []rune(s)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	for _, r := range runes[:cursor] {
		if r == '\n' {
			y++
			x = 0
			continue
		}
		x++
		if x >= width {
			y++
			x = 0
		}
	}
	return x, y
}

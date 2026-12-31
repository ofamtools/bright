package audio

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

// Plain-data dialog answers emitted through page.Result for Mabuchii's reusable dialogStack.
type (
	DictationToggleRecord struct{ Device string }
	DictationPickPane     struct{}
	DictationPickBank     struct{}
	DictationSubmit       struct {
		Route, Transcript, TargetPaneID, Device, Backend, AudioPath, RecordID string
		DurationSec                                                           int
		FromBank                                                              bool // the text is as it was loaded from the bank
	}
	DictationCancel struct{}
)

// DictationPage is the Phase-1 Dictation view hosted directly inside Mabuchii's single
// reusable modal container (dialogStack) — no bespoke *_modal.go wrapper.
type DictationPage struct {
	host    *declarative.Host
	session domain.DictationSession
	buf     *textedit.Buffer
	editing bool
	loaded  string // the text that came from the bank, until something new is recorded
}

// DictationSpec builds a page.Spec for the global Dictation dialog.
// Column motions (h/left/l/right) arrive via page.Column from picker ui.motion;
// alt+enter in insert mode submits via page.Edit{Op: "newline"}.
func DictationSpec(initial domain.DictationSession) page.Spec {
	var keys []page.Key
	for _, k := range [][3]string{
		{"space", "normal", "toggle_record"}, {"r", "normal", "toggle_record"},
		{"1", "normal", "route_focused"}, {"2", "normal", "route_pane"}, {"3", "normal", "route_bank"},
		{"tab", "normal", "route_next"}, {"backtab", "normal", "route_prev"},
		{"p", "normal", "pick_pane"}, {"b", "normal", "pick_bank"},
		{"i", "normal", "edit"}, {"a", "normal", "edit"}, {"y", "normal", "copy"},
		{"enter", "normal", "submit"}, {"esc", "normal", "cancel"}, {"q", "normal", "cancel"},
		{"esc", "insert", "normal"}, {"enter", "insert", "normal"},
	} {
		keys = append(keys, page.Key{Name: k[0], Mode: k[1], Intent: page.Command{Name: k[2]}})
	}
	return page.Spec{
		New: func() page.Page {
			d := &DictationPage{session: initial, buf: textedit.New(initial.Transcript)}
			d.initHost()
			return d
		},
		Keys: keys,
	}
}

func (d *DictationPage) initHost() {
	d.host = declarative.New(declarative.Spec{
		View: viewPart("dictation"), Arrange: presenter.NewList,
		MinW: 34, MinH: 11, Read: d.read, Do: d.do,
		Painters: map[string]declarative.Painter{"routes": d.drawRoutes},
	})
}

func (d *DictationPage) WakeAt() time.Time {
	if d.session.State == domain.DictationRecording || d.session.State == domain.DictationTranscribing {
		return time.Now().Add(250 * time.Millisecond)
	}
	return time.Time{}
}

func (d *DictationPage) Facts(page.Snapshot) page.Facts {
	txt := d.buf.String()
	extra := map[string]string{"state": d.session.State, "route": d.session.Route}
	if d.editing {
		extra["editing"] = "true"
	}
	return page.Facts{
		Editing: d.editing, Caret: d.buf.Cursor(), TextLen: utf8.RuneCountInString(txt),
		EditText: txt, Badge: page.Badge{Text: "♪ Dictation", Color: "emerald"}, Extra: extra,
	}
}

func (d *DictationPage) Do(in page.Intent, s page.Snapshot) []page.Effect { return d.host.Do(in, s) }
func (d *DictationPage) Draw(c page.Canvas, s page.Snapshot)              { d.host.Draw(c, s) }

func (d *DictationPage) do(in page.Intent, _ page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		return nil, false
	case page.Column:
		d.stepRoute(in.Step)
	case page.DictationProgress:
		d.session.State, d.session.Error = in.State, in.Error
		d.session.Device, d.session.AudioPath = cmp.Or(in.Device, d.session.Device), cmp.Or(in.AudioPath, d.session.AudioPath)
		if !in.StartedAt.IsZero() {
			d.session.StartedAt = in.StartedAt
		}
	case page.DictationTranscribed:
		d.session.State, d.session.Error, d.session.Backend = domain.DictationReady, "", in.Backend
		d.session.Device, d.session.AudioPath, d.session.DurationSec = cmp.Or(in.Device, d.session.Device), in.AudioPath, in.DurationSec
		d.session.RecordID = cmp.Or(in.RecordID, d.session.RecordID)
		if in.Transcript != "" {
			if existing := d.buf.String(); strings.TrimSpace(existing) != "" {
				runes := []rune(existing)
				cur := min(max(d.buf.Cursor(), 0), len(runes))
				sep := ""
				if cur > 0 {
					prev := runes[cur-1]
					if prev != ' ' && prev != '\n' && prev != '\t' {
						sep = " "
					}
				}
				d.buf.ReplaceBeforeCaret(0, sep+in.Transcript)
			} else {
				d.buf.Set(in.Transcript)
			}
			d.session.Transcript, d.loaded = d.buf.String(), ""
		}
	case page.DictationPaneChosen:
		d.session.TargetPaneID, d.session.TargetPane = in.PaneID, in.Title
		d.setRoute(domain.DictationRoutePane)
	case page.DictationLoaded:
		d.session.RecordID, d.session.Transcript, d.session.State, d.session.Error = in.RecordID, in.Transcript, domain.DictationReady, ""
		d.loaded = strings.TrimSpace(in.Transcript)
		d.buf.Set(in.Transcript)
	case page.Type:
		if d.editing {
			d.buf.TypeRune(in.Rune)
			d.session.Transcript = d.buf.String()
		}
	case page.Edit:
		if d.editing {
			if in.Op == "newline" {
				return d.command("submit"), true
			}
			d.buf.ApplyReadline(in.Op)
			d.session.Transcript = d.buf.String()
		}
	case page.ReplaceText:
		d.buf.ReplaceBeforeCaret(in.Back, in.Text)
		d.session.Transcript = d.buf.String()
	case page.Click:
		if in.Kind == "route" {
			d.setRoute(in.ID)
		} else if in.Kind == "action" {
			return d.command(in.ID), true
		}
	case page.Command:
		return d.command(in.Name), true
	default:
		return nil, false
	}
	return nil, true
}

var routeOrder = []string{domain.DictationRouteFocused, domain.DictationRoutePane, domain.DictationRouteBank}

func (d *DictationPage) setRoute(route string) {
	d.session.Route = domain.NormalizeDictationRoute(route)
}

func (d *DictationPage) stepRoute(delta int) {
	idx := max(0, slices.Index(routeOrder, d.session.Route))
	d.session.Route = routeOrder[((idx+delta)%len(routeOrder)+len(routeOrder))%len(routeOrder)]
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
		if txt := strings.TrimSpace(d.buf.String()); txt != "" {
			return []page.Effect{page.Copy{Text: txt, What: "dictation transcript"}}
		}
		return []page.Effect{page.Status{Text: "Nothing to copy yet"}}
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
				Route: d.session.Route, Transcript: txt, TargetPaneID: d.session.TargetPaneID,
				Device: d.session.Device, Backend: cmp.Or(d.session.Backend, "manual"),
				AudioPath: d.session.AudioPath, DurationSec: d.session.DurationSec, RecordID: d.session.RecordID,
				FromBank: txt == d.loaded,
			}},
			page.Close{},
		}
	case "cancel":
		d.editing = false
		return []page.Effect{page.Result{Value: DictationCancel{}}, page.Close{}}
	}
	return nil
}

func (d *DictationPage) read(s page.Snapshot) declarative.Reading {
	w, _ := d.host.Size()
	textW := max(1, w-8)
	txt := d.buf.String()
	lines := wrapLines(txt, textW)
	cx, cy := caretXY(txt, d.buf.Cursor(), textW)
	out := make([]declarative.Line, len(lines))
	for i, line := range lines {
		out[i] = declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field {
			if d.editing && i == cy {
				runes := []rune(line)
				pos := min(max(0, cx), len(runes))
				return []value.Field{declarative.Words("line",
					declarative.Word{Text: string(runes[:pos]), Tone: "text", Cut: true},
					declarative.Word{Text: "▎", Tone: "focus", Cut: true},
					declarative.Word{Text: string(runes[pos:]), Tone: "text", Cut: true},
				)}
			}
			return []value.Field{declarative.Text("line", line)}
		}}
	}
	return declarative.Reading{Lines: out, Values: func() []value.Field { return d.values(s) }}
}

func (d *DictationPage) values(s page.Snapshot) []value.Field {
	stLabel, stTone := d.statusHeader(s)
	micLabel := "  Mic: " + cmp.Or(d.session.Device, "System Default")
	if d.session.Capability.STTBackend != "" {
		micLabel += "  ·  STT: " + d.session.Capability.STTBackend
		if d.session.Capability.Model != "" {
			micLabel += " (" + d.session.Capability.Model + ")"
		}
	}
	banner, bannerTone := "", ""
	if d.session.Error != "" {
		banner, bannerTone = "Error: "+d.session.Error, "rose"
	} else if !d.session.Capability.Available && d.session.Capability.SetupHint != "" {
		banner, bannerTone = "Setup: "+d.session.Capability.SetupHint, "amber"
	}
	boxTitle := "Transcript (" + page.JoinHints("press i to edit", page.Hint("to record", "space")) + ")"
	hints := page.JoinHints(
		page.Hint("rec", "space", "r"),
		page.Hint("route", "1", "2", "3"),
		page.Hint("pick pane", "p"),
		page.Hint("history bank", "b"),
		page.Hint("edit", "i"),
		page.Hint("copy", "y"),
		page.Hint("send/save", "enter"),
		page.Hint("close", "esc"),
	)
	if d.editing {
		boxTitle = "Transcript [INSERT — " + page.JoinHints(page.Hint("done", "esc"), page.Hint("route", "alt+enter")) + "]"
		hints = page.JoinHints("Type or paste transcript", page.Hint("back to modal controls", "esc"), page.Hint("route now", "alt+enter"))
	} else if d.session.State == domain.DictationRecording {
		boxTitle = "Recording… press space or r to stop & transcribe"
		hints = page.JoinHints("● RECORDING — press space, r, or enter to stop and transcribe", page.Hint("cancel", "esc"))
	}
	bankCount := 0
	if s != nil {
		bankCount = s.Count(domain.DictationKind)
	}
	out := []value.Field{
		declarative.Text("stLabel", " "+stLabel+" "), declarative.Text("stTone", stTone), declarative.Text("micLabel", micLabel),
		declarative.Flag("hasErr", d.session.Error != ""), declarative.Flag("editing", d.editing),
		declarative.Flag("recording", d.session.State == domain.DictationRecording), declarative.Text("boxTitle", boxTitle),
		declarative.Flag("showPlaceholder", d.buf.String() == "" && !d.editing),
		declarative.Text("bankNote", fmt.Sprintf("Every confirmed dictation is also archived in the Dictation History Bank (%d saved).", bankCount)),
		declarative.Text("hints", hints),
	}
	if banner != "" {
		out = append(out, declarative.Toned("banner", banner, bannerTone))
	}
	return out
}

func (d *DictationPage) drawRoutes(at declarative.Place) {
	pal := at.Canvas.Palette
	focusLbl, paneLbl := "Focused Element", "Agent Pane"
	if d.session.HasFocused && d.session.TargetLabel != "" {
		focusLbl = "Focused (" + d.session.TargetLabel + ")"
	} else if !d.session.HasFocused {
		focusLbl = "Focused (none)"
	}
	if d.session.TargetPane != "" {
		paneLbl = "Pane (" + d.session.TargetPane + ")"
	}
	opts := []struct {
		id, num, label string
		col            vt.Color
	}{
		{domain.DictationRouteFocused, "1", focusLbl, pal.Cyan},
		{domain.DictationRoutePane, "2", paneLbl, pal.Violet},
		{domain.DictationRouteBank, "3", "Dictation Bank", pal.Amber},
	}
	px, maxX := at.Rect.X, at.Rect.X+at.Rect.W
	for _, opt := range opts {
		active := d.session.Route == opt.id
		fg, bg := pal.TextDim, pal.Surface
		if active {
			fg, bg = pal.Bg, opt.col
		}
		pill := fmt.Sprintf(" %s %s ", opt.num, opt.label)
		if px+len(pill) > maxX {
			break
		}
		nx := at.Canvas.Screen.DrawBadge(px, at.Rect.Y, maxX, pill, fg, bg, active)
		at.Canvas.Screen.AddHit(render.HitZone{Rect: render.Rect{X: px, Y: at.Rect.Y, W: nx - px, H: 1}, Scope: "modal", Kind: "route", ID: opt.id, Index: -1})
		px = nx + 1
	}
}

func (d *DictationPage) statusHeader(s page.Snapshot) (string, string) {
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
		return fmt.Sprintf(" ● REC %02d:%02d ", elapsed/60, elapsed%60), "rose"
	case domain.DictationTranscribing:
		return " ◌ TRANSCRIBING… ", "amber"
	case domain.DictationReady:
		return " ✓ READY TO ROUTE ", "emerald"
	case domain.DictationFailed:
		return " ✗ ERROR ", "rose"
	}
	if d.session.Capability.Available {
		return " ♪ READY ", "emerald"
	}
	return " ♪ MANUAL / SETUP ", "amber"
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
			out, runes = append(out, string(runes[:width])), runes[width:]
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
	for _, r := range runes[:max(0, min(cursor, len(runes)))] {
		if r == '\n' {
			y, x = y+1, 0
		} else if x++; x >= width {
			y, x = y+1, 0
		}
	}
	return x, y
}

package audio

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	partsW    = 32
	partLines = 3
)

type layout struct {
	wide               bool
	x, w               int
	headY, topY, rows  int
	detailY, detailRow int
	footY              int
}

func (p *Page) layout() layout {
	lay := layout{wide: p.w >= 104, footY: p.h - 1, detailRow: 5}
	lay.x, lay.w, lay.headY = 2, p.w-4, 8
	if lay.wide {
		lay.x, lay.w, lay.headY = partsW+5, p.w-partsW-7, 3
	}
	if p.h < 22 {
		lay.detailRow = 3
	}
	lay.topY = lay.headY + 2
	lay.detailY = lay.footY - 1 - lay.detailRow
	lay.rows = max(1, lay.detailY-1-lay.topY)
	return lay
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	if r.W < 42 || r.H < 14 {
		c.Screen.DrawTruncated(r.X+1, r.Y+1, r.W-2, "Audio & Media needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	lay := p.layout()
	end := r.X + 2
	if !c.Tabbed {
		end = c.Screen.DrawText(end, r.Y+1, r.W, "♪ Audio & Media Control Center", pal.Text, pal.Bg, vt.AttrBold) + 3
	}
	note, noteCol := "Now Playing · output & input devices · Phase-1 Dictation", pal.Muted
	switch {
	case p.err != "":
		note, noteCol = "Could not read audio: "+p.err, pal.Rose
	case !p.loaded:
		note = "Reading devices and media…"
	case p.view.Dictation.Available:
		note = fmt.Sprintf("Dictation ready (%s + %s)", p.view.Dictation.Recorder, p.view.Dictation.STTBackend)
		noteCol = pal.Emerald
	}
	c.Screen.DrawTruncated(end, r.Y+1, max(0, r.X+r.W-end-2), note, noteCol, pal.Bg, 0)

	p.drawParts(c, s, lay)
	p.drawSection(c, s, lay)
	p.drawDetail(c, s, lay)
	c.Screen.DrawTruncated(r.X+2, r.Y+lay.footY, r.W-4, p.hints(s), pal.Muted, pal.Bg, 0)
}

func (p *Page) hints(s page.Snapshot) string {
	if p.side == sideParts {
		return "j/k section · l/enter list · d dictate · r refresh"
	}
	switch parts[p.part] {
	case domain.AudioPartMedia:
		return "j/k app · space/p play-pause · n next · N/b prev · s stop · d dictate · h sections · r refresh"
	case domain.AudioPartOutput:
		return "j/k device · enter set active · +/- volume · m mute · d dictate · h sections · r refresh"
	case domain.AudioPartInput:
		return "j/k mic · enter set active · +/- gain · m mute · d dictate with mic · h sections · r refresh"
	case domain.AudioPartBank:
		if _, ok := p.selectedDictation(s); ok {
			return "d new dictation · enter show · i insert focused · P send pane · y copy · e edit · x archive · h sections"
		}
		return "d new dictation · h sections · r refresh"
	}
	return "j/k move · h sections · d dictate · r refresh"
}

func (p *Page) drawParts(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	w, step := partsW, partLines
	if !lay.wide {
		w, step = r.W-4, 1
	}

	type partMeta struct {
		icon, name, badge, sub string
		col                    vt.Color
	}
	playingCount := 0
	for _, m := range p.view.Media {
		if m.State == domain.MediaStatePlaying {
			playingCount++
		}
	}
	mediaBadge := fmt.Sprintf("%d", len(p.view.Media))
	mediaSub := "no active player"
	if playingCount > 0 {
		mediaBadge = fmt.Sprintf("▶ %d", playingCount)
		mediaSub = p.view.Media[0].App + " · " + p.view.Media[0].TrackLabel()
	} else if len(p.view.Media) > 0 {
		mediaSub = p.view.Media[0].App + " (" + p.view.Media[0].State + ")"
	}

	outBadge := "–"
	outSub := "no output device"
	outCol := pal.Cyan
	if p.view.Volume.Known {
		if p.view.Volume.OutputMuted {
			outBadge, outCol = "MUTED", pal.Rose
		} else {
			outBadge = fmt.Sprintf("%d%%", p.view.Volume.OutputVolume)
		}
	}
	if def, ok := p.view.DefaultOutput(); ok {
		outSub = def.Name
	}

	inBadge := "–"
	inSub := "no input device"
	inCol := pal.Violet
	if p.view.Volume.Known {
		if p.view.Volume.InputMuted {
			inBadge, inCol = "MUTED", pal.Rose
		} else {
			inBadge = fmt.Sprintf("%d%%", p.view.Volume.InputVolume)
		}
	}
	if def, ok := p.view.DefaultInput(); ok {
		inSub = def.Name
	}

	bankRecs := p.bankRecords(s)
	bankSub := "press d or g ' anywhere"
	if len(bankRecs) > 0 {
		bankSub = bankRecs[0].Title()
	}

	metas := []partMeta{
		{icon: "▶", name: "Now Playing", badge: mediaBadge, sub: mediaSub, col: pal.Emerald},
		{icon: "◉", name: "Output", badge: outBadge, sub: outSub, col: outCol},
		{icon: "◎", name: "Input (Mic)", badge: inBadge, sub: inSub, col: inCol},
		{icon: "♪", name: "Dictation Bank", badge: fmt.Sprintf("%d", len(bankRecs)), sub: bankSub, col: pal.Amber},
	}

	for i, m := range metas {
		x, y := r.X+2, r.Y+3+i*step
		bg, attr := pal.Bg, vt.Attr(0)
		if i == p.part {
			bg, attr = pal.SurfaceHi, vt.AttrBold
			if p.side == sideParts && c.Live {
				bg = pal.FocusBg
			}
		}
		h := min(step, 2)
		c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: h}, ' ', pal.Text, bg, 0)
		if bg == pal.FocusBg {
			for dy := range h {
				c.Screen.SetCell(x, y+dy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		c.Screen.DrawText(x+2, y, 2, m.icon, m.col, bg, vt.AttrBold)
		c.Screen.DrawText(x+4, y, 16, m.name, pal.Text, bg, attr)
		bx := x + w - len(m.badge) - 1
		if bx > x+18 {
			c.Screen.DrawText(bx, y, len(m.badge), m.badge, m.col, bg, vt.AttrBold)
		}
		if lay.wide && h >= 2 {
			c.Screen.DrawTruncated(x+4, y+1, w-5, m.sub, pal.TextDim, bg, 0)
		} else if !lay.wide {
			c.Screen.DrawTruncated(x+22, y, max(0, bx-x-24), m.sub, pal.TextDim, bg, 0)
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: h}, Scope: "page", Kind: "part", ID: parts[i], Index: i})
	}
}

func (p *Page) drawSection(c page.Canvas, s page.Snapshot, lay layout) {
	switch parts[p.part] {
	case domain.AudioPartMedia:
		p.drawMedia(c, lay)
	case domain.AudioPartOutput:
		p.drawDevices(c, lay, domain.AudioDeviceOutput, p.view.Outputs, p.view.Volume.OutputVolume, p.view.Volume.OutputMuted)
	case domain.AudioPartInput:
		p.drawDevices(c, lay, domain.AudioDeviceInput, p.view.Inputs, p.view.Volume.InputVolume, p.view.Volume.InputMuted)
	case domain.AudioPartBank:
		p.drawBank(c, s, lay)
	}
}

func (p *Page) drawMedia(c page.Canvas, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x, lay.w, r.Y+lay.headY

	// Interactive transport control strip.
	c.Screen.DrawText(x+2, y, 18, "NOW PLAYING / APPS", pal.Cyan, pal.Bg, vt.AttrBold)
	ctrlX := x + 22
	controls := []struct{ id, label string }{
		{domain.MediaOpPrev, "[N prev]"},
		{domain.MediaOpPlayPause, "[space play/pause]"},
		{domain.MediaOpNext, "[n next]"},
		{domain.MediaOpStop, "[s stop]"},
	}
	for _, btn := range controls {
		if ctrlX+len(btn.label)+1 >= x+w {
			break
		}
		end := c.Screen.DrawBadge(ctrlX, y, x+w, btn.label, pal.TextDim, pal.Surface, false)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: ctrlX, Y: y, W: end - ctrlX, H: 1}, Scope: "page", Kind: "media_op", ID: btn.id, Index: -1})
		ctrlX = end + 1
	}

	c.Screen.DrawText(x+2, y+1, 18, "APPLICATION", pal.Muted, pal.Bg, 0)
	c.Screen.DrawText(x+22, y+1, 10, "STATE", pal.Muted, pal.Bg, 0)
	c.Screen.DrawText(x+34, y+1, max(0, w-36), "TRACK / ARTIST", pal.Muted, pal.Bg, 0)

	if len(p.view.Media) == 0 {
		msg := "No active media players detected. Open Music, Spotify, VLC, or QuickTime Player."
		if !p.loaded {
			msg = "Checking media players…"
		}
		c.Screen.DrawTruncated(x+2, r.Y+lay.topY, w-4, msg, pal.Muted, pal.Bg, 0)
		return
	}

	cur, top := p.lists[0].At(len(p.view.Media)), p.lists[0].Top()
	shown := min(lay.rows, len(p.view.Media)-top)
	for i := range shown {
		m := p.view.Media[top+i]
		ly := r.Y + lay.topY + i
		bg, attr := p.rowStyle(top+i == cur, c.Live, pal)
		if top+i == cur {
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, ly, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		icon, stCol := mediaStateBadge(m.State, pal)
		c.Screen.DrawTruncated(x+2, ly, 18, m.App, pal.Text, bg, attr)
		c.Screen.DrawTruncated(x+22, ly, 11, icon+" "+m.State, stCol, bg, attr)
		c.Screen.DrawTruncated(x+34, ly, max(0, w-36), m.TrackLabel(), pal.TextDim, bg, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: ly, W: w, H: 1}, Scope: "page", Kind: "row", ID: m.ID, Index: top + i})
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, shown, len(p.view.Media), pal, pal.Bg)
}

func (p *Page) drawDevices(c page.Canvas, lay layout, kind string, devs []domain.AudioDevice, vol int, muted bool) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x, lay.w, r.Y+lay.headY

	title := "OUTPUT VOLUME"
	barCol := pal.Cyan
	if kind == domain.AudioDeviceInput {
		title = "INPUT GAIN"
		barCol = pal.Violet
	}
	if muted {
		barCol = pal.Rose
	}
	c.Screen.DrawText(x+2, y, 14, title, pal.Cyan, pal.Bg, vt.AttrBold)
	barW := min(24, max(10, w-46))
	drawBar(c.Screen, x+17, y, barW, vol, barCol, pal.Border, pal.Bg)
	volTxt := "–"
	if p.view.Volume.Known {
		volTxt = fmt.Sprintf("%3d%%", vol)
		if muted {
			volTxt += " MUTED"
		}
	}
	vx := x + 17 + barW + 2
	c.Screen.DrawText(vx, y, 12, volTxt, barCol, pal.Bg, vt.AttrBold)

	bx := vx + 13
	for _, btn := range []struct{ id, label string }{{"vol_down", "[-]"}, {"vol_up", "[+]"}, {"toggle_mute", "[m mute]"}} {
		if bx+len(btn.label)+1 >= x+w {
			break
		}
		end := c.Screen.DrawBadge(bx, y, x+w, btn.label, pal.TextDim, pal.Surface, false)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: bx, Y: y, W: end - bx, H: 1}, Scope: "page", Kind: "vol_op", ID: btn.id, Index: -1})
		bx = end + 1
	}

	c.Screen.DrawText(x+2, y+1, 8, "ACTIVE", pal.Muted, pal.Bg, 0)
	c.Screen.DrawText(x+11, y+1, 28, "DEVICE", pal.Muted, pal.Bg, 0)
	c.Screen.DrawText(x+40, y+1, 12, "TRANSPORT", pal.Muted, pal.Bg, 0)
	c.Screen.DrawText(x+53, y+1, max(0, w-55), "FORMAT", pal.Muted, pal.Bg, 0)

	if len(devs) == 0 {
		msg := "No " + kind + " audio devices reported."
		if !p.loaded {
			msg = "Reading audio devices…"
		}
		c.Screen.DrawTruncated(x+2, r.Y+lay.topY, w-4, msg, pal.Muted, pal.Bg, 0)
		return
	}

	li := 1
	if kind == domain.AudioDeviceInput {
		li = 2
	}
	cur, top := p.lists[li].At(len(devs)), p.lists[li].Top()
	shown := min(lay.rows, len(devs)-top)
	for i := range shown {
		d := devs[top+i]
		ly := r.Y + lay.topY + i
		bg, attr := p.rowStyle(top+i == cur, c.Live, pal)
		if top+i == cur {
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, ly, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		mark, markCol := "  ", pal.Muted
		if d.Default {
			mark, markCol = "● LIVE", pal.Emerald
		}
		c.Screen.DrawText(x+2, ly, 8, mark, markCol, bg, attr)
		c.Screen.DrawTruncated(x+11, ly, 28, d.Name, pal.Text, bg, attr)
		c.Screen.DrawTruncated(x+40, ly, 12, cmp.Or(d.Transport, "audio"), pal.TextDim, bg, 0)
		spec := ""
		if d.Channels > 0 {
			spec = fmt.Sprintf("%dch", d.Channels)
		}
		if d.SampleRate > 0 {
			if spec != "" {
				spec += " · "
			}
			spec += fmt.Sprintf("%.1fkHz", float64(d.SampleRate)/1000)
		}
		if d.Manufacturer != "" {
			if spec != "" {
				spec += " · "
			}
			spec += d.Manufacturer
		}
		c.Screen.DrawTruncated(x+53, ly, max(0, w-55), spec, pal.TextDim, bg, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: ly, W: w, H: 1}, Scope: "page", Kind: "row", ID: d.ID, Index: top + i})
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, shown, len(devs), pal, pal.Bg)
}

func (p *Page) drawBank(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x, lay.w, r.Y+lay.headY

	recs := p.bankRecords(s)
	c.Screen.DrawText(x+2, y, 28, fmt.Sprintf("DICTATION HISTORY BANK (%d)", len(recs)), pal.Cyan, pal.Bg, vt.AttrBold)
	capTxt, capCol := "Setup needed — press d for details", pal.Amber
	if p.view.Dictation.Available {
		capTxt = fmt.Sprintf("Ready: %s + %s (%s)", p.view.Dictation.Recorder, p.view.Dictation.STTBackend, cmp.Or(p.view.Dictation.Model, "default"))
		capCol = pal.Emerald
	}
	c.Screen.DrawTruncated(x+32, y, max(0, w-34), capTxt, capCol, pal.Bg, 0)

	c.Screen.DrawText(x+4, y+1, max(10, w-36), "TRANSCRIPT", pal.Muted, pal.Bg, 0)
	if w >= 56 {
		c.Screen.DrawText(x+w-30, y+1, 10, "ROUTE", pal.Muted, pal.Bg, 0)
		c.Screen.DrawText(x+w-19, y+1, 11, "BACKEND", pal.Muted, pal.Bg, 0)
		c.Screen.DrawText(x+w-7, y+1, 6, "AGE", pal.Muted, pal.Bg, 0)
	}

	if len(recs) == 0 {
		c.Screen.DrawTruncated(x+4, r.Y+lay.topY, w-6, "No saved dictations yet. Press d (or g ' anywhere in Bright) to dictate and save or route text.", pal.Muted, pal.Bg, 0)
		return
	}

	cur, top := p.lists[3].At(len(recs)), p.lists[3].Top()
	shown := min(lay.rows, len(recs)-top)
	for i := range shown {
		rec := recs[top+i]
		ly := r.Y + lay.topY + i
		bg, attr := p.rowStyle(top+i == cur, c.Live, pal)
		if top+i == cur {
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, ly, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		gx := c.Screen.DrawStarGutter(x+2, ly, s != nil && s.Starred(rec), bg, pal)
		titleW := max(10, w-6)
		if w >= 56 {
			titleW = max(10, w-36)
		}
		c.Screen.DrawTruncated(gx, ly, titleW, rec.Title(), pal.Text, bg, attr)
		if w >= 56 {
			route := cmp.Or(rec.StringProp("route"), domain.DictationRouteBank)
			rCol := pal.Amber
			switch route {
			case domain.DictationRouteFocused:
				rCol = pal.Cyan
			case domain.DictationRoutePane:
				rCol = pal.Violet
			}
			c.Screen.DrawTruncated(x+w-30, ly, 10, route, rCol, bg, 0)
			c.Screen.DrawTruncated(x+w-19, ly, 11, cmp.Or(rec.StringProp("backend"), "manual"), pal.TextDim, bg, 0)
			age := ""
			if s != nil {
				age = domain.AgeSince(rec.CreatedAt, s.Now())
			}
			c.Screen.DrawTruncated(x+w-7, ly, 6, age, pal.Muted, bg, 0)
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: ly, W: w, H: 1}, Scope: "page", Kind: "row", ID: rec.ID, Index: top + i})
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, shown, len(recs), pal, pal.Bg)
}

func (p *Page) drawDetail(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x+2, lay.w-2, r.Y+lay.detailY
	c.Screen.DrawHLine(r.X+lay.x, y-1, lay.w, pal.Border, pal.Bg)
	bottom := y + lay.detailRow
	put := func(text string, fg vt.Color, attr vt.Attr) {
		if text != "" && y < bottom {
			c.Screen.DrawTruncated(x, y, w, text, fg, pal.Bg, attr)
			y++
		}
	}

	switch parts[p.part] {
	case domain.AudioPartMedia:
		if m, ok := p.selectedMedia(); ok {
			put(fmt.Sprintf("%s · %s", m.App, m.TrackLabel()), pal.Text, vt.AttrBold)
			meta := fmt.Sprintf("State: %s · Source: %s", m.State, cmp.Or(m.Source, "system"))
			if m.Album != "" {
				meta += " · Album: " + m.Album
			}
			if m.DurationSec > 0 {
				meta += fmt.Sprintf(" · %s / %s", formatClock(m.PositionSec), formatClock(m.DurationSec))
			}
			put(meta, pal.TextDim, 0)
			if !m.Controllable {
				put("Tip: install `media-control` (`brew install media-control`) for full browser & app playback control.", pal.Amber, 0)
			}
		}
	case domain.AudioPartOutput:
		if d, ok := p.selectedOutput(); ok {
			status := "Available output device — press enter to switch"
			if d.Default {
				status = "Active system output device"
			}
			put(d.Name+" · "+status, pal.Text, vt.AttrBold)
			put(fmt.Sprintf("Transport: %s · Channels: %d · Sample rate: %d Hz · Manufacturer: %s",
				cmp.Or(d.Transport, "audio"), d.Channels, d.SampleRate, cmp.Or(d.Manufacturer, "-")), pal.TextDim, 0)
		}
	case domain.AudioPartInput:
		if d, ok := p.selectedInput(); ok {
			status := "Available input microphone — press enter to switch or d to dictate"
			if d.Default {
				status = "Active system input microphone — press d to dictate"
			}
			put(d.Name+" · "+status, pal.Text, vt.AttrBold)
			put(fmt.Sprintf("Transport: %s · Channels: %d · Sample rate: %d Hz · Manufacturer: %s",
				cmp.Or(d.Transport, "audio"), d.Channels, d.SampleRate, cmp.Or(d.Manufacturer, "-")), pal.TextDim, 0)
		}
	case domain.AudioPartBank:
		if rec, ok := p.selectedDictation(s); ok {
			put(rec.Title(), pal.Text, vt.AttrBold)
			meta := fmt.Sprintf("Route: %s · Device: %s · Backend: %s",
				cmp.Or(rec.StringProp("route"), "bank"),
				cmp.Or(rec.StringProp("device"), "default"),
				cmp.Or(rec.StringProp("backend"), "manual"))
			if dur := rec.IntProp("durationSec"); dur > 0 {
				meta += fmt.Sprintf(" · %ds", dur)
			}
			if tgt := rec.StringProp("targetLabel"); tgt != "" {
				meta += " · Routed to: " + tgt
			}
			put(meta, pal.TextDim, 0)
			if body := strings.Join(strings.Fields(rec.StringProp("transcript")), " "); body != "" {
				put(body, pal.Text, 0)
			}
		} else if !p.view.Dictation.Available && p.view.Dictation.SetupHint != "" {
			put("Dictation setup: "+p.view.Dictation.SetupHint, pal.Amber, 0)
		}
	}

	if len(p.view.Problems) > 0 && y < bottom {
		put("Note: "+strings.Join(p.view.Problems, " · "), pal.Amber, 0)
	}
}

func (p *Page) rowStyle(selected, live bool, pal render.Palette) (vt.Color, vt.Attr) {
	if !selected {
		return pal.Bg, 0
	}
	if p.side == sideRows && live {
		return pal.FocusBg, vt.AttrBold
	}
	return pal.SurfaceHi, vt.AttrBold
}

func mediaStateBadge(state string, pal render.Palette) (string, vt.Color) {
	switch state {
	case domain.MediaStatePlaying:
		return "▶", pal.Emerald
	case domain.MediaStatePaused:
		return "⏸", pal.Amber
	case domain.MediaStateStopped:
		return "■", pal.Muted
	default:
		return "○", pal.TextDim
	}
}

func drawBar(scr *render.Screen, x, y, w, pct int, fg, empty, bg vt.Color) {
	full := int(math.Round(max(0, min(100, float64(pct))) / 100 * float64(w)))
	for i := range w {
		r, col := '█', fg
		if i >= full {
			r, col = '░', empty
		}
		scr.SetCell(x+i, y, vt.Cell{Rune: r, FG: col, BG: bg, Width: 1})
	}
}

func formatClock(sec float64) string {
	s := max(0, int(math.Round(sec)))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

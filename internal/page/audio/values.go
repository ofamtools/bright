package audio

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/value"
)

func (p *Page) read(s page.Snapshot) declarative.Reading {
	p.recs = p.bankRecords(s)
	return declarative.Reading{Lines: p.lines(s), Values: func() []value.Field { return p.values(s) }}
}

func (p *Page) lines(s page.Snapshot) []declarative.Line {
	switch parts[p.part] {
	case domain.AudioPartMedia:
		out := make([]declarative.Line, len(p.view.Media))
		for i, m := range p.view.Media {
			icon, tone := mediaStateTone(m.State)
			out[i] = declarative.Line{Key: m.ID, Values: func() []value.Field {
				return []value.Field{declarative.Text("app", m.App), declarative.Toned("state", icon+" "+m.State, tone), declarative.Text("track", m.TrackLabel())}
			}}
		}
		return out
	case domain.AudioPartOutput:
		return deviceLines(p.view.Outputs)
	case domain.AudioPartInput:
		return deviceLines(p.view.Inputs)
	case domain.AudioPartBank:
		out := make([]declarative.Line, len(p.recs))
		for i, rec := range p.recs {
			out[i] = declarative.Line{Key: rec.ID, Record: rec, Values: func() []value.Field {
				route := cmp.Or(rec.StringProp("route"), domain.DictationRouteBank)
				rTone := map[string]string{domain.DictationRouteFocused: "cyan", domain.DictationRoutePane: "violet"}[route]
				age := ""
				if s != nil {
					age = domain.AgeSince(rec.CreatedAt, s.Now())
				}
				return []value.Field{
					declarative.Flag("isBank", true), declarative.Flag("starred", s != nil && s.Starred(rec)),
					declarative.Text("title", rec.Title()), declarative.Toned("route", route, cmp.Or(rTone, "amber")),
					declarative.Text("backend", cmp.Or(rec.StringProp("backend"), "manual")), declarative.Text("age", age),
				}
			}}
		}
		return out
	}
	return nil
}

func deviceLines(devs []domain.AudioDevice) []declarative.Line {
	out := make([]declarative.Line, len(devs))
	for i, d := range devs {
		mark, tone := "  ", "muted"
		if d.Default {
			mark, tone = "● LIVE", "emerald"
		}
		spec := deviceSpec(d)
		out[i] = declarative.Line{Key: d.ID, Values: func() []value.Field {
			return []value.Field{declarative.Toned("mark", mark, tone), declarative.Text("name", d.Name), declarative.Text("transport", cmp.Or(d.Transport, "audio")), declarative.Text("spec", spec)}
		}}
	}
	return out
}

func deviceSpec(d domain.AudioDevice) string {
	var bits []string
	if d.Channels > 0 {
		bits = append(bits, fmt.Sprintf("%dch", d.Channels))
	}
	if d.SampleRate > 0 {
		bits = append(bits, fmt.Sprintf("%.1fkHz", float64(d.SampleRate)/1000))
	}
	if d.Manufacturer != "" {
		bits = append(bits, d.Manufacturer)
	}
	return strings.Join(bits, " · ")
}

func (p *Page) values(s page.Snapshot) []value.Field {
	w, _ := p.host.Size()
	layW := w - 4
	if w >= 104 {
		layW = w - 39
	}
	part := parts[p.part]
	note, noteTone := "Now Playing · output & input devices · Phase-1 Dictation", "muted"
	switch {
	case p.err != "":
		note, noteTone = "Could not read audio: "+p.err, "rose"
	case !p.loaded:
		note = "Reading devices and media…"
	case p.view.Dictation.Available:
		note, noteTone = fmt.Sprintf("Dictation ready (%s + %s)", p.view.Dictation.Recorder, p.view.Dictation.STTBackend), "emerald"
	}
	capTxt, capTone := "Setup needed — press d for details", "amber"
	if p.view.Dictation.Available {
		capTxt, capTone = fmt.Sprintf("Ready: %s + %s (%s)", p.view.Dictation.Recorder, p.view.Dictation.STTBackend, cmp.Or(p.view.Dictation.Model, "default")), "emerald"
	}
	out := []value.Field{
		declarative.Flag("tabbed", p.tabbed), declarative.Toned("note", note, noteTone),
		declarative.Text("side", p.side), declarative.Text("part", part),
		declarative.Flag("isDevice", part == domain.AudioPartOutput || part == domain.AudioPartInput),
		declarative.Flag("bankWide", layW >= 56), declarative.Text("emptyMsg", p.emptyMsg()), declarative.Text("hints", p.hints(s)),
		declarative.Text("bankHead", fmt.Sprintf("DICTATION HISTORY BANK (%d)", len(p.recs))), declarative.Toned("bankCap", capTxt, capTone),
	}
	out = append(out, p.partFields()...)
	out = append(out, buttonFlags("mBtn", 22, layW, "[N prev]", "[space play/pause]", "[n next]", "[s stop]")...)
	out = append(out, p.deviceHeaderFields(part, layW)...)
	return append(out, p.detailFields()...)
}

func (p *Page) partFields() []value.Field {
	playing := 0
	for _, m := range p.view.Media {
		if m.State == domain.MediaStatePlaying {
			playing++
		}
	}
	mediaBadge, mediaSub := fmt.Sprintf("%d", len(p.view.Media)), "no active player"
	if playing > 0 {
		mediaBadge, mediaSub = fmt.Sprintf("▶ %d", playing), p.view.Media[0].App+" · "+p.view.Media[0].TrackLabel()
	} else if len(p.view.Media) > 0 {
		mediaSub = p.view.Media[0].App + " (" + p.view.Media[0].State + ")"
	}
	volBadge := func(vol int, muted bool, tone string) (string, string) {
		if !p.view.Volume.Known {
			return "–", tone
		}
		if muted {
			return "MUTED", "rose"
		}
		return fmt.Sprintf("%d%%", vol), tone
	}
	outBadge, outTone := volBadge(p.view.Volume.OutputVolume, p.view.Volume.OutputMuted, "cyan")
	inBadge, inTone := volBadge(p.view.Volume.InputVolume, p.view.Volume.InputMuted, "violet")
	outSub, inSub, bankSub := "no output device", "no input device", "press d or g ' anywhere"
	if d, ok := p.view.DefaultOutput(); ok {
		outSub = d.Name
	}
	if d, ok := p.view.DefaultInput(); ok {
		inSub = d.Name
	}
	if len(p.recs) > 0 {
		bankSub = p.recs[0].Title()
	}
	metas := []struct{ icon, name, badge, sub, tone string }{
		{"▶", "Now Playing", mediaBadge, mediaSub, "emerald"},
		{"◉", "Output", outBadge, outSub, outTone},
		{"◎", "Input (Mic)", inBadge, inSub, inTone},
		{"♪", "Dictation Bank", fmt.Sprintf("%d", len(p.recs)), bankSub, "amber"},
	}
	var out []value.Field
	for i, m := range metas {
		pre := fmt.Sprintf("p%d", i)
		badge := m.badge
		if extra := len(badge) - runewidth.StringWidth(badge); extra > 0 {
			badge += strings.Repeat(" ", extra)
		}
		out = append(out, declarative.Flag(pre+"sel", i == p.part), declarative.Toned(pre+"icon", m.icon, m.tone),
			declarative.Text(pre+"name", m.name), declarative.Toned(pre+"badge", badge, m.tone), declarative.Text(pre+"sub", m.sub))
	}
	return out
}

func buttonFlags(prefix string, startX, layW int, labels ...string) []value.Field {
	x, out := startX, make([]value.Field, len(labels))
	for i, label := range labels {
		fit := x+len(label)+1 < layW && x+len(label)+2 <= layW
		out[i] = declarative.Flag(fmt.Sprintf("%s%d", prefix, i), fit)
		if !fit {
			x = layW
			continue
		}
		x += len(label) + 3
	}
	return out
}

func (p *Page) deviceHeaderFields(part string, layW int) []value.Field {
	title, barTone, vol, muted := "OUTPUT VOLUME", "cyan", p.view.Volume.OutputVolume, p.view.Volume.OutputMuted
	if part == domain.AudioPartInput {
		title, barTone, vol, muted = "INPUT GAIN", "violet", p.view.Volume.InputVolume, p.view.Volume.InputMuted
	}
	if muted {
		barTone = "rose"
	}
	barW := min(24, max(10, layW-46))
	full := int(math.Round(max(0, min(100, float64(vol))) / 100 * float64(barW)))
	volTxt := "–"
	if p.view.Volume.Known {
		volTxt = fmt.Sprintf("%3d%%", vol)
		if muted {
			volTxt += " MUTED"
		}
	}
	return append([]value.Field{
		declarative.Text("devTitle", title),
		declarative.Words("volBar", declarative.Word{Text: strings.Repeat("█", full), Tone: barTone, Cut: true}, declarative.Word{Text: strings.Repeat("░", barW-full), Tone: "border", Cut: true}),
		declarative.Toned("volTxt", volTxt, barTone),
	}, buttonFlags("vBtn", 17+barW+15, layW, "[-]", "[+]", "[m mute]")...)
}

func (p *Page) detailFields() []value.Field {
	type line struct {
		text, tone string
		bold       bool
	}
	var lines []line
	add := func(text, tone string, bold bool) {
		if text != "" {
			lines = append(lines, line{text, tone, bold})
		}
	}
	devDetail := func(d domain.AudioDevice, activeMsg, availMsg string) {
		st := availMsg
		if d.Default {
			st = activeMsg
		}
		add(d.Name+" · "+st, "text", true)
		add(fmt.Sprintf("Transport: %s · Channels: %d · Sample rate: %d Hz · Manufacturer: %s",
			cmp.Or(d.Transport, "audio"), d.Channels, d.SampleRate, cmp.Or(d.Manufacturer, "-")), "dim", false)
	}
	switch parts[p.part] {
	case domain.AudioPartMedia:
		if m, ok := p.selectedMedia(); ok {
			add(fmt.Sprintf("%s · %s", m.App, m.TrackLabel()), "text", true)
			meta := fmt.Sprintf("State: %s · Source: %s", m.State, cmp.Or(m.Source, "system"))
			if m.Album != "" {
				meta += " · Album: " + m.Album
			}
			if m.DurationSec > 0 {
				meta += fmt.Sprintf(" · %s / %s", formatClock(m.PositionSec), formatClock(m.DurationSec))
			}
			add(meta, "dim", false)
			if !m.Controllable {
				add("Tip: install `media-control` (`brew install media-control`) for full browser & app playback control.", "amber", false)
			}
		}
	case domain.AudioPartOutput:
		if d, ok := p.selectedOutput(); ok {
			devDetail(d, "Active system output device", "Available output device — press enter to switch")
		}
	case domain.AudioPartInput:
		if d, ok := p.selectedInput(); ok {
			devDetail(d, "Active system input microphone — press d to dictate", "Available input microphone — press enter to switch or d to dictate")
		}
	case domain.AudioPartBank:
		if rec, ok := p.selectedDictation(); ok {
			add(rec.Title(), "text", true)
			meta := fmt.Sprintf("Route: %s · Device: %s · Backend: %s", cmp.Or(rec.StringProp("route"), "bank"), cmp.Or(rec.StringProp("device"), "default"), cmp.Or(rec.StringProp("backend"), "manual"))
			if dur := rec.IntProp("durationSec"); dur > 0 {
				meta += fmt.Sprintf(" · %ds", dur)
			}
			if tgt := rec.StringProp("targetLabel"); tgt != "" {
				meta += " · Routed to: " + tgt
			}
			add(meta, "dim", false)
			add(strings.Join(strings.Fields(rec.StringProp("transcript")), " "), "text", false)
		} else if !p.view.Dictation.Available && p.view.Dictation.SetupHint != "" {
			add("Dictation setup: "+p.view.Dictation.SetupHint, "amber", false)
		}
	}
	if len(p.view.Problems) > 0 {
		add("Note: "+strings.Join(p.view.Problems, " · "), "amber", false)
	}
	var out []value.Field
	for i := range min(4, len(lines)) {
		out = append(out, declarative.Toned(fmt.Sprintf("d%d", i), lines[i].text, lines[i].tone))
		if i == 0 {
			out = append(out, declarative.Flag("d0bold", lines[0].bold))
		}
	}
	return out
}

func (p *Page) emptyMsg() string {
	switch parts[p.part] {
	case domain.AudioPartMedia:
		if !p.loaded {
			return "Checking media players…"
		}
		return "No active media players detected. Open Music, Spotify, VLC, or QuickTime Player."
	case domain.AudioPartOutput, domain.AudioPartInput:
		if !p.loaded {
			return "Reading audio devices…"
		}
		return "No " + parts[p.part] + " audio devices reported."
	case domain.AudioPartBank:
		return "No saved dictations yet. Press d (or g ' anywhere in Mabuchii) to dictate and save or route text."
	}
	return ""
}

func (p *Page) hints(s page.Snapshot) string {
	ak := func(cmd, fb string) string { return page.CommandKey(s, "audio", cmd, 0, fb) }
	jKey, kKey := page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")
	inKey, outKey := ak("in", "l"), ak("out", "h")
	dictKey, refKey := ak("dictate", "d"), ak("refresh", "r")
	if p.side == sideParts {
		return page.JoinHints(
			page.Hint("section", jKey, kKey),
			page.Hint("list", inKey, "enter"),
			page.Hint("dictate", dictKey),
			page.Hint("refresh", refKey),
		)
	}
	switch parts[p.part] {
	case domain.AudioPartMedia:
		playKey, playAlt := ak("play_pause", "p"), page.OtherCommandKey(s, "audio", "play_pause", 0, "space")
		if playAlt == playKey {
			playAlt = ""
		}
		return page.JoinHints(
			page.Hint("app", jKey, kKey),
			page.Hint("play-pause", playAlt, playKey),
			page.Hint("next", ak("media_next", "n")),
			page.Hint("prev", ak("media_prev", "N"), "b"),
			page.Hint("stop", ak("media_stop", "s")),
			page.Hint("dictate", dictKey),
			page.Hint("sections", outKey),
			page.Hint("refresh", refKey),
		)
	case domain.AudioPartOutput:
		return page.JoinHints(
			page.Hint("device", jKey, kKey),
			page.Hint("set active", ak("activate_device", "enter")),
			page.Hint("volume", ak("vol_up", "+"), ak("vol_down", "-")),
			page.Hint("mute", ak("toggle_mute", "m")),
			page.Hint("dictate", dictKey),
			page.Hint("sections", outKey),
			page.Hint("refresh", refKey),
		)
	case domain.AudioPartInput:
		return page.JoinHints(
			page.Hint("mic", jKey, kKey),
			page.Hint("set active", ak("activate_device", "enter")),
			page.Hint("gain", ak("vol_up", "+"), ak("vol_down", "-")),
			page.Hint("mute", ak("toggle_mute", "m")),
			page.Hint("dictate with mic", dictKey),
			page.Hint("sections", outKey),
			page.Hint("refresh", refKey),
		)
	case domain.AudioPartBank:
		if _, ok := p.selectedDictation(); ok {
			return page.JoinHints(
				page.Hint("new dictation", dictKey),
				page.Hint("show", ak("open_dictation", "enter")),
				page.Hint("insert focused", ak("route_focused", "i")),
				page.Hint("send pane", ak("route_pane", "P")),
				page.Hint("copy", ak("copy_dictation", "y")),
				page.Hint("edit", ak("edit_dictation", "e")),
				page.Hint("archive", ak("archive_dictation", "x")),
				page.Hint("sections", outKey),
			)
		}
		return page.JoinHints(
			page.Hint("new dictation", dictKey),
			page.Hint("sections", outKey),
			page.Hint("refresh", refKey),
		)
	}
	return page.JoinHints(
		page.Hint("move", jKey, kKey),
		page.Hint("sections", outKey),
		page.Hint("dictate", dictKey),
		page.Hint("refresh", refKey),
	)
}

func mediaStateTone(state string) (string, string) {
	switch state {
	case domain.MediaStatePlaying:
		return "▶", "emerald"
	case domain.MediaStatePaused:
		return "⏸", "amber"
	case domain.MediaStateStopped:
		return "■", "muted"
	default:
		return "○", "dim"
	}
}

func formatClock(sec float64) string {
	s := max(0, int(math.Round(sec)))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

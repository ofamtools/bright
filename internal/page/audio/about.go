package audio

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func (p *Page) aboutPart(s page.Snapshot) *page.About {
	switch parts[p.part] {
	case domain.AudioPartMedia:
		playing := 0
		for _, m := range p.view.Media {
			if m.State == domain.MediaStatePlaying {
				playing++
			}
		}
		line, tone := "No active media players", "muted"
		if !p.loaded {
			line = "Checking media players…"
		} else if playing > 0 {
			line, tone = fmt.Sprintf("%d playing", playing), "emerald"
		} else if len(p.view.Media) > 0 {
			line, tone = fmt.Sprintf("%d player(s) idle", len(p.view.Media)), "amber"
		}
		a := &page.About{Title: "Now Playing", Line: line, Color: tone}
		a.Facts = append(a.Facts, [2]string{"Players", strconv.Itoa(len(p.view.Media))})
		if len(p.view.Media) > 0 {
			a.Facts = append(a.Facts, [2]string{"Top", p.view.Media[0].App + " · " + p.view.Media[0].TrackLabel()})
		}
		p.addSectionKeys(a, s)
		return a

	case domain.AudioPartOutput:
		line, tone := "No output device", "muted"
		if d, ok := p.view.DefaultOutput(); ok {
			line, tone = d.Name, "cyan"
		} else if !p.loaded {
			line = "Reading audio devices…"
		}
		a := &page.About{Title: "Output Devices", Line: line, Color: tone}
		a.Facts = append(a.Facts, [2]string{"Devices", strconv.Itoa(len(p.view.Outputs))})
		a.Facts = append(a.Facts, [2]string{"Volume", volumeSummary(p.view.Volume.Known, p.view.Volume.OutputVolume, p.view.Volume.OutputMuted)})
		p.addSectionKeys(a, s)
		return a

	case domain.AudioPartInput:
		line, tone := "No input device", "muted"
		if d, ok := p.view.DefaultInput(); ok {
			line, tone = d.Name, "violet"
		} else if !p.loaded {
			line = "Reading audio devices…"
		}
		a := &page.About{Title: "Input (Mic)", Line: line, Color: tone}
		a.Facts = append(a.Facts, [2]string{"Devices", strconv.Itoa(len(p.view.Inputs))})
		a.Facts = append(a.Facts, [2]string{"Gain", volumeSummary(p.view.Volume.Known, p.view.Volume.InputVolume, p.view.Volume.InputMuted)})
		p.appendDictationFacts(a)
		p.addSectionKeys(a, s)
		return a

	default:
		line, tone := fmt.Sprintf("%d saved dictations", len(p.recs)), "amber"
		if len(p.recs) == 0 {
			line, tone = "No saved dictations yet", "muted"
		}
		a := &page.About{Title: "Dictation Bank", Line: line, Color: tone}
		p.appendDictationFacts(a)
		p.addSectionKeys(a, s)
		return a
	}
}

func (p *Page) aboutMedia(s page.Snapshot) *page.About {
	m, ok := p.selectedMedia()
	if !ok {
		line, tone := "No active media players", "muted"
		if p.err != "" {
			line, tone = p.err, "rose"
		} else if !p.loaded {
			line = "Checking media players…"
		}
		a := &page.About{Title: "Now Playing", Line: line, Color: tone}
		if p.view.Platform != "" {
			a.Facts = append(a.Facts, [2]string{"Platform", p.view.Platform})
		}
		addAudioKey(a, s, "dictate", "d", "dictate")
		addAudioKey(a, s, "refresh", "r", "refresh")
		addAudioKey(a, s, "out", "h", "sections")
		return a
	}
	_, tone := mediaStateTone(m.State)
	line := m.State
	if tr := m.TrackLabel(); tr != "" {
		line += " · " + tr
	}
	a := &page.About{Title: cmp.Or(m.App, m.ID), Line: line, Color: tone}
	fact := func(name, val string) {
		if val != "" {
			a.Facts = append(a.Facts, [2]string{name, val})
		}
	}
	fact("Title", m.Title)
	fact("Artist", m.Artist)
	fact("Album", m.Album)
	if m.DurationSec > 0 {
		fact("Progress", fmt.Sprintf("%s / %s", formatClock(m.PositionSec), formatClock(m.DurationSec)))
	}
	fact("Source", cmp.Or(m.Source, "system"))
	if m.Controllable {
		fact("Control", "playback supported")
	} else {
		fact("Control", "read-only (install media-control for full control)")
	}
	addAudioKey(a, s, "play_pause", "space", "play or pause")
	addAudioKey(a, s, "media_next", "n", "next track")
	addAudioKey(a, s, "media_prev", "N", "previous track")
	addAudioKey(a, s, "media_stop", "s", "stop")
	addAudioKey(a, s, "dictate", "d", "dictate")
	addAudioKey(a, s, "out", "h", "sections")
	return a
}

func (p *Page) aboutDevice(output bool, s page.Snapshot) *page.About {
	var d domain.AudioDevice
	var ok bool
	if output {
		d, ok = p.selectedOutput()
	} else {
		d, ok = p.selectedInput()
	}
	kindLabel := "Input (Mic)"
	volLabel := "Gain"
	volVal := volumeSummary(p.view.Volume.Known, p.view.Volume.InputVolume, p.view.Volume.InputMuted)
	availTone := "violet"
	if output {
		kindLabel, volLabel = "Output Devices", "Volume"
		volVal = volumeSummary(p.view.Volume.Known, p.view.Volume.OutputVolume, p.view.Volume.OutputMuted)
		availTone = "cyan"
	}
	if !ok {
		line, tone := "No devices reported", "muted"
		if p.err != "" {
			line, tone = p.err, "rose"
		} else if !p.loaded {
			line = "Reading audio devices…"
		}
		a := &page.About{Title: kindLabel, Line: line, Color: tone}
		a.Facts = append(a.Facts, [2]string{volLabel, volVal})
		if !output {
			p.appendDictationFacts(a)
		}
		addAudioKey(a, s, "dictate", "d", "dictate")
		addAudioKey(a, s, "refresh", "r", "refresh")
		addAudioKey(a, s, "out", "h", "sections")
		return a
	}
	line, tone := "Available device", availTone
	if d.Default {
		line, tone = "Active system device", "emerald"
	}
	a := &page.About{Title: cmp.Or(d.Name, d.ID), Line: line, Color: tone}
	fact := func(name, val string) {
		if val != "" {
			a.Facts = append(a.Facts, [2]string{name, val})
		}
	}
	fact("Kind", cmp.Or(d.Kind, kindLabel))
	fact(volLabel, volVal)
	fact("Transport", cmp.Or(d.Transport, "audio"))
	if d.Channels > 0 {
		fact("Channels", strconv.Itoa(d.Channels))
	}
	if d.SampleRate > 0 {
		fact("Sample", fmt.Sprintf("%d Hz", d.SampleRate))
	}
	fact("Maker", d.Manufacturer)
	if !output {
		p.appendDictationFacts(a)
	}
	if !d.Default {
		addAudioKey(a, s, "activate_device", "enter", "set active")
	}
	addAudioKey(a, s, "vol_up", "+", "volume up")
	addAudioKey(a, s, "vol_down", "-", "volume down")
	addAudioKey(a, s, "toggle_mute", "m", "mute or unmute")
	addAudioKey(a, s, "dictate", "d", "dictate")
	addAudioKey(a, s, "out", "h", "sections")
	return a
}

func (p *Page) aboutBankEmpty(s page.Snapshot) *page.About {
	line, tone := "No saved dictations yet", "muted"
	if s != nil && strings.TrimSpace(s.Search()) != "" {
		line = "No dictations match filter"
	} else if p.view.Dictation.Available {
		line, tone = "Ready to dictate", "emerald"
	}
	a := &page.About{Title: "Dictation Bank", Line: line, Color: tone}
	p.appendDictationFacts(a)
	addAudioKey(a, s, "dictate", "d", "new dictation")
	addAudioKey(a, s, "refresh", "r", "refresh")
	addAudioKey(a, s, "out", "h", "sections")
	return a
}

func (p *Page) appendDictationFacts(a *page.About) {
	cap := p.view.Dictation
	if cap.Available {
		a.Facts = append(a.Facts, [2]string{"Recorder", cmp.Or(cap.Recorder, "ready")})
		a.Facts = append(a.Facts, [2]string{"STT", cmp.Or(cap.STTBackend, "default")})
		if cap.Model != "" {
			a.Facts = append(a.Facts, [2]string{"Model", cap.Model})
		}
		return
	}
	if cap.SetupHint != "" {
		a.Facts = append(a.Facts, [2]string{"Setup", cap.SetupHint})
	}
}

func (p *Page) addSectionKeys(a *page.About, s page.Snapshot) {
	addAudioKey(a, s, "in", "l", "open list")
	addAudioKey(a, s, "dictate", "d", "dictate")
	addAudioKey(a, s, "refresh", "r", "refresh")
}

func volumeSummary(known bool, vol int, muted bool) string {
	if !known {
		return "unknown"
	}
	if muted {
		return fmt.Sprintf("%d%% (muted)", vol)
	}
	return fmt.Sprintf("%d%%", vol)
}

func addAudioKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "audio", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}

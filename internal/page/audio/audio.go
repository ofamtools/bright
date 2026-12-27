// Package audio implements the Audio & Media Control Center page and the Phase-1
// Dictation dialog hosted on Bright's reusable modal container.
package audio

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

const (
	sideParts = "parts"
	sideRows  = "rows"
)

var parts = []string{
	domain.AudioPartMedia,
	domain.AudioPartOutput,
	domain.AudioPartInput,
	domain.AudioPartBank,
}

// Page is the Audio & Media Control Center page:
//   - Now Playing / Media apps with playback controls
//   - Output devices with switching, volume, and mute
//   - Input devices (microphones) with switching, volume/gain, and mute
//   - Dictation History Bank of persisted dictation records
type Page struct {
	view   domain.AudioView
	loaded bool
	err    string

	side  string
	part  int
	lists [4]list.List
	at    [4]string
	w, h  int
}

// Spec registers the Audio & Media Control Center page with the shell.
func Spec() page.Spec {
	key := func(name, command, when string) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, Intent: page.Command{Name: command}}
	}
	const (
		inParts  = "side == parts"
		inRows   = "side == rows"
		onMedia  = "part == media"
		onOutput = "part == output"
		onInput  = "part == input"
		onBank   = "part == bank"
	)
	return page.Spec{
		New:       func() page.Page { return &Page{side: sideRows} },
		KeysFirst: true,
		Keys: []page.Key{
			key("l", "in", ""), key("right", "in", ""),
			key("h", "out", ""), key("left", "out", ""),
			key("tab", "side", ""), key("backtab", "side", ""),
			key("enter", "in", inParts),
			key("esc", "parts", inRows),

			// Media controls
			key("space", "play_pause", onMedia),
			key("p", "play_pause", onMedia),
			key("enter", "play_pause", inRows+" && "+onMedia),
			key("n", "media_next", onMedia),
			key("N", "media_prev", onMedia),
			key("b", "media_prev", onMedia),
			key("s", "media_stop", onMedia),

			// Output & Input device/volume/mute controls
			key("enter", "activate_device", inRows+" && "+onOutput),
			key("enter", "activate_device", inRows+" && "+onInput),
			key("+", "vol_up", onOutput), key("=", "vol_up", onOutput),
			key("-", "vol_down", onOutput), key("_", "vol_down", onOutput),
			key("m", "toggle_mute", onOutput),
			key("+", "vol_up", onInput), key("=", "vol_up", onInput),
			key("-", "vol_down", onInput), key("_", "vol_down", onInput),
			key("m", "toggle_mute", onInput),

			// Dictation invoke (available from any section on the Audio page)
			key("d", "dictate", ""),

			// Dictation History Bank controls
			key("enter", "open_dictation", inRows+" && "+onBank),
			key("i", "route_focused", inRows+" && "+onBank),
			key("P", "route_pane", inRows+" && "+onBank),
			key("y", "copy_dictation", inRows+" && "+onBank),
			key("e", "edit_dictation", inRows+" && "+onBank),
			key("x", "archive_dictation", inRows+" && "+onBank),

			// Refresh
			key("r", "refresh", ""),
		},
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	part := parts[p.part]
	extra := map[string]string{
		"side":   p.side,
		"part":   part,
		"loaded": boolStr(p.loaded),
	}
	f := page.Facts{
		Extra: extra,
		Badge: page.Badge{Text: "♪ Audio", Color: "emerald"},
	}
	if p.side == sideParts {
		f.Cursor = page.Cursor{At: p.part, Size: len(parts), RowHeight: 1, Chrome: 2, InHistory: true}
		return f
	}
	n := p.rowCount(s)
	lay := p.layout()
	cur := p.lists[p.part].At(n)
	top, bottom := p.lists[p.part].ViewRange(n)
	f.Cursor = page.Cursor{
		At: cur, Size: n, RowHeight: 1, Chrome: max(0, p.h-lay.rows),
		ViewTop: top, ViewBottom: bottom, HasViewport: n > 0, InHistory: true,
	}
	if part == domain.AudioPartBank {
		recs := p.bankRecords(s)
		if cur >= 0 && cur < len(recs) {
			f.Focused, f.HasFocused = recs[cur], true
			extra["hasDictation"] = "true"
		}
		f.NewKind, f.ModeFor = domain.DictationKind, "*"
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.ShowAudio:
		p.err = ""
		if in.Err != nil {
			p.err = in.Err.Error()
			return nil
		}
		p.view, p.loaded = in.View, true
		p.syncCursorByID(s)
	case page.ShowAudioPart:
		if i := slices.Index(parts, in.Part); i >= 0 {
			p.part = i
			p.side = sideRows
			p.syncCursorByID(s)
		}
	case page.Show:
		if in.Record.Kind == domain.DictationKind {
			p.focusDictation(in.Record.ID, s)
		}
	case page.Reveal:
		if in.Record.Kind == domain.DictationKind {
			p.focusDictation(in.Record.ID, s)
		}
	case page.Select:
		p.choose(in.Index, s)
	case page.Column:
		if in.Step > 0 {
			p.side = sideRows
		} else {
			p.side = sideParts
		}
	case page.Window:
		if in.Step > 0 {
			p.side = sideRows
		} else {
			p.side = sideParts
		}
	case page.Command:
		return p.command(in.Name, s)
	case page.Click:
		switch in.Kind {
		case "part":
			if in.Index >= 0 && in.Index < len(parts) {
				p.part = in.Index
				p.side = sideParts
				p.syncCursorByID(s)
			}
		case "row":
			p.side = sideRows
			p.choose(in.Index, s)
			if in.Double {
				switch parts[p.part] {
				case domain.AudioPartMedia:
					return p.command("play_pause", s)
				case domain.AudioPartOutput, domain.AudioPartInput:
					return p.command("activate_device", s)
				case domain.AudioPartBank:
					return p.command("open_dictation", s)
				}
			}
		case "media_op":
			return p.mediaControl(in.ID, s)
		case "vol_op":
			return p.command(in.ID, s)
		}
	case page.Wheel:
		n := p.rowCount(s)
		p.lists[p.part].Move(in.Delta, n)
		p.remember(s)
	case page.Settle:
		p.w, p.h = in.W, in.H
		n := p.rowCount(s)
		p.lists[p.part].SettleWithScrolloff(n, p.layout().rows, in.Scrolloff)
	case page.Finished:
		if in.Err != nil {
			return []page.Effect{page.Status{Text: in.Err.Error(), IsErr: true}}
		}
	}
	return nil
}

func (p *Page) focusDictation(id string, s page.Snapshot) {
	p.part = slices.Index(parts, domain.AudioPartBank)
	p.side = sideRows
	p.at[p.part] = id
	p.syncCursorByID(s)
}

func (p *Page) choose(i int, s page.Snapshot) {
	if p.side == sideParts {
		p.part = max(0, min(i, len(parts)-1))
		p.syncCursorByID(s)
		return
	}
	p.lists[p.part].Select(i, p.rowCount(s))
	p.remember(s)
}

func (p *Page) bankRecords(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	var recs []domain.Record
	for rec := range s.Records(domain.DictationKind) {
		if rec.BoolProp("archived") {
			continue
		}
		if !searchbox.Shared(s, rec.Title(), bankTexts(rec)...) {
			continue
		}
		recs = append(recs, rec)
	}
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return b.CreatedAt.Compare(a.CreatedAt)
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return recs
}

// bankTexts is what a search finds a saved dictation by, besides its title.
func bankTexts(rec domain.Record) []string {
	return []string{rec.StringProp("transcript"), rec.StringProp("device"), rec.StringProp("route")}
}

// Found are the saved dictations that match. Nothing else on the page is searched.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	if p.side != sideRows || parts[p.part] != domain.AudioPartBank {
		return nil, true
	}
	var found []int
	for i, rec := range p.bankRecords(s) {
		if searchbox.Matches(match, s.Search(), rec.Title(), bankTexts(rec)...) {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) rowCount(s page.Snapshot) int {
	switch parts[p.part] {
	case domain.AudioPartMedia:
		return len(p.view.Media)
	case domain.AudioPartOutput:
		return len(p.view.Outputs)
	case domain.AudioPartInput:
		return len(p.view.Inputs)
	case domain.AudioPartBank:
		return len(p.bankRecords(s))
	}
	return 0
}

func (p *Page) rowIDAt(idx int, s page.Snapshot) string {
	switch parts[p.part] {
	case domain.AudioPartMedia:
		if idx >= 0 && idx < len(p.view.Media) {
			return p.view.Media[idx].ID
		}
	case domain.AudioPartOutput:
		if idx >= 0 && idx < len(p.view.Outputs) {
			return p.view.Outputs[idx].ID
		}
	case domain.AudioPartInput:
		if idx >= 0 && idx < len(p.view.Inputs) {
			return p.view.Inputs[idx].ID
		}
	case domain.AudioPartBank:
		recs := p.bankRecords(s)
		if idx >= 0 && idx < len(recs) {
			return recs[idx].ID
		}
	}
	return ""
}

func (p *Page) remember(s page.Snapshot) {
	n := p.rowCount(s)
	if n == 0 {
		return
	}
	p.at[p.part] = p.rowIDAt(p.lists[p.part].At(n), s)
}

func (p *Page) syncCursorByID(s page.Snapshot) {
	n := p.rowCount(s)
	if n == 0 {
		p.lists[p.part].Select(0, 0)
		return
	}
	want := p.at[p.part]
	if want != "" {
		for i := range n {
			if p.rowIDAt(i, s) == want {
				p.lists[p.part].Select(i, n)
				return
			}
		}
	}
	p.lists[p.part].Select(p.lists[p.part].At(n), n)
	p.remember(s)
}

func (p *Page) selectedMedia() (domain.MediaApp, bool) {
	if len(p.view.Media) == 0 {
		return domain.MediaApp{}, false
	}
	idx := p.lists[0].At(len(p.view.Media))
	return p.view.Media[idx], true
}

func (p *Page) selectedOutput() (domain.AudioDevice, bool) {
	if len(p.view.Outputs) == 0 {
		return domain.AudioDevice{}, false
	}
	idx := p.lists[1].At(len(p.view.Outputs))
	return p.view.Outputs[idx], true
}

func (p *Page) selectedInput() (domain.AudioDevice, bool) {
	if len(p.view.Inputs) == 0 {
		return domain.AudioDevice{}, false
	}
	idx := p.lists[2].At(len(p.view.Inputs))
	return p.view.Inputs[idx], true
}

func (p *Page) selectedDictation(s page.Snapshot) (domain.Record, bool) {
	recs := p.bankRecords(s)
	if len(recs) == 0 {
		return domain.Record{}, false
	}
	idx := p.lists[3].At(len(recs))
	return recs[idx], true
}

func (p *Page) mediaControl(op string, _ page.Snapshot) []page.Effect {
	args := map[string]any{"action": op}
	if m, ok := p.selectedMedia(); ok && m.App != "" {
		args["app"] = m.App
	}
	return []page.Effect{page.Run{Action: "media.control", Args: args}}
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	part := parts[p.part]
	switch name {
	case "side":
		if p.side == sideParts {
			p.side = sideRows
		} else {
			p.side = sideParts
		}
	case "parts":
		p.side = sideParts
	case "in":
		p.side = sideRows
	case "out":
		p.side = sideParts
	case "refresh":
		return []page.Effect{page.Run{Action: "audio.status"}}
	case "play_pause":
		return p.mediaControl(domain.MediaOpPlayPause, s)
	case "media_next":
		return p.mediaControl(domain.MediaOpNext, s)
	case "media_prev":
		return p.mediaControl(domain.MediaOpPrev, s)
	case "media_stop":
		return p.mediaControl(domain.MediaOpStop, s)

	case "activate_device":
		if part == domain.AudioPartOutput {
			dev, ok := p.selectedOutput()
			if !ok {
				return []page.Effect{page.Status{Text: "No output device selected"}}
			}
			return []page.Effect{page.Run{Action: "audio.set_output", Args: map[string]any{"device": dev.Name}}}
		}
		if part == domain.AudioPartInput {
			dev, ok := p.selectedInput()
			if !ok {
				return []page.Effect{page.Status{Text: "No input device selected"}}
			}
			return []page.Effect{page.Run{Action: "audio.set_input", Args: map[string]any{"device": dev.Name}}}
		}

	case "vol_up", "vol_down":
		step := 5
		if s != nil {
			if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.AudioVolumeStepSetting}); ok {
				if v := rec.IntProp("value"); v > 0 && v <= 50 {
					step = v
				}
			}
		}
		delta := step
		if name == "vol_down" {
			delta = -step
		}
		kind := domain.AudioDeviceOutput
		if part == domain.AudioPartInput {
			kind = domain.AudioDeviceInput
		}
		return []page.Effect{page.Run{Action: "audio.volume", Args: map[string]any{"kind": kind, "delta": delta}}}

	case "toggle_mute":
		kind := domain.AudioDeviceOutput
		if part == domain.AudioPartInput {
			kind = domain.AudioDeviceInput
		}
		return []page.Effect{page.Run{Action: "audio.mute", Args: map[string]any{"kind": kind, "state": "toggle"}}}

	case "dictate":
		args := map[string]any{"route": domain.DictationRouteBank}
		if part == domain.AudioPartInput {
			if dev, ok := p.selectedInput(); ok {
				args["device"] = dev.Name
			}
		} else if dev, ok := p.view.DefaultInput(); ok {
			args["device"] = dev.Name
		}
		return []page.Effect{page.Run{Action: "dictation.open", Args: args}}

	case "open_dictation":
		rec, ok := p.selectedDictation(s)
		if !ok {
			return nil
		}
		return []page.Effect{page.Open{Ref: rec.Ref()}}

	case "copy_dictation":
		rec, ok := p.selectedDictation(s)
		if !ok {
			return nil
		}
		text := cmp.Or(strings.TrimSpace(rec.StringProp("transcript")), rec.Title())
		return []page.Effect{page.Copy{Text: text, What: "dictation: " + rec.Title()}}

	case "edit_dictation":
		rec, ok := p.selectedDictation(s)
		if !ok {
			return nil
		}
		return []page.Effect{page.Form{Record: rec}}

	case "archive_dictation":
		rec, ok := p.selectedDictation(s)
		if !ok {
			return nil
		}
		return []page.Effect{page.Run{Action: "record.archive", Args: map[string]any{"kind": rec.Kind, "id": rec.ID}}}

	case "route_focused":
		rec, ok := p.selectedDictation(s)
		if !ok {
			return nil
		}
		return []page.Effect{page.Run{Action: "dictation.route", Args: map[string]any{"id": rec.ID, "route": domain.DictationRouteFocused}}}

	case "route_pane":
		rec, ok := p.selectedDictation(s)
		if !ok {
			return nil
		}
		var choices []page.Choice
		if s != nil {
			for pane := range s.LivePanes() {
				choices = append(choices, page.Choice{
					ID:     pane.ID,
					Label:  cmp.Or(pane.Title(), pane.ID),
					Badge:  cmp.Or(pane.StringProp("harness"), "pane"),
					Detail: cmp.Or(pane.StringProp("status"), "running"),
					Color:  "violet",
				})
			}
		}
		if len(choices) == 0 {
			return []page.Effect{page.Status{Text: "No live agent panes running", IsErr: true}}
		}
		return []page.Effect{page.Pick{
			Title:   fmt.Sprintf("Send dictation to pane: %s", rec.Title()),
			Hint:    "Choose target agent pane",
			Choices: choices,
			Action:  "dictation.route",
			Arg:     "paneId",
			Args:    map[string]any{"id": rec.ID, "route": domain.DictationRoutePane},
		}}
	}
	return nil
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return ""
}

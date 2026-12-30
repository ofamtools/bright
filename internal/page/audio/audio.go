// Package audio implements the Audio & Media Control Center page and the Phase-1
// Dictation dialog hosted on Bright's reusable modal container. How they look is in view.json.
package audio

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
)

//go:embed view.json
var viewRaw []byte

const (
	sideParts = "parts"
	sideRows  = "rows"
)

var parts = []string{domain.AudioPartMedia, domain.AudioPartOutput, domain.AudioPartInput, domain.AudioPartBank}

var _ page.Keeper = (*Page)(nil)

func viewPart(name string) []byte {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &all); err != nil {
		panic("audio view.json: " + err.Error())
	}
	return all[name]
}

// Page is the Audio & Media Control Center page.
type Page struct {
	host    *declarative.Host
	view    domain.AudioView
	loaded  bool
	err     string
	viewSeq int
	tabbed  bool
	side    string
	part    int
	at      [4]string
	recs    []domain.Record
}

// Spec registers the Audio & Media Control Center page with the shell.
func Spec() page.Spec {
	const (
		inParts, inRows              = "side == parts", "side == rows"
		onMedia, onOut, onIn, onBank = "part == media", "part == output", "part == input", "part == bank"
	)
	var keys []page.Key
	for _, k := range [][3]string{
		{"l", "in", ""}, {"right", "in", ""}, {"h", "out", ""}, {"left", "out", ""},
		{"tab", "side", ""}, {"backtab", "side", ""}, {"enter", "in", inParts}, {"esc", "parts", inRows},
		{"space", "play_pause", onMedia}, {"p", "play_pause", onMedia}, {"enter", "play_pause", inRows + " && " + onMedia},
		{"n", "media_next", onMedia}, {"N", "media_prev", onMedia}, {"b", "media_prev", onMedia}, {"s", "media_stop", onMedia},
		{"enter", "activate_device", inRows + " && " + onOut}, {"enter", "activate_device", inRows + " && " + onIn},
		{"+", "vol_up", onOut}, {"=", "vol_up", onOut}, {"-", "vol_down", onOut}, {"_", "vol_down", onOut}, {"m", "toggle_mute", onOut},
		{"+", "vol_up", onIn}, {"=", "vol_up", onIn}, {"-", "vol_down", onIn}, {"_", "vol_down", onIn}, {"m", "toggle_mute", onIn},
		{"d", "dictate", ""},
		{"enter", "open_dictation", inRows + " && " + onBank}, {"i", "route_focused", inRows + " && " + onBank},
		{"P", "route_pane", inRows + " && " + onBank}, {"y", "copy_dictation", inRows + " && " + onBank},
		{"e", "edit_dictation", inRows + " && " + onBank}, {"x", "archive_dictation", inRows + " && " + onBank},
		{"r", "refresh", ""},
	} {
		keys = append(keys, page.Key{Name: k[0], Mode: "normal", When: k[2], Intent: page.Command{Name: k[1]}})
	}
	return page.Spec{New: func() page.Page { return newPage() }, KeysFirst: true, Keys: keys}
}

func newPage() *Page {
	p := &Page{side: sideRows}
	p.host = declarative.New(declarative.Spec{
		View: viewPart("page"), Arrange: presenter.NewList,
		MinW: 42, MinH: 14, Chrome: 12, Margin: true,
		Read: p.read, Do: p.do, Moved: p.remember,
	})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) { p.tabbed = c.Tabbed; p.host.Draw(c, s) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	return p.host.Do(in, s)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.host.Refresh(s)
	part := parts[p.part]
	loaded := ""
	if p.loaded {
		loaded = "true"
	}
	f := p.host.Facts(s)
	f.Extra = map[string]string{"side": p.side, "part": part, "loaded": loaded}
	f.Badge = page.Badge{Text: "♪ Audio", Color: "emerald"}
	if p.side == sideParts {
		f.Cursor = page.Cursor{At: p.part, Size: len(parts), RowHeight: 1, Chrome: 2, InHistory: true}
		f.Focused, f.HasFocused = domain.Record{}, false
		return f
	}
	f.Cursor.HasViewport = f.Cursor.Size > 0
	if part == domain.AudioPartBank {
		if rec, ok := p.selectedDictation(); ok {
			f.Focused, f.HasFocused, f.Extra["hasDictation"] = rec, true, "true"
		}
		f.NewKind, f.ModeFor = domain.DictationKind, "*"
	}
	return f
}

type keptAudio struct {
	Part string    `json:"part,omitempty"`
	Side string    `json:"side,omitempty"`
	At   [4]string `json:"at,omitempty"`
}

func (p *Page) Keep(s page.Snapshot) any {
	p.host.Refresh(s)
	p.remember()
	return keptAudio{Part: parts[p.part], Side: p.side, At: p.at}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k keptAudio
	if !page.ReadKept(raw, &k) {
		return
	}
	if i := slices.Index(parts, k.Part); i >= 0 {
		p.part = i
	}
	if k.Side == sideParts || k.Side == sideRows {
		p.side = k.Side
	}
	p.at = k.At
	p.host.Reset()
	p.syncCursorByID(s)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ShowAudio:
		p.err, p.viewSeq = "", p.viewSeq+1
		if in.Err != nil {
			p.err = in.Err.Error()
			return nil, true
		}
		p.view, p.loaded = in.View, true
		p.syncCursorByID(s)
	case page.ShowAudioPart:
		if i := slices.Index(parts, in.Part); i >= 0 {
			p.setPart(i, sideRows, s)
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
		if p.side == sideParts {
			p.setPart(max(0, min(in.Index, len(parts)-1)), sideParts, s)
			return nil, true
		}
		return nil, false
	case page.Column:
		p.side = sideParts
		if in.Step > 0 {
			p.side = sideRows
		}
	case page.Window:
		p.side = sideParts
		if in.Step > 0 {
			p.side = sideRows
		}
	case page.Command:
		return p.command(in.Name, s), true
	case page.Click:
		return p.click(in, s), true
	case page.Finished:
		if in.Err != nil {
			return []page.Effect{page.Status{Text: in.Err.Error(), IsErr: true}}, true
		}
	default:
		return nil, false
	}
	return nil, true
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "part":
		if i := slices.Index(parts, in.ID); i >= 0 {
			p.setPart(i, sideParts, s)
		} else if in.Index >= 0 && in.Index < len(parts) {
			p.setPart(in.Index, sideParts, s)
		}
	case "row":
		p.side = sideRows
		if in.ID != "" && p.host.Focus(in.ID) {
			p.remember()
		} else {
			p.host.Do(page.Select{Index: in.Index}, s)
		}
		if in.Double {
			cmd := map[string]string{
				domain.AudioPartMedia: "play_pause", domain.AudioPartOutput: "activate_device",
				domain.AudioPartInput: "activate_device", domain.AudioPartBank: "open_dictation",
			}[parts[p.part]]
			return p.command(cmd, s)
		}
	case "media_op":
		return p.mediaControl(in.ID)
	case "vol_op":
		return p.command(in.ID, s)
	}
	return nil
}

func (p *Page) setPart(i int, side string, s page.Snapshot) {
	if i != p.part { // focusDictation has said already where to go in the same part
		p.remember()
	}
	p.part, p.side = i, side
	p.host.Reset()
	p.syncCursorByID(s)
}

func (p *Page) focusDictation(id string, s page.Snapshot) {
	bankIdx := slices.Index(parts, domain.AudioPartBank)
	p.at[bankIdx] = id
	p.setPart(bankIdx, sideRows, s)
}

func (p *Page) bankRecords(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	var recs []domain.Record
	for rec := range s.Records(domain.DictationKind) {
		if !rec.BoolProp("archived") && searchbox.Shared(s, rec.Title(), bankTexts(rec)...) {
			recs = append(recs, rec)
		}
	}
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return b.CreatedAt.Compare(a.CreatedAt)
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return recs
}

func bankTexts(rec domain.Record) []string {
	return []string{rec.StringProp("transcript"), rec.StringProp("device"), rec.StringProp("route")}
}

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

func (p *Page) remember() {
	i, ok := p.host.Current()
	if !ok {
		return
	}
	var id string
	switch parts[p.part] {
	case domain.AudioPartMedia:
		if i < len(p.view.Media) {
			id = p.view.Media[i].ID
		}
	case domain.AudioPartOutput:
		if i < len(p.view.Outputs) {
			id = p.view.Outputs[i].ID
		}
	case domain.AudioPartInput:
		if i < len(p.view.Inputs) {
			id = p.view.Inputs[i].ID
		}
	case domain.AudioPartBank:
		if i < len(p.recs) {
			id = p.recs[i].ID
		}
	}
	if id != "" {
		p.at[p.part] = id
	}
}

func (p *Page) syncCursorByID(s page.Snapshot) {
	want := p.at[p.part]
	p.host.Refresh(s)
	if want != "" {
		p.host.Focus(want)
		p.at[p.part] = want
		return
	}
	p.remember()
}

func (p *Page) selectedMedia() (domain.MediaApp, bool) {
	if i, ok := p.host.Current(); ok && parts[p.part] == domain.AudioPartMedia && i < len(p.view.Media) {
		return p.view.Media[i], true
	}
	return domain.MediaApp{}, false
}

func (p *Page) selectedOutput() (domain.AudioDevice, bool) {
	if i, ok := p.host.Current(); ok && parts[p.part] == domain.AudioPartOutput && i < len(p.view.Outputs) {
		return p.view.Outputs[i], true
	}
	return domain.AudioDevice{}, false
}

func (p *Page) selectedInput() (domain.AudioDevice, bool) {
	if i, ok := p.host.Current(); ok && parts[p.part] == domain.AudioPartInput && i < len(p.view.Inputs) {
		return p.view.Inputs[i], true
	}
	return domain.AudioDevice{}, false
}

func (p *Page) selectedDictation() (domain.Record, bool) {
	if i, ok := p.host.Current(); ok && parts[p.part] == domain.AudioPartBank && i < len(p.recs) {
		return p.recs[i], true
	}
	return domain.Record{}, false
}

func (p *Page) mediaControl(op string) []page.Effect {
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
	case "parts", "out":
		p.side = sideParts
	case "in":
		p.side = sideRows
	case "refresh":
		return []page.Effect{page.Run{Action: "audio.status"}}
	case "play_pause":
		return p.mediaControl(domain.MediaOpPlayPause)
	case "media_next":
		return p.mediaControl(domain.MediaOpNext)
	case "media_prev":
		return p.mediaControl(domain.MediaOpPrev)
	case "media_stop":
		return p.mediaControl(domain.MediaOpStop)
	case "activate_device":
		if part == domain.AudioPartOutput {
			if dev, ok := p.selectedOutput(); ok {
				return []page.Effect{page.Run{Action: "audio.set_output", Args: map[string]any{"device": dev.Name}}}
			}
			return []page.Effect{page.Status{Text: "No output device selected"}}
		}
		if part == domain.AudioPartInput {
			if dev, ok := p.selectedInput(); ok {
				return []page.Effect{page.Run{Action: "audio.set_input", Args: map[string]any{"device": dev.Name}}}
			}
			return []page.Effect{page.Status{Text: "No input device selected"}}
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
		if name == "vol_down" {
			step = -step
		}
		return []page.Effect{page.Run{Action: "audio.volume", Args: map[string]any{"kind": deviceKind(part), "delta": step}}}
	case "toggle_mute":
		return []page.Effect{page.Run{Action: "audio.mute", Args: map[string]any{"kind": deviceKind(part), "state": "toggle"}}}
	case "dictate":
		args := map[string]any{"route": domain.DictationRouteBank}
		if dev, ok := p.selectedInput(); ok {
			args["device"] = dev.Name
		} else if dev, ok := p.view.DefaultInput(); ok {
			args["device"] = dev.Name
		}
		return []page.Effect{page.Run{Action: "dictation.open", Args: args}}
	case "open_dictation", "copy_dictation", "edit_dictation", "archive_dictation", "route_focused", "route_pane":
		return p.bankCommand(name, s)
	}
	return nil
}

func deviceKind(part string) string {
	if part == domain.AudioPartInput {
		return domain.AudioDeviceInput
	}
	return domain.AudioDeviceOutput
}

func (p *Page) bankCommand(name string, s page.Snapshot) []page.Effect {
	rec, ok := p.selectedDictation()
	if !ok {
		return nil
	}
	switch name {
	case "open_dictation":
		return []page.Effect{page.Open{Ref: rec.Ref()}}
	case "copy_dictation":
		return []page.Effect{page.Copy{Text: cmp.Or(strings.TrimSpace(rec.StringProp("transcript")), rec.Title()), What: "dictation: " + rec.Title()}}
	case "edit_dictation":
		return []page.Effect{page.Form{Record: rec}}
	case "archive_dictation":
		return []page.Effect{page.Bound{Action: "record.delete", Args: map[string]any{"kind": rec.Kind, "id": rec.ID}}}
	case "route_focused":
		return []page.Effect{page.Run{Action: "dictation.route", Args: map[string]any{"id": rec.ID, "route": domain.DictationRouteFocused}}}
	case "route_pane":
		var choices []page.Choice
		if s != nil {
			for pane := range s.LivePanes() {
				choices = append(choices, page.Choice{
					ID: pane.ID, Label: cmp.Or(pane.Title(), pane.ID),
					Badge: cmp.Or(pane.StringProp("harness"), "pane"), Detail: cmp.Or(pane.StringProp("status"), "running"), Color: "violet",
				})
			}
		}
		if len(choices) == 0 {
			return []page.Effect{page.Status{Text: "No live agent panes running", IsErr: true}}
		}
		return []page.Effect{page.Pick{
			Title: fmt.Sprintf("Send dictation to pane: %s", rec.Title()), Hint: "Choose target agent pane",
			Choices: choices, Action: "dictation.route", Arg: "paneId", Args: map[string]any{"id": rec.ID, "route": domain.DictationRoutePane},
		}}
	}
	return nil
}

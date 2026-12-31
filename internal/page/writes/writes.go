// Package writes is the page Pending writes: every change of the owner that is not saved yet, and
// each that could not be saved, with what can be done about it. How it looks is in view.json.
package writes

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

// What the page lists.
const (
	showAll     = "all"
	showFailed  = "failed"
	showWaiting = "waiting"

	cardLines = 6 // with its border
	headLines = 6
)

var filters = []string{showAll, showFailed, showWaiting}

func Spec() page.Spec {
	key := func(name, command string) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: page.Command{Name: command}}
	}
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Pair(cycles.View, "", "show", "show_back")),
		Keys: []page.Key{
			key("enter", "open"), key("r", "retry"), key("x", "drop"), key("f", "show"),
			key("R", "retry_all"),
		},
		KeysFirst: true,
	}
}

// Page keeps the chosen card and which ones it lists.
type Page struct {
	host   *declarative.Host
	show   string
	listed []page.Write
}

func newPage() *Page {
	p := &Page{show: showAll}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, Gap: 1, MinW: 40, MinH: headLines + cardLines, Chrome: headLines,
		Margin: true, Stays: true, Read: p.read, Do: p.do,
	})
	return p
}

// WakeAt has the ages go on, and shows what came of a write.
func (p *Page) WakeAt() time.Time { return time.Now().Add(time.Second) }

func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.host.Draw(c, s) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "⇡ Pending writes", Color: "sky"}
	f.ModeFor = "*"
	f.Extra = map[string]string{"show": p.show}
	if w, ok := p.chosen(); ok {
		f.Extra["write"] = map[bool]string{true: showFailed, false: showWaiting}[w.Failed]
	}
	return f
}

func (p *Page) Keep(s page.Snapshot) any {
	return p.host.Keep(s, value.Field{Name: "show", Value: value.TextOf(p.show)})
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct{ Show string }
	if page.ReadKept(raw, &k) && slices.Contains(filters, k.Show) {
		p.show = k.Show
	}
	p.host.Resume(raw, s)
}

func (p *Page) do(in page.Intent, _ page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Click:
		switch in.Kind {
		case "filter":
			p.show = in.ID
			return nil, true
		case "open", "retry", "drop":
			if i := slices.IndexFunc(p.listed, func(w page.Write) bool { return w.ID == in.ID }); i >= 0 {
				p.host.Focus(in.ID)
				return act(in.Kind, p.listed[i]), true
			}
			return nil, true
		case "row":
			return nil, false
		}
		return nil, true
	case page.Command:
		return p.command(in.Name), true
	}
	return nil, false
}

func (p *Page) command(name string) []page.Effect {
	switch name {
	case "show", "show_back":
		step := 1
		if name == "show_back" {
			step = len(filters) - 1
		}
		p.show = filters[(slices.Index(filters, p.show)+step)%len(filters)]
		return nil
	case "retry_all":
		var out []page.Effect
		for _, w := range p.listed {
			if w.Failed {
				out = append(out, act("retry", w)...)
			}
		}
		if len(out) == 0 {
			return []page.Effect{page.Status{Text: "Nothing here failed"}}
		}
		return out
	}
	if w, ok := p.chosen(); ok {
		return act(name, w)
	}
	return nil
}

func act(name string, w page.Write) []page.Effect {
	if name != "open" && !w.Failed {
		return []page.Effect{page.Status{Text: "This is still being saved"}}
	}
	id := map[string]string{"open": "write.open", "retry": "write.retry", "drop": "write.dismiss"}[name]
	return []page.Effect{page.Run{Action: id, Args: map[string]any{"id": w.ID}}}
}

func (p *Page) chosen() (page.Write, bool) {
	if i, ok := p.host.Current(); ok && i < len(p.listed) {
		return p.listed[i], true
	}
	return page.Write{}, false
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	all, failed := page.WritesOf(s), 0
	p.listed = p.listed[:0:0]
	var lines []declarative.Line
	for _, w := range all {
		if w.Failed {
			failed++
		}
		if p.show == showFailed && !w.Failed || p.show == showWaiting && w.Failed || !searchbox.Shared(s, w.What, texts(w)...) {
			continue
		}
		p.listed = append(p.listed, w)
		// The line stands for the write and not for its record: x is about this change here, and must
		// never stop the pane that it changes.
		lines = append(lines, declarative.Line{
			Key: w.ID, Height: cardLines,
			Values: func() []value.Field { return fields(w, s.Now()) },
		})
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		empty := "Everything is saved."
		if len(all) > 0 {
			empty = "Nothing here that you look for."
		}
		return []value.Field{
			declarative.Text("nAll", " All "+strconv.Itoa(len(all))+" "), declarative.Flag("onAll", p.show == showAll),
			declarative.Text("nFailed", " Not saved "+strconv.Itoa(failed)+" "), declarative.Flag("onFailed", p.show == showFailed),
			declarative.Text("nWaiting", " Being saved "+strconv.Itoa(len(all)-failed)+" "), declarative.Flag("onWaiting", p.show == showWaiting),
			declarative.Text("empty", empty),
		}
	}}
}

func texts(w page.Write) []string {
	out := []string{w.Why}
	for _, v := range w.Values {
		out = append(out, v.Label, v.Value)
	}
	return out
}

func fields(w page.Write, now time.Time) []value.Field {
	state, note := " BEING SAVED ", "It is on your screen already."
	if w.Failed {
		state, note = " NOT SAVED ", w.Why
	}
	var words []declarative.Word
	for i, v := range w.Values {
		if i > 0 {
			words = append(words, declarative.Word{Text: "  ·  ", Tone: "muted"})
		}
		words = append(words, declarative.Word{Text: v.Label + " → ", Tone: "dim"}, declarative.Word{Text: v.Value, Tone: "text", Bold: true})
	}
	if w.More > 0 {
		words = append(words, declarative.Word{Text: fmt.Sprintf("  and %d more with it", w.More), Tone: "muted"})
	}
	return []value.Field{
		declarative.Toned("icon", w.Icon, w.Color), declarative.Text("what", w.What), declarative.Words("values", words...),
		declarative.Text("state", state), declarative.Flag("failed", w.Failed),
		declarative.Text("note", note), declarative.Text("age", domain.Since(w.Since, now)), declarative.Text("dropLabel", " "+w.Drop+" "),
	}
}

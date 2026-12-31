package diff

import (
	_ "embed"
	"fmt"
	"strconv"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewSpec []byte

const (
	linesPerItem = 4 // of a field: its name, the old value, the new one and a space
	chrome       = 7 // lines above and below the fields
)

var (
	textField = declarative.Text
	flagField = declarative.Flag
)

func (p *Page) newHost() *declarative.Host {
	return declarative.New(declarative.Spec{
		View: viewSpec, Arrange: presenter.NewList, MinW: 24, MinH: 10, Chrome: chrome,
		Read: p.read, Do: p.do,
	})
}

func (p *Page) ensureHost() {
	if p.host == nil {
		p.host = p.newHost()
	}
}

// Draw shows each field's old and new value via view.json without mutating Page.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	h := p.host
	if h == nil {
		h = p.newHost()
	}
	h.Draw(c, s)
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	cs, recTitle := p.change, title(p.change, s)
	crumb := fmt.Sprintf("← esc / backspace back  ·  show › %s › change set #%d", recTitle, cs.Seq)
	head := fmt.Sprintf("DIFF · Change Set #%d · %s (%s) · %s · %d field change(s)", cs.Seq, cs.Ref.String(), recTitle, render.Clock(cs.Timestamp), len(cs.Changes))
	hints := "u/enter undo field · e edit old value & apply · E edit all old values · U undo change set · esc back"
	foot := "j/k select field · u/enter undo this field · e edit old & apply · E edit all old · U undo set · esc/backspace back"
	lines := make([]declarative.Line, len(cs.Changes))
	for i, fc := range cs.Changes {
		fc, badge := fc, " CHANGED "
		if fc.Added {
			badge = " ADDED "
		} else if fc.Removed {
			badge = " REMOVED "
		}
		lines[i] = declarative.Line{
			Key: strconv.Itoa(i), Height: linesPerItem,
			Values: func() []value.Field {
				return []value.Field{
					textField("field", fc.Field), flagField("isAdded", fc.Added), flagField("isRemoved", fc.Removed),
					textField("badge", badge), textField("oldLine", "- old: "+shown(fc.Before)), textField("newLine", "+ new: "+shown(fc.After)),
				}
			},
		}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return []value.Field{textField("crumb", crumb), textField("head", head), flagField("undone", cs.Undone), textField("hints", hints), textField("foot", foot)}
		},
	}
}

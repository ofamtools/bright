package app

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	prototypeListW    = 28
	prototypeStageMin = 46
	prototypeMinW     = 20
	prototypeMinH     = 6
)

// prototypeModelAccent returns a distinct semantic accent color per model tab.
// It NEVER returns pal.Focus or pal.FocusBg so keyboard focus keeps its exclusive hue.
func prototypeModelAccent(modelID string, pal render.Palette, rich bool) vt.Color {
	if !rich {
		return pal.Accent
	}
	switch modelID {
	case "neon":
		return pal.Cyan
	case "astra":
		return pal.Emerald
	case "opus":
		return pal.Violet
	case "fable":
		return pal.Amber
	case "sonnet":
		return pal.Rose
	case "work":
		return pal.Sky
	default:
		return pal.Blue
	}
}

// prototypeKindColor maps a template kind to a semantic badge color (never pal.Focus).
func prototypeKindColor(kind proto.Kind, pal render.Palette, rich bool) vt.Color {
	if !rich {
		return pal.Muted
	}
	switch kind {
	case proto.KindPage:
		return pal.Cyan
	case proto.KindList:
		return pal.Emerald
	case proto.KindRecord:
		return pal.Blue
	case proto.KindForm:
		return pal.Amber
	case proto.KindOverlay:
		return pal.Violet
	case proto.KindFeedback:
		return pal.Teal
	default:
		return pal.Muted
	}
}

// draw paints the page. live: the component has the keyboard. browsing: the
// component list would get it otherwise (false while the Tasks modal has it).
// rich: honours opt-out setting ui.prototypes_rich_theme (default true).
func (p *prototypesPage) draw(s *render.Screen, r render.Rect, pal render.Palette, live, browsing, rich bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	models := prototypeTabs()
	skills := p.skills()
	activeModel := p.model()
	activeSkill := p.skill()
	modelAccent := prototypeModelAccent(activeModel.ID, pal, rich)

	y := r.Y
	p.drawModelTabs(s, render.Rect{X: r.X, Y: y, W: r.W, H: 1}, models, activeSkill, pal, live, rich)
	y++
	if y >= r.Y+r.H {
		return
	}
	p.drawSkillTabs(s, render.Rect{X: r.X, Y: y, W: r.W, H: 1}, activeModel.ID, skills, modelAccent, pal, live, rich)
	y++
	if y >= r.Y+r.H {
		return
	}

	if sh := p.shelf(); sh != nil && r.H >= 16 {
		if rich && r.H >= 20 {
			s.DrawHLine(r.X, y, r.W, pal.Border, pal.Bg)
			y++
		}
		p.drawShelfCaption(s, render.Rect{X: r.X, Y: y, W: r.W, H: 1}, sh, modelAccent, pal, rich)
		y++
		if rich && r.H >= 22 {
			s.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, pal.Bg, 0)
			y++
		}
	} else if rich && r.H >= 20 {
		s.DrawHLine(r.X, y, r.W, pal.Border, pal.Bg)
		y++
	}

	body := render.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}
	if body.H <= 0 {
		return
	}
	if !p.full && body.W >= prototypeListW+prototypeStageMin {
		p.drawList(s, render.Rect{X: body.X, Y: body.Y, W: prototypeListW, H: body.H}, modelAccent, pal, browsing && !live, rich)
		body.X += prototypeListW
		body.W -= prototypeListW
		if rich && body.W > prototypeStageMin {
			s.DrawVLine(body.X, body.Y, body.H, pal.Border, pal.Bg)
			body.X++
			body.W--
		}
	}
	p.drawStage(s, body, modelAccent, pal, live, rich)
}

func (p *prototypesPage) drawModelTabs(s *render.Screen, r render.Rect, models []proto.Model, activeSkill proto.Skill, pal render.Palette, live, rich bool) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	end := r.X + r.W
	x := r.X + 2
	const lead = "H/L model"

	counts := make([]int, len(models))
	need := len(lead) + 4
	for i, m := range models {
		counts[i] = p.modelComponentCount(m.ID)
		need += len(m.Label) + 4
		if rich {
			need += 5 // dot + count badge room
		}
	}

	// When that is too wide, the tabs do without the lead word and the counts.
	bare := 2
	for _, m := range models {
		bare += len(m.Label) + 5
	}
	if full := need <= r.W; full || bare <= r.W {
		if full {
			x = s.DrawText(x, r.Y, len(lead), lead, pal.Muted, pal.Surface, 0) + 2
		}
		for _, i := range p.tabOrder() {
			m := models[i]
			accent := prototypeModelAccent(m.ID, pal, rich)
			label := m.Label
			if full && rich && counts[i] > 0 {
				label = fmt.Sprintf("%s (%d)", m.Label, counts[i])
			}
			if i == p.modelIdx {
				fg, bg := pal.Bg, accent
				if live {
					fg, bg = pal.Text, pal.SurfaceHi
					if rich {
						fg = accent
					}
				}
				prefix := " "
				if rich {
					prefix = " ● "
				}
				x = s.DrawTruncated(x, r.Y, end-x, prefix+label+" ", fg, bg, vt.AttrBold) + 1
			} else if rich {
				x = s.DrawTruncated(x, r.Y, end-x, " ● ", accent, pal.Surface, 0)
				x = s.DrawTruncated(x, r.Y, end-x, label+" ", pal.TextDim, pal.Surface, 0) + 1
			} else {
				x = s.DrawTruncated(x, r.Y, end-x, " "+label+" ", pal.Muted, pal.Surface, vt.AttrBold) + 1
			}
		}
	} else {
		m := models[p.modelIdx]
		accent := prototypeModelAccent(m.ID, pal, rich)
		fg, bg := pal.Bg, accent
		if live {
			fg, bg = pal.Text, pal.SurfaceHi
			if rich {
				fg = accent
			}
		}
		pill := fmt.Sprintf(" ‹ %s › %d/%d ", m.Label, slices.Index(p.tabOrder(), p.modelIdx)+1, len(models))
		x = s.DrawTruncated(x, r.Y, end-x, pill, fg, bg, vt.AttrBold) + 1
	}

	// Right-aligned active template & count summary when horizontal room permits.
	if rich && end-x >= 20 {
		total := len(p.rows())
		summary := fmt.Sprintf("%d %s · %s", total, pluralTemplate(total), activeSkill.Label)
		if slot := p.slot(); slot != nil {
			_, title, _ := slot.describe()
			candidate := fmt.Sprintf("%s · %d/%d", title, p.position()+1, total)
			if len(candidate)+2 <= end-x {
				summary = candidate
			}
		}
		if len(summary)+2 <= end-x {
			sx := end - len(summary) - 2
			s.DrawTruncated(sx, r.Y, len(summary), summary, pal.Muted, pal.Surface, 0)
		}
	}
}

func (p *prototypesPage) drawSkillTabs(s *render.Screen, r render.Rect, modelID string, skills []proto.Skill, modelAccent vt.Color, pal render.Palette, live, rich bool) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	end := r.X + r.W
	x := r.X + 2
	word, _ := prototypeSkillsOf(modelID)
	lead := "h/l " + word
	at := p.skillAt()

	counts := make([]int, len(skills))
	need := len(lead) + 4
	for i, sk := range skills {
		counts[i] = p.setComponentCount(modelID, sk.ID)
		need += len(sk.Label) + 3
		if rich && counts[i] > 0 {
			need += 4
		}
	}

	if need <= r.W {
		x = s.DrawText(x, r.Y, len(lead), lead, pal.Muted, pal.Surface, 0) + 2
		for i, sk := range skills {
			label := sk.Label
			if rich && counts[i] > 0 {
				label = fmt.Sprintf("%s (%d)", sk.Label, counts[i])
			}
			if i == at {
				if rich {
					fg, bg := modelAccent, pal.SurfaceHi
					if live {
						fg = pal.TextDim
					}
					x = s.DrawTruncated(x, r.Y, end-x, "▎", fg, bg, vt.AttrBold)
					x = s.DrawTruncated(x, r.Y, end-x, " "+label+" ", pal.Text, bg, vt.AttrBold) + 1
				} else {
					fg, bg := pal.Bg, pal.Accent
					if live {
						fg, bg = pal.Text, pal.SurfaceHi
					}
					x = s.DrawTruncated(x, r.Y, end-x, " "+label+" ", fg, bg, vt.AttrBold) + 1
				}
			} else {
				fg := pal.Muted
				if rich && counts[i] > 0 {
					fg = pal.TextDim
				}
				attr := vt.Attr(0)
				if !rich {
					attr = vt.AttrBold
				}
				x = s.DrawTruncated(x, r.Y, end-x, " "+label+" ", fg, pal.Surface, attr) + 1
			}
		}
		return
	}

	// Narrow fallback: keep the active skill tab visible.
	sk := skills[at]
	fg, bg := pal.Bg, pal.Accent
	if rich {
		fg, bg = modelAccent, pal.SurfaceHi
	}
	if live {
		fg, bg = pal.Text, pal.SurfaceHi
	}
	pill := fmt.Sprintf(" ‹ %s › %d/%d ", sk.Label, at+1, len(skills))
	s.DrawTruncated(x, r.Y, end-x, pill, fg, bg, vt.AttrBold)
}

func (p *prototypesPage) drawShelfCaption(s *render.Screen, r render.Rect, sh *prototypeShelf, modelAccent vt.Color, pal render.Palette, rich bool) {
	s.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	title, thesis := sh.heading()
	end := r.X + r.W - 2
	x := r.X + 2
	if !rich {
		x = s.DrawTruncated(x, r.Y, end-x, title, pal.TextDim, pal.Bg, 0)
		s.DrawTruncated(x+2, r.Y, end-(x+2), thesis, pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	x = s.DrawTruncated(x, r.Y, end-x, "◆ ", modelAccent, pal.Bg, vt.AttrBold)
	x = s.DrawTruncated(x, r.Y, end-x, title, pal.Text, pal.Bg, vt.AttrBold)
	total := len(p.rows())
	badge := fmt.Sprintf("%d %s", total, pluralTemplate(total))
	if end-x > len(badge)+6 {
		x = s.DrawBadge(x+2, r.Y, end, badge, modelAccent, pal.SurfaceHi, false)
	}
	if end-x > 10 {
		s.DrawTruncated(x+1, r.Y, end-(x+1), thesis, pal.TextDim, pal.Bg, vt.AttrItalic)
	}
}

func pluralTemplate(n int) string {
	if n == 1 {
		return "template"
	}
	return "templates"
}

func (p *prototypesPage) drawList(s *render.Screen, r render.Rect, modelAccent vt.Color, pal render.Palette, focused, rich bool) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	rows := p.rows()
	if len(rows) == 0 {
		note := "Nothing here yet"
		if p.search.Len() > 0 {
			note = "No match for /" + p.search.String()
		}
		s.DrawTruncated(r.X+2, r.Y+1, r.W-4, note, pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	topY := r.Y + 1
	availH := r.H - 1
	if rich && r.H >= 14 {
		s.DrawTruncated(r.X+2, r.Y, r.W-10, "TEMPLATES", pal.Muted, pal.Surface, vt.AttrBold)
		posTag := fmt.Sprintf("%d/%d", p.position()+1, len(rows))
		s.DrawTruncated(r.X+r.W-len(posTag)-2, r.Y, len(posTag), posTag, modelAccent, pal.Surface, vt.AttrBold)
		s.DrawHLine(r.X+1, r.Y+1, max(1, r.W-2), pal.Border, pal.Surface)
		topY = r.Y + 2
		availH = r.H - 2
	}

	type line struct {
		text string
		kind proto.Kind
		row  int // -1 for a kind heading or a spacer
	}
	var lines []line
	last := ""
	spaced := availH >= len(rows)*3+1
	picked := 0
	for i, slot := range rows {
		kind, title, _ := slot.describe()
		if string(kind) != last && availH >= len(rows)*2+1 {
			if spaced && i > 0 {
				lines = append(lines, line{row: -1})
			}
			lines = append(lines, line{text: strings.ToUpper(string(kind)), kind: kind, row: -1})
		}
		last = string(kind)
		if i == p.position() {
			picked = len(lines)
		}
		lines = append(lines, line{text: title, kind: kind, row: i})
	}
	room := max(1, availH)
	start := max(0, picked-room+1)
	for i := start; i < len(lines) && i < start+room; i++ {
		y, l := topY+i-start, lines[i]
		if y >= r.Y+r.H {
			break
		}
		switch {
		case l.row < 0:
			if l.text == "" {
				continue
			}
			headingFG := prototypeKindColor(l.kind, pal, rich)
			attr := vt.Attr(0)
			if rich {
				attr = vt.AttrBold
			}
			s.DrawTruncated(r.X+2, y, r.W-4, l.text, headingFG, pal.Surface, attr)
		case i == picked:
			bg, mark := pal.SurfaceHi, modelAccent
			if focused {
				bg, mark = pal.FocusBg, pal.Focus
			}
			s.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			s.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: mark, BG: bg, Width: 1})
			s.DrawTruncated(r.X+3, y, r.W-5, l.text, pal.Text, bg, vt.AttrBold)
		default:
			s.DrawTruncated(r.X+3, y, r.W-5, l.text, pal.TextDim, pal.Surface, 0)
		}
	}
}

func (p *prototypesPage) drawStage(s *render.Screen, r render.Rect, modelAccent vt.Color, pal render.Palette, live, rich bool) {
	slot := p.slot()
	if slot == nil {
		p.drawEmptyStage(s, r, modelAccent, pal, rich)
		return
	}
	border, badge, badgeFG, badgeBG := pal.Border, "BROWSE", pal.Bg, pal.Muted
	if rich {
		badgeFG, badgeBG = modelAccent, pal.SurfaceHi
	}
	if live {
		border, badge, badgeFG, badgeBG = pal.Focus, "● LIVE", pal.Bg, pal.Focus
	}
	inner := r
	if r.W >= prototypeMinW+4 && r.H >= prototypeMinH+4 {
		s.DrawBox(r, border, pal.Bg, true)
		inner = render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	}

	kind, title, blurb := slot.describe()
	end := r.X + r.W - 2
	x := s.DrawBadge(r.X+2, r.Y, end, badge, badgeFG, badgeBG, true)
	x = s.DrawTruncated(x, r.Y, end-x, " "+title, pal.Text, pal.Bg, vt.AttrBold)
	if rich {
		kindFG := prototypeKindColor(kind, pal, true)
		x = s.DrawTruncated(x, r.Y, end-x, " · ", pal.Muted, pal.Bg, 0)
		x = s.DrawTruncated(x, r.Y, end-x, strings.ToUpper(string(kind)), kindFG, pal.Bg, vt.AttrBold)
		x = s.DrawTruncated(x, r.Y, end-x, fmt.Sprintf(" %d/%d ", p.position()+1, len(p.rows())), pal.Muted, pal.Bg, 0)
		tag := " " + p.label() + " "
		if end-x >= len(tag)+4 {
			s.DrawTruncated(end-len(tag), r.Y, len(tag), tag, modelAccent, pal.Bg, 0)
		}
	} else {
		s.DrawTruncated(x, r.Y, end-x, fmt.Sprintf(" · %s %d/%d ", kind, p.position()+1, len(p.rows())), pal.Muted, pal.Bg, 0)
	}

	if inner == r {
		inner.Y++
		inner.H--
	}
	if inner.H >= prototypeMinH+3 {
		s.DrawTruncated(inner.X, inner.Y, inner.W, blurb, pal.TextDim, pal.Bg, vt.AttrItalic)
		if rich && inner.H >= prototypeMinH+5 {
			s.DrawHLine(inner.X, inner.Y+1, inner.W, pal.Border, pal.Bg)
		}
		inner.Y += 2
		inner.H -= 2
	}
	if inner.H > prototypeMinH {
		inner.H--
		p.drawHints(s, inner.X, inner.Y+inner.H, inner.W, slot.hints(), modelAccent, pal, live, rich)
	}
	if inner.W < prototypeMinW || inner.H < prototypeMinH {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Make the terminal larger", pal.Muted, pal.Bg, 0)
		return
	}
	slot.draw(s, inner, pal, live)
}

func (p *prototypesPage) drawHints(s *render.Screen, x, y, w int, hints []proto.Hint, modelAccent vt.Color, pal render.Palette, live, rich bool) {
	end := x + w
	keyFG, labelFG := pal.Muted, pal.Muted
	if live {
		keyFG, labelFG = pal.Amber, pal.TextDim
		hints = append(append([]proto.Hint(nil), hints...), proto.Hint{Key: "ctrl+g", Label: "exit"})
	} else {
		liveKeyFG := pal.Accent
		if rich {
			liveKeyFG = modelAccent
			keyFG = pal.TextDim
		}
		x = s.DrawTruncated(x, y, end-x, "enter", liveKeyFG, pal.Bg, vt.AttrBold)
		x = s.DrawTruncated(x, y, end-x, " live  ", pal.TextDim, pal.Bg, 0)
		fullLabel := "fullscreen"
		if p.full {
			fullLabel = "exit full"
		}
		hints = append([]proto.Hint{{Key: "r", Label: "reset"}, {Key: "f", Label: fullLabel}, {Key: "│", Label: "when live:"}}, hints...)
	}
	for _, h := range hints {
		x = s.DrawTruncated(x, y, end-x, h.Key, keyFG, pal.Bg, vt.AttrBold)
		x = s.DrawTruncated(x, y, end-x, " "+h.Label+"  ", labelFG, pal.Bg, 0)
	}
}

func (p *prototypesPage) drawEmptyStage(s *render.Screen, r render.Rect, modelAccent vt.Color, pal render.Palette, rich bool) {
	head, note := "Not built yet", p.label()+" has no components here yet. Try another tab with h/l or H/L."
	if p.search.Len() > 0 && p.shelf() != nil {
		head, note = "No match", "No component matches /"+p.search.String()+". Press esc to clear the filter."
	}
	w := max(1, min(r.W-4, 60))
	x, y := r.X+(r.W-w)/2, r.Y+max(0, r.H/2-2)
	headFG := pal.Accent
	if rich {
		headFG = modelAccent
	}
	s.DrawTruncated(x, y, w, head, headFG, pal.Bg, vt.AttrBold)
	for i, l := range render.Wrap(note, w) {
		if y+2+i < r.Y+r.H {
			s.DrawTruncated(x, y+2+i, w, l, pal.TextDim, pal.Bg, 0)
		}
	}
}

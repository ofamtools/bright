package talk

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	// AccordionCollapsedGlyph and AccordionExpandedGlyph are the owner-selected large
	// filled triangles (U+25B6 / U+25BC) for collapsible intermediate sub-turn rows.
	AccordionCollapsedGlyph = "▶"
	AccordionExpandedGlyph  = "▼"
)

func turnPhaseBadge(phase string) (label, tone string) {
	switch phase {
	case domain.TurnPhaseStart:
		return " start ", "teal"
	case domain.TurnPhaseUpdate:
		return " update ", "cyan"
	case domain.TurnPhaseEnd:
		return " end ", "emerald"
	default:
		return "", ""
	}
}

// AccordionBody renders a multi-part continuation chain as a single thread:
// the original user prompt once at the top, each intermediate sub-turn (chain[0..last-1])
// as a clickable ▶/▼ collapsible accordion row, and the final sub-turn's response below.
func AccordionBody(chain []Exchange, expanded map[string]bool, look Look, w int, pal render.Palette) []Line {
	if len(chain) == 0 {
		return nil
	}
	if len(chain) == 1 {
		return Body(chain[0], look, w, pal)
	}
	root := chain[0]
	final := chain[len(chain)-1]
	intermediates := chain[:len(chain)-1]

	label, tone := "You", "cyan"
	if root.From() != "" {
		label, tone = "Not you: "+root.From(), "violet"
	}
	meta := agoText(root.Turn().CreatedAt, look.Now)
	if look.Where != "" {
		meta += "  ·  in " + look.Where
	}
	out := []Line{{
		badge:    " " + label + " ",
		pillTone: tone,
		subBadge: fmt.Sprintf(" %d parts ", len(chain)),
		subTone:  "teal",
		text:     meta,
		fgTone:   "muted",
	}}
	if chips := look.chips(root.Turn().ID, w); len(chips) > 0 {
		out = append(out, Line{chips: chips})
	}
	out = append(out, Line{})

	bodyW := max(12, w-bodyIndent)
	parts, about := look.Topics.About(final.Turn().ID, look.Chosen)
	about = about && look.Chosen != ""
	origPrompt := domain.SaidText(root.Turn())
	finalAnswer := strings.TrimSpace(domain.TurnText(final.Turn(), "response"))
	out = append(out, look.said(origPrompt, about && !lost(origPrompt, finalAnswer, parts), parts, bodyW, pal)...)
	out = append(out, Line{})

	for idx, ex := range intermediates {
		tr := ex.Turn()
		open := expanded != nil && expanded[tr.ID]
		ts := ""
		if !tr.CreatedAt.IsZero() {
			ts = " · " + tr.CreatedAt.Local().Format("15:04")
		}
		resp := strings.TrimSpace(domain.TurnText(tr, "response"))
		if !open {
			head := fmt.Sprintf("%s Update %d%s", AccordionCollapsedGlyph, idx+1, ts)
			if excerpt := accordionExcerpt(resp, max(12, bodyW-runewidth.StringWidth(head)-4)); excerpt != "" {
				head += " — " + excerpt
			}
			out = append(out, Line{
				text:    head,
				fgTone:  "cyan",
				attr:    vt.AttrBold,
				indent:  bodyIndent,
				hitKind: "accordion",
				hitID:   tr.ID,
			})
			continue
		}
		out = append(out, Line{
			text:    fmt.Sprintf("%s Update %d%s", AccordionExpandedGlyph, idx+1, ts),
			fgTone:  "cyan",
			attr:    vt.AttrBold,
			indent:  bodyIndent,
			hitKind: "accordion",
			hitID:   tr.ID,
		})
		if resp != "" {
			innerW := max(12, w-(bodyIndent+2))
			for _, line := range look.answered(resp, false, nil, innerW, pal) {
				line.indent = bodyIndent + 2
				line.marked = true
				out = append(out, line)
			}
		} else {
			out = append(out, Line{
				text:   "(no update text)",
				fgTone: "muted",
				indent: bodyIndent + 2,
				marked: true,
			})
		}
		out = append(out, Line{})
	}
	if len(out) > 0 && out[len(out)-1].text != "" {
		out = append(out, Line{})
	}

	status := final.Turn().StringProp("status")
	agentMeta := agoText(final.Turn().CreatedAt, look.Now)
	switch marker := domain.CompletedCommand(final.Turn()); {
	case status == "working" || status == "running":
		agentMeta += "  ·  still working"
	case marker != "":
		agentMeta += "  ·  " + marker
	case finalAnswer == "":
		agentMeta += "  ·  no answer recorded"
	}
	phasePill, phaseTone := turnPhaseBadge(domain.TurnPhase(final.Turn()))
	if phasePill == "" {
		phasePill, phaseTone = " end ", "emerald"
	}
	out = append(out, Line{
		badge:    " Agent ",
		pillTone: "emerald",
		subBadge: phasePill,
		subTone:  phaseTone,
		text:     agentMeta,
		fgTone:   "muted",
	})
	if finalAnswer != "" {
		out = append(out, Line{})
		out = append(out, look.answered(finalAnswer, about, parts, bodyW, pal)...)
	}
	if note := final.Turn().StringProp(domain.TextNoteProp); note != "" {
		out = append(out, Line{})
		for _, line := range render.Wrap("("+note+")", bodyW) {
			out = append(out, Line{text: line, fgTone: "muted", indent: bodyIndent})
		}
	}
	return out
}

func accordionExcerpt(resp string, maxW int) string {
	for line := range strings.SplitSeq(resp, "\n") {
		clean := strings.TrimSpace(strings.TrimLeft(line, "#>*`- "))
		if clean == "" {
			continue
		}
		clean = strings.Join(strings.Fields(clean), " ")
		if maxW <= 0 || runewidth.StringWidth(clean) <= maxW {
			return clean
		}
		return runewidth.Truncate(clean, maxW, "…")
	}
	return ""
}

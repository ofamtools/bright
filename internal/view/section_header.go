package view

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/nearest"
	"ofam.dev/o-tui/sectionhead"
)

// showsSectionHeader is the declarative view component that renders a theme-aware
// section header backed by ofam.dev/o-tui/sectionhead.
const showsSectionHeader = "section_header"

var (
	sectionHeaderKeys = []string{
		"title", "subtitle", "right", "glyph", "variant",
		"tone", "subtitleTone", "rightTone", "ruleTone",
		"padX", "padTop", "padBottom", "omitTop",
	}
	sectionHeaderVariants = []string{
		string(sectionhead.VariantRoomy),
		string(sectionhead.VariantCompact),
		string(sectionhead.VariantRule),
	}
	sectionHeaderStringProps = []string{"title", "subtitle", "right", "glyph"}
	sectionHeaderToneProps   = []string{"tone", "subtitleTone", "rightTone", "ruleTone"}
	sectionHeaderPadProps    = []string{"padX", "padTop", "padBottom"}
	sectionHeaderToneExtras  = []string{"textdim", "text_dim", "surface", "surfacehi", "surface_hi"}
)

type sectionHeaderSpec struct {
	title, subtitle, right, glyph           string
	variant                                 string
	tone, subtitleTone, rightTone, ruleTone string
	padX, padTop, padBottom                 int
	hasPadX, hasPadTop, hasPadBottom        bool
	omitTop                                 bool
}

func parseSectionHeaderProps(m map[string]any) sectionHeaderSpec {
	var spec sectionHeaderSpec
	spec.title, _ = m["title"].(string)
	spec.subtitle, _ = m["subtitle"].(string)
	spec.right, _ = m["right"].(string)
	spec.glyph, _ = m["glyph"].(string)
	spec.variant, _ = m["variant"].(string)
	spec.tone, _ = m["tone"].(string)
	spec.subtitleTone, _ = m["subtitleTone"].(string)
	spec.rightTone, _ = m["rightTone"].(string)
	spec.ruleTone, _ = m["ruleTone"].(string)
	spec.padX, spec.hasPadX = optionalWhole(m, "padX")
	spec.padTop, spec.hasPadTop = optionalWhole(m, "padTop")
	spec.padBottom, spec.hasPadBottom = optionalWhole(m, "padBottom")
	spec.omitTop, _ = m["omitTop"].(bool)
	return spec
}

func optionalWhole(m map[string]any, key string) (int, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	default:
		return 0, false
	}
}

func sectionHeaderPad(v int, ok bool) int {
	if !ok {
		return 0
	}
	if v <= 0 {
		return -1
	}
	return v
}

func (b *binder) sectionHeaderVariant() sectionhead.Variant {
	if b.src != nil {
		if rec, ok := b.src.Record(domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}); ok {
			if raw := strings.TrimSpace(rec.StringProp("value")); raw != "" {
				return sectionhead.ParseVariant(raw)
			}
		}
	}
	return sectionhead.VariantRoomy
}

func (n node) sectionHeader(b *binder, it item) sectionhead.Header {
	s := n.sectionHdr
	title := b.fill(s.title, it)
	if title == "" {
		title = n.label(b, it)
	}
	if n.upper {
		title = strings.ToUpper(title)
	}
	variant := b.sectionHeaderVariant()
	if rawVar := strings.TrimSpace(b.fill(s.variant, it)); rawVar != "" {
		variant = sectionhead.ParseVariant(rawVar)
	}
	tone := strings.TrimSpace(b.fill(s.tone, it))
	if tone == "" && n.color != "" {
		tone = b.colour(n.color, "", title, it)
	}
	return sectionhead.Header{
		Glyph:        b.fill(s.glyph, it),
		Title:        title,
		Subtitle:     b.fill(s.subtitle, it),
		Right:        b.fill(s.right, it),
		Variant:      variant,
		Tone:         tone,
		SubtitleTone: strings.TrimSpace(b.fill(s.subtitleTone, it)),
		RightTone:    strings.TrimSpace(b.fill(s.rightTone, it)),
		RuleTone:     strings.TrimSpace(b.fill(s.ruleTone, it)),
		PadX:         sectionHeaderPad(s.padX, s.hasPadX),
		PadTop:       sectionHeaderPad(s.padTop, s.hasPadTop),
		PadBottom:    sectionHeaderPad(s.padBottom, s.hasPadBottom),
		OmitTop:      s.omitTop,
	}
}

func (r row) sectionHeaderHeight() int {
	if r.sectionHdr == nil {
		return 1
	}
	return sectionhead.Height(*r.sectionHdr)
}

func (r row) sectionHeaderMatches(match func(string) bool) bool {
	if r.sectionHdr == nil {
		return false
	}
	for _, s := range []string{r.sectionHdr.Title, r.sectionHdr.Subtitle, r.sectionHdr.Right} {
		if s != "" && match(s) {
			return true
		}
	}
	return false
}

func (r row) drawSectionHeader(f Frame, x, y, right, bottom int, bg vt.Color) int {
	if r.sectionHdr == nil || bottom <= y || right <= x {
		return 0
	}
	hdr := *r.sectionHdr
	if hdr.BG.IsDefault() {
		hdr.BG = bg
	}
	endY := sectionhead.Draw(f.Screen.Core(), f.Palette, render.Rect{X: x, Y: y, W: right - x, H: bottom - y}, hdr)
	return endY - y
}

func (c *checker) checkSectionHeader(i int, n map[string]any, s scope) {
	hasContent := n["text"] != nil || n["value"] != nil
	for _, k := range sectionHeaderStringProps {
		v, ok := n[k]
		if !ok || v == nil {
			continue
		}
		text, isStr := v.(string)
		if !isStr {
			c.wrong(i, "%s must be a text", k)
			continue
		}
		if strings.TrimSpace(text) != "" {
			hasContent = true
		}
		c.text(i, text, s)
	}
	if !hasContent {
		c.wrong(i, "section_header needs a title, text, value, glyph, or right")
	}
	if v, ok := n["variant"]; ok && v != nil {
		text, isStr := v.(string)
		if !isStr {
			c.wrong(i, "variant must be a text")
		} else if strings.Contains(text, "{") {
			c.text(i, text, s)
		} else if norm := strings.ToLower(strings.TrimSpace(text)); norm != "" && !slices.Contains(sectionHeaderVariants, norm) {
			c.wrong(i, "unknown variant %q. %s", text, nearest.Possible(text, sectionHeaderVariants))
		}
	}
	validTones := append(slices.Clone(colours), sectionHeaderToneExtras...)
	for _, k := range sectionHeaderToneProps {
		v, ok := n[k]
		if !ok || v == nil {
			continue
		}
		text, isStr := v.(string)
		if !isStr {
			c.wrong(i, "%s must be a text", k)
			continue
		}
		if strings.Contains(text, "{") {
			c.text(i, text, s)
			continue
		}
		norm := strings.ToLower(strings.TrimSpace(text))
		if norm == "" {
			continue
		}
		if _, isStatus := domain.LookupStatusIndicator(text); !isStatus && !slices.Contains(validTones, norm) {
			c.wrong(i, "unknown %s %q. %s", k, cmp.Or(text, fmt.Sprint(v)), nearest.Possible(text, validTones))
		}
	}
	for _, k := range sectionHeaderPadProps {
		v, ok := n[k]
		if !ok || v == nil {
			continue
		}
		switch num := v.(type) {
		case float64:
			if num != float64(int(num)) {
				c.wrong(i, "%s must be a whole number, not %v", k, v)
			}
		case int:
		default:
			c.wrong(i, "%s must be a whole number, not %v", k, v)
		}
	}
	if v, ok := n["omitTop"]; ok && v != nil {
		if _, isBool := v.(bool); !isBool {
			c.wrong(i, "omitTop is true or false, not %v", v)
		}
	}
}

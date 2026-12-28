package form

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/composer"
	"bright/internal/render"
	"bright/internal/vt"
)

func (p *Page) displayField(field Field, s page.Snapshot) Field {
	if p.draft && p.required[field.Name] {
		field.Label += " *"
	}
	if field.Type == domain.PropRef && field.TargetKind != "" && effectiveLabelProp(s, field.TargetKind) != "title" {
		field.Type = domain.PropString
		field.Value = "◆ " + referenceLabel(s, field.TargetKind, domain.FormatValue(field.Value)) + " ▾"
	}
	if Structured(field) {
		field.Type = domain.PropJSON
		field.Value = Summary(field.Value)
	}
	return field
}

// chosenOnly is a field for reading: of its options, it has only the chosen ones.
func chosenOnly(fld Field) Field {
	switch fld.Type {
	case domain.PropEnum:
		fld.Options = slices.DeleteFunc(slices.Clone(fld.Options), func(opt string) bool {
			return !slices.Contains(domain.Strings(fld.Value), opt) && opt != domain.FormatValue(fld.Value)
		})
	case domain.PropMultiEnum, domain.PropTags:
		fld.Options = domain.Strings(fld.Value)
	}
	return fld
}

func drawExpandedTextField(sc *render.Screen, x, y, w, h int, valStr string, rowBG vt.Color, pal render.Palette, pills composer.Pills) {
	edW := max(w-2, 4)
	wrapped, _, _ := composer.WrapRichInput(valStr, 0, edW, pills)
	for row := 0; row < h && row < len(wrapped); row++ {
		if row == h-1 && len(wrapped) > h {
			composer.DrawCompactRichOverflow(sc, x, y+row, w, wrapped[row], len(wrapped)-h, pal.Text, pal.Muted, rowBG, 0, pal)
			continue
		}
		composer.DrawRichLine(sc, x, y+row, w, wrapped[row], pal.Text, rowBG, 0, pal)
	}
}

func drawFieldWidget(sc *render.Screen, s page.Snapshot, x, y, w int, fld Field, enumStyle string, focused bool, rowBG vt.Color, pal render.Palette, pills composer.Pills) {
	switch fld.Type {
	case domain.PropBool:
		if domain.Truthy(fld.Value) {
			sc.DrawBadge(x, y, x+w, "● ON ", pal.Bg, pal.Emerald, true)
		} else {
			sc.DrawBadge(x, y, x+w, "○ OFF", pal.Muted, pal.SurfaceHi, false)
		}

	case domain.PropInt:
		pill := fmt.Sprintf("◀  %d  ▶", IntValue(fld.Value))
		fg := pal.Cyan
		if focused {
			fg = pal.Amber
		}
		sc.DrawTruncated(x, y, w, pill, fg, rowBG, vt.AttrBold)

	case domain.PropColor:
		hexStr := strings.TrimSpace(domain.FormatValue(fld.Value))
		swCol := render.Hex(hexStr)
		cx := x
		if !swCol.IsDefault() {
			cx = sc.DrawText(cx, y, 3, "██ ", swCol, rowBG, 0)
		}
		sc.DrawTruncated(cx, y, x+w-cx, hexStr, pal.Text, rowBG, vt.AttrBold)

	case domain.PropRef:
		lbl := refLabel(s, fld.TargetKind, domain.FormatValue(fld.Value))
		rIcon, rColName := styleFor(s, fld.TargetKind)
		rCol := pal.SemanticColor(rColName)
		bg, fg := pal.SurfaceHi, rCol
		if focused {
			bg, fg = rCol, pal.Bg
		}
		sc.DrawBadge(x, y, x+w, rIcon+" "+lbl+" ▾", fg, bg, true)

	case domain.PropMultiEnum, domain.PropTags:
		selected := map[string]bool{}
		vals := domain.Strings(fld.Value)
		for _, v := range vals {
			selected[v] = true
		}
		opts := fld.Options
		if len(opts) == 0 {
			opts = vals
		}
		if len(opts) == 0 {
			sc.DrawTruncated(x, y, w, "[ none selected ▾ ]", pal.Muted, rowBG, vt.AttrItalic)
			return
		}
		cx := x
		for _, opt := range opts {
			if cx >= x+w-4 {
				break
			}
			if selected[opt] {
				cx = sc.DrawBadge(cx, y, x+w, "✓ "+opt, pal.Bg, pal.Emerald, true) + 1
			} else {
				cx = sc.DrawBadge(cx, y, x+w, "· "+opt, pal.Muted, pal.SurfaceHi, false) + 1
			}
		}

	case domain.PropEnum:
		cur := strings.TrimSpace(domain.FormatValue(fld.Value))
		if enumStyle == "multiselect" {
			sel := map[string]bool{}
			for _, v := range domain.Strings(fld.Value) {
				sel[v] = true
			}
			cx := x
			for _, opt := range fld.Options {
				if cx >= x+w-4 {
					break
				}
				if sel[opt] {
					cx = sc.DrawBadge(cx, y, x+w, "✓ "+opt, pal.Bg, pal.Emerald, true) + 1
				} else {
					cx = sc.DrawBadge(cx, y, x+w, "· "+opt, pal.Muted, pal.SurfaceHi, false) + 1
				}
			}
			return
		}
		if enumStyle == "dropdown" || len(fld.Options) > 6 || len(fld.Options) == 0 {
			lbl := cur
			if lbl == "" {
				lbl = "(choose)"
			}
			bg, fg := pal.SurfaceHi, pal.Amber
			if focused {
				bg, fg = pal.Amber, pal.Bg
			}
			sc.DrawBadge(x, y, x+w, lbl+" ▾", fg, bg, true)
			return
		}
		cx := x
		for _, opt := range fld.Options {
			if cx >= x+w-4 {
				break
			}
			if opt == cur {
				cx = sc.DrawBadge(cx, y, x+w, "● "+opt, pal.Bg, pal.Accent, true) + 1
			} else {
				cx = sc.DrawBadge(cx, y, x+w, "○ "+opt, pal.Muted, pal.SurfaceHi, false) + 1
			}
		}

	default:
		valStr := domain.FormatValue(fld.Value)
		if valStr == "" {
			sc.DrawTruncated(x, y, w, "— (enter to edit)", pal.Muted, rowBG, vt.AttrItalic)
		} else {
			composer.DrawCompactRichLine(sc, x, y, w, valStr, pal.Text, pal.Muted, rowBG, 0, pal, pills)
		}
	}
}

func styleFor(s page.Snapshot, kind string) (icon, color string) {
	if s == nil {
		return "◆", "cyan"
	}
	return s.Style(kind)
}

func enumWidgetMode(s page.Snapshot) string {
	if s == nil {
		return "radio"
	}
	if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: "ui.enum_widget"}); ok {
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("value"))) {
		case "dropdown":
			return "dropdown"
		case "multiselect":
			return "multiselect"
		case "radio":
			return "radio"
		}
	}
	return "radio"
}

func refLabel(s page.Snapshot, targetKind, id string) string {
	if strings.TrimSpace(id) == "" {
		return "(none)"
	}
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: targetKind, ID: id}); ok {
			return rec.Title()
		}
	}
	return id
}

func effectiveLabelProp(s page.Snapshot, kind string) string {
	if s != nil {
		for _, sc := range s.Schemas() {
			if sc.Kind == kind {
				return sc.EffectiveLabelProp()
			}
		}
	}
	return domain.NounSchema{Kind: kind}.EffectiveLabelProp()
}

func referenceLabel(s page.Snapshot, kind, id string) string {
	if id == "" {
		return ""
	}
	if s != nil {
		if target, ok := s.Record(domain.Ref{Kind: kind, ID: id}); ok {
			label, _, _ := strings.Cut(strings.TrimSpace(target.Label(effectiveLabelProp(s, kind))), "\n")
			return render.Truncate(strings.TrimSpace(label), 96)
		}
	}
	return id
}

package cards

import (
	"cmp"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// PreviewHeight is the fixed height of the column-aligned bottom detail strip.
const PreviewHeight = 3

// PreviewField is one fixed-slot Label/Value pair in the bottom preview strip.
type PreviewField struct{ Label, Value, Color, Link string }

// PreviewFields returns 4 fixed-order preview fields so columns never shift between cards.
func PreviewFields(s page.Snapshot, targetKind string, it Entry, linkURI string) []PreviewField {
	kindLabel := cmp.Or(domain.HumanName(targetKind), "Record")
	if it.ID == "" {
		return []PreviewField{
			{Label: "Action", Value: "Clear reference", Color: "muted"},
			{Label: "Target", Value: kindLabel, Color: "text"},
			{Label: "Effect", Value: "Removes current value", Color: "dim"},
			{Label: "Scope", Value: "Optional field", Color: "dim"},
		}
	}
	if sc, ok := SchemaFor(s, targetKind); ok {
		if rec, found := RecordFor(s, targetKind, it); found {
			if props := previewPropSpecs(sc); len(props) > 0 {
				out := make([]PreviewField, 0, len(props))
				for _, ps := range props {
					val, col := strings.TrimSpace(s.Text(rec, ps.Name)), "text"
					if val == "" {
						val, col = "—", "muted"
					} else if ps.Type == domain.PropEnum {
						col = cmp.Or(it.Color, "cyan")
					}
					out = append(out, PreviewField{Label: cmp.Or(strings.TrimSpace(ps.Label), domain.HumanName(ps.Name)), Value: val, Color: col})
				}
				return out
			}
		}
	}
	return []PreviewField{
		{Label: "Title", Value: cmp.Or(strings.TrimSpace(it.Label), "—"), Color: "text"},
		{Label: "Status", Value: cmp.Or(strings.TrimSpace(it.Badge), "—"), Color: cmp.Or(it.Color, "cyan")},
		{Label: "Details", Value: cmp.Or(strings.TrimSpace(it.Detail), "—"), Color: "dim", Link: linkURI},
		{Label: "Kind", Value: kindLabel, Color: "dim"},
	}
}

func previewPropSpecs(sc domain.NounSchema) []domain.PropertySpec {
	skip := map[string]bool{sc.EffectiveLabelProp(): true, "id": true, "archived": true, "starred": true, "pinned": true, "marked": true}
	var out []domain.PropertySpec
	seen := map[string]bool{}
	add := func(name string) {
		if skip[name] || seen[name] || len(out) >= 4 {
			return
		}
		if ps, ok := sc.PropertySpec(name); ok {
			seen[name] = true
			out = append(out, ps)
		}
	}
	for _, col := range sc.Columns {
		add(col)
	}
	for _, ps := range sc.Properties {
		add(ps.Name)
	}
	return out
}

// DrawPreview paints the fixed-height, strictly column-aligned bottom detail strip.
func DrawPreview(sc *render.Screen, r render.Rect, pal render.Palette, s page.Snapshot, targetKind string, it Entry, hasItem bool, linkURI string) {
	if r.W < 8 || r.H < PreviewHeight {
		return
	}
	sc.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	sc.DrawHLine(r.X, r.Y, r.W, pal.Border, pal.Surface)
	head, headFG := " No selection ", pal.Muted
	if hasItem {
		icon := "◈"
		if scSchema, ok := SchemaFor(s, targetKind); ok && strings.TrimSpace(scSchema.Icon) != "" {
			icon = strings.TrimSpace(scSchema.Icon)
		}
		if it.ID == "" {
			icon, headFG = "⊘", pal.TextDim
		} else {
			headFG = pal.Accent
		}
		head = " " + icon + " " + render.Truncate(cmp.Or(it.Label, "(none)"), max(8, r.W-8)) + " "
	}
	sc.DrawTruncated(r.X+1, r.Y, max(1, r.W-2), head, headFG, pal.Surface, vt.AttrBold)
	if !hasItem {
		return
	}
	fields, cols, colGap := PreviewFields(s, targetKind, it, linkURI), 1, 3
	if r.W >= 56 {
		cols = 2
	}
	colW := r.W
	if cols == 2 {
		colW = max(12, (r.W-colGap)/2)
	}
	labelW := min(12, max(6, colW/3))
	valOffset, valW := labelW+1, max(4, colW-labelW-1)
	for i := 0; i < len(fields) && i < cols*2; i++ {
		fx, fy, f := r.X+(i%cols)*(colW+colGap), r.Y+1+i/cols, fields[i]
		if fy >= r.Y+r.H {
			break
		}
		sc.DrawTruncated(fx, fy, labelW, f.Label, pal.Muted, pal.Surface, 0)
		valFG, valAttr := pal.SemanticColor(cmp.Or(f.Color, "text")), vt.Attr(0)
		if f.Link != "" && f.Value != "—" {
			valFG, valAttr = pal.Sky, vt.AttrUnderline
		}
		sc.DrawTruncated(fx+valOffset, fy, valW, f.Value, valFG, pal.Surface, valAttr)
		if f.Link != "" && f.Value != "—" {
			if w := min(valW, runewidth.StringWidth(f.Value)); w > 0 {
				sc.SetLinkRange(fx+valOffset, fx+valOffset+w, fy, vt.Link{URI: f.Link})
			}
		}
	}
}

// FooterOpts configures the bottom hint + clickable action button bar.
type FooterOpts struct {
	Insert, HasFacets, HasSelection, CanEdit, CanClear, FallbackNew bool
	NewHitKind, NewHitID, StartPrefix                               string
}

// DrawFooter paints left key hints (zero hardcoded keys) and right clickable action pills.
func DrawFooter(sc *render.Screen, r render.Rect, pal render.Palette, s page.Snapshot, opts FooterOpts) {
	if r.W < 4 || r.H < 1 {
		return
	}
	sc.FillRect(r, ' ', pal.Muted, pal.Surface, 0)
	type btn struct {
		label, kind, id string
		fg, bg          vt.Color
	}
	var btns []btn
	if opts.FallbackNew {
		btns = append(btns, btn{"+ New", opts.NewHitKind, opts.NewHitID, pal.Bg, pal.Emerald})
	}
	if opts.CanClear {
		btns = append(btns, btn{"Clear", "action_clear", "clear", pal.Text, pal.SurfaceHi})
	}
	if opts.CanEdit {
		btns = append(btns, btn{"✎ Edit", crud.EditZone, "edit", pal.Bg, pal.Cyan})
	}
	okFG, okBG := pal.Bg, pal.Emerald
	if !opts.HasSelection {
		okFG, okBG = pal.Muted, pal.SurfaceHi
	}
	btns = append(btns, btn{"✓ OK", "action_ok", "confirm", okFG, okBG})

	rightX := r.X + r.W
	for i := len(btns) - 1; i >= 0; i-- {
		b := btns[i]
		bw := runewidth.StringWidth(b.label) + 2
		if rightX-bw < r.X {
			break
		}
		rightX -= bw
		sc.DrawBadgeHit(rightX, r.Y, rightX+bw, b.label, b.fg, b.bg, true, render.HitZone{Scope: "modal", Kind: b.kind, ID: b.id})
		rightX--
	}
	if avail := rightX - r.X; avail > 2 {
		sc.DrawTruncated(r.X, r.Y, avail, opts.StartPrefix+footerHint(s, opts), pal.Muted, pal.Surface, 0)
	}
}

func footerHint(s page.Snapshot, opts FooterOpts) string {
	if opts.Insert {
		return page.FormatKeyHint(s, " · ", page.KeyHint{Label: "SEARCH"}, page.KeyHint{Key: "enter/esc", Label: "grid"})
	}
	searchKey := cmp.Or(page.KeyForMode(s, "ui.page.command", "minor.trait.filter_bar"), "/")
	hints := []page.KeyHint{{Key: "h/j/k/l", Label: "move"}}
	if opts.HasFacets {
		hints = append(hints, page.KeyHint{Key: "tab", Label: "facet"})
	}
	return page.FormatKeyHint(s, " · ", append(hints,
		page.KeyHint{Key: searchKey, Label: "search"},
		page.KeyHint{Key: "enter", Label: "select"},
		page.KeyHint{Key: "esc", Label: "close"},
	)...)
}

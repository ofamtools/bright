package app

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page/picker"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func (a *App) recordTimeOverlayProp() string {
	return strings.TrimSpace(a.ui.settingValue(domain.RecordTimePropSetting, ""))
}

func (a *App) recordTimeOverlayFormat() string {
	if a.ui.settingValue(domain.RecordTimeFormatSetting, domain.RecordTimeFormatRelative) == domain.RecordTimeFormatAbsolute {
		return domain.RecordTimeFormatAbsolute
	}
	return domain.RecordTimeFormatRelative
}

func (a *App) recordTimeOverlayBadge(pal render.Palette) (topBadge, bool) {
	prop := a.recordTimeOverlayProp()
	if prop == "" {
		return topBadge{}, false
	}
	label := domain.RecordTimePropLabel(prop, a.nounSchemas())
	fmtTag := "rel"
	if a.recordTimeOverlayFormat() == domain.RecordTimeFormatAbsolute {
		zone, _ := time.Now().Local().Zone()
		fmtTag = cmp.Or(zone, "local")
	}
	return topBadge{
		label: fmt.Sprintf("◷ %s · %s", label, fmtTag),
		id:    "time_overlay",
		fg:    pal.Bg,
		bg:    pal.Sky,
	}, true
}

func (a *App) openRecordTimeOverlayPicker(rec domain.Record, hasRec bool) {
	curProp := a.recordTimeOverlayProp()
	curFmt := a.recordTimeOverlayFormat()
	now := time.Now()
	zone, _ := now.Local().Zone()
	zone = cmp.Or(zone, "local")

	var schema domain.NounSchema
	hasSchema := false
	if hasRec {
		for _, sc := range a.nounSchemas() {
			if sc.Kind == rec.Kind {
				schema = sc
				hasSchema = true
				break
			}
		}
	}

	props := domain.RecordDateTimeProps(schema, hasSchema)
	items := make([]picker.Item, 0, len(props)+2)

	// 1. Off option
	offBadge, offColor := "hide", "muted"
	if curProp == "" {
		offBadge, offColor = "active", "emerald"
	}
	items = append(items, picker.Item{
		ID:     "prop:off",
		Label:  "Off — Hide time overlay",
		Badge:  offBadge,
		Detail: "Do not overlay timestamps on record views",
		Color:  offColor,
	})

	// 2. Format toggle (relative vs local timezone)
	if curFmt == domain.RecordTimeFormatRelative {
		items = append(items, picker.Item{
			ID:     "format:absolute",
			Label:  fmt.Sprintf("Switch format -> Local time (%s)", zone),
			Badge:  "format",
			Detail: "Currently relative (e.g. 5m ago); switch to absolute time in " + zone,
			Color:  "cyan",
		})
	} else {
		items = append(items, picker.Item{
			ID:     "format:relative",
			Label:  "Switch format -> Relative time",
			Badge:  "format",
			Detail: fmt.Sprintf("Currently local time (%s); switch to relative age (e.g. 5m ago)", zone),
			Color:  "cyan",
		})
	}

	// 3. DateTime props: standard updatedAt / createdAt + focused noun's DateTime schema props
	for _, ps := range props {
		label := cmp.Or(ps.Label, domain.HumanName(ps.Name), ps.Name)
		badge := "standard"
		color := "sky"
		if ps.Name != "updatedAt" && ps.Name != "createdAt" && hasRec {
			badge = rec.Kind
			color = "violet"
		}
		if ps.Name == curProp {
			badge = "active"
			color = "emerald"
		}
		detail := ps.Description
		if hasRec {
			if ts, ok := domain.RecordDateTime(rec, ps.Name); ok {
				rel := domain.FormatRecordTime(ts, now, domain.RecordTimeFormatRelative, 0)
				abs := domain.FormatRecordTime(ts, now, domain.RecordTimeFormatAbsolute, 0)
				detail = rel + " · " + abs
			} else if detail != "" {
				detail += " (unset on focused record)"
			} else {
				detail = "unset on focused record"
			}
		} else if detail == "" {
			detail = "Overlay " + label + " on records across this page"
		}
		items = append(items, picker.Item{
			ID:     "prop:" + ps.Name,
			Label:  label,
			Badge:  badge,
			Detail: detail,
			Color:  color,
		})
	}

	title := "Record Time Overlay"
	if hasRec {
		title += " · " + rec.Kind
	}
	hint := "Current: Off · overlays rightmost edge of every record on the page"
	if curProp != "" {
		modeName := "relative"
		if curFmt == domain.RecordTimeFormatAbsolute {
			modeName = "local " + zone
		}
		hint = fmt.Sprintf("Current: %s (%s) · overlays rightmost edge of every record", domain.RecordTimePropLabel(curProp, a.nounSchemas()), modeName)
	}

	a.openPicker(title, hint, items, func(it picker.Item) {
		switch {
		case it.ID == "prop:off":
			a.runAction("ui.time_overlay.pick", map[string]any{"prop": "off"})
		case strings.HasPrefix(it.ID, "format:"):
			nextFmt := strings.TrimPrefix(it.ID, "format:")
			a.runAction("ui.time_overlay.pick", map[string]any{"format": nextFmt})
			if curProp == "" {
				a.refreshCacheIfNeeded() // the picker reads the new format from it
				a.openRecordTimeOverlayPicker(rec, hasRec)
			}
		case strings.HasPrefix(it.ID, "prop:"):
			nextProp := strings.TrimPrefix(it.ID, "prop:")
			a.runAction("ui.time_overlay.pick", map[string]any{"prop": nextProp})
		}
	})
}

// drawRecordTimeOverlay paints the active datetime property right-aligned over the rightmost
// edge of every marked record container on the current page (leaving dot strips untouched).
func (a *App) drawRecordTimeOverlay(pal render.Palette) {
	prop := a.recordTimeOverlayProp()
	if prop == "" {
		return
	}
	slots := a.screen.RecordSlots()
	if len(slots) == 0 {
		return
	}
	format := a.recordTimeOverlayFormat()
	now := time.Now()
	sw, sh := a.screen.Size()

	// Deduplicate same (ref, y) keeping the outermost right edge so nested inline views
	// inside a full row paint once at the row container's rightmost edge.
	type refLine struct {
		ref domain.Ref
		y   int
	}
	dedup := make([]render.RecordSlot, 0, len(slots))
	byRefLine := make(map[refLine]int, len(slots))
	for _, sl := range slots {
		key := refLine{ref: sl.Record.Ref(), y: sl.Rect.Y}
		if idx, exists := byRefLine[key]; exists {
			if sl.Rect.X+sl.Rect.W > dedup[idx].Rect.X+dedup[idx].Rect.W {
				dedup[idx] = sl
			}
			continue
		}
		byRefLine[key] = len(dedup)
		dedup = append(dedup, sl)
	}

	type xSpan struct{ x0, x1 int }
	painted := make(map[int][]xSpan)
	overlaps := func(y, x0, x1 int) bool {
		for _, sp := range painted[y] {
			if x0 < sp.x1 && x1 > sp.x0 {
				return true
			}
		}
		return false
	}

	for _, sl := range dedup {
		y := sl.Rect.Y
		if y < 0 || y >= sh {
			continue
		}
		x0 := max(0, sl.Rect.X)
		x1 := min(sw, sl.Rect.X+sl.Rect.W)
		availW := x1 - x0
		if availW < 12 {
			continue
		}
		ts, ok := domain.RecordDateTime(sl.Record, prop)
		if !ok {
			continue
		}
		maxLabelW := max(6, min(availW/2, 22))
		text := domain.FormatRecordTime(ts, now, format, maxLabelW)
		if text == "" {
			continue
		}
		label := " " + text
		lw := runewidth.StringWidth(label)
		if lw <= 1 || lw >= availW-2 {
			continue
		}
		drawX := x1 - lw
		if overlaps(y, drawX, x1) {
			continue
		}
		bg := a.screen.CellAt(x1-1, y).BG
		if bg == vt.ColorDefault {
			bg = pal.Bg
		}
		fg := pal.TextDim
		var attrs vt.Attr
		if bg == pal.FocusBg {
			fg = pal.Cyan
			attrs = vt.AttrBold
		}
		a.screen.DrawText(drawX, y, lw, label, fg, bg, attrs)
		painted[y] = append(painted[y], xSpan{x0: drawX, x1: x1})
	}
}

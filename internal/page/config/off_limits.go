package config

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	offLimitsMark = "offlimits" // the kind of a click on the mark
	markWidth     = 12
)

// marksOffLimits is true for the tabs with programs and models.
func marksOffLimits(kind string) bool { return kind == "harness" || kind == "profile" }

func switchOffLimits(rec domain.Record) []page.Effect {
	return []page.Effect{page.Run{Action: "record.toggle_off_limits", Args: map[string]any{"kind": rec.Kind, "id": rec.ID}}}
}

// drawOffLimitsMark shows whether a program or a model may start, and returns where the rest of
// the row begins.
func drawOffLimitsMark(c page.Canvas, list domain.OffLimits, rec domain.Record, at render.Rect, bg vt.Color) int {
	text, col, attr := "○ allowed", c.Palette.Muted, vt.Attr(0)
	if list.Mark(rec) != "" {
		text, col, attr = "⊘ off limits", c.Palette.Rose, vt.AttrBold
	}
	c.Screen.DrawTruncated(at.X, at.Y, at.W, text, col, bg, attr)
	return at.X + at.W + 2
}

// offLimitsSummary puts first what blocks a record, or what is not known about it.
func offLimitsSummary(list domain.OffLimits, rec domain.Record, text string, spans []domain.Span) (string, []domain.Span) {
	first := ""
	if by := list.BlockedBy(rec); by != "" {
		first = "by “" + by + "” · "
	} else if missing := list.FactsMissing(rec); len(missing) > 0 {
		first = strings.Join(missing, " and ") + " not known, enter fills it in · "
	}
	return first + text, shiftSpans(spans, len([]rune(first)))
}

func programFacts(rec domain.Record) string {
	where := map[string]string{domain.OnlineYes: "runs online", domain.OnlineNo: "runs on this machine", domain.OnlineByModel: "online or not: by model"}[rec.StringProp("online")]
	return fmt.Sprintf("%s · %s · model=%s · %s", cmp.Or(rec.StringProp("brand"), "no brand"), cmp.Or(where, "online or not: not known"), cmp.Or(rec.StringProp("model"), "its own"), rec.StringProp("binary"))
}

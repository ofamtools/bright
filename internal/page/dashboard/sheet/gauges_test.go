package sheet

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

func TestGaugeColumnsBalancedForEightAndSixTiles(t *testing.T) {
	makeGauges := func(n int) []board.Gauge {
		out := make([]board.Gauge, n)
		for i := range out {
			out[i] = board.Gauge{Figure: "1", Label: "tile", Tone: "cyan", Share: -1}
		}
		return out
	}

	cases := []struct {
		name  string
		tiles int
		width int
		want  int
	}{
		{"8 tiles ultra-wide", 8, 220, 8},
		{"8 tiles wide 160 -> 4x2", 8, 160, 4},
		{"8 tiles standard 120 -> 4x2", 8, 120, 4},
		{"8 tiles narrow 80 -> 2x4", 8, 80, 2},
		{"6 tiles ultra-wide", 6, 170, 6},
		{"6 tiles standard 120 -> 3x2", 6, 120, 3},
		{"6 tiles narrow 80 -> 2x3", 6, 80, 2},
		{"4 tiles wide -> 4x1", 4, 120, 4},
		{"2 tiles narrow 42 -> 2x1", 2, 42, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := View{W: tc.width, H: 40, Hidden: true, Board: &board.Board{Gauges: makeGauges(tc.tiles)}}
			if got := v.gaugeColumns(); got != tc.want {
				t.Fatalf("gaugeColumns(tiles=%d, w=%d) = %d, want %d", tc.tiles, tc.width, got, tc.want)
			}
		})
	}
}

func TestGaugeLinkGlyphsAndPlusBigDigits(t *testing.T) {
	gauges := []board.Gauge{
		{Figure: "4+2", Label: "panes + subs", Detail: "4 live panes", Tone: "cyan", Share: -1, Page: "by_pane"},
		{Figure: "3", Label: "unread", Detail: "2 agents · 1 page", Tone: "gold", Share: -1, Section: board.Unread, Filter: board.All, Page: "feed"},
	}
	v := View{
		W: 120, H: 24, Hidden: true, BigDigits: true,
		Places: map[string]Place{}, Section: board.Unread,
		Board: &board.Board{
			Gauges:   gauges,
			Sections: []board.Section{{ID: board.Unread, Title: "Unread"}},
		},
	}.Arranged()

	_, lines := renderViewLines(v, 120, 24, true)
	band := strings.Join(lines[HeaderRows:HeaderRows+v.gaugeRows()], "\n")
	if !strings.ContainsAny(band, "█▀▄") {
		t.Fatalf("expected big digits for 4+2:\n%s", band)
	}
	if !strings.Contains(band, "panes + subs") || !strings.Contains(band, "4 live panes") {
		t.Errorf("expected full untruncated centered label and detail below big digits:\n%s", band)
	}
	if !strings.Contains(band, "↗") {
		t.Errorf("expected page link glyph ↗ in gauge band:\n%s", band)
	}
	if !strings.Contains(band, "↓") {
		t.Errorf("expected local section glyph ↓ in gauge band:\n%s", band)
	}
	// Verify label sits strictly below the 3-row big digits (row 4 inside tile, vs digits on rows 1..3).
	if !strings.Contains(lines[HeaderRows+4], "panes + subs") {
		t.Errorf("expected label below big digits on tile row 4, got row 4 = %q", lines[HeaderRows+4])
	}
}

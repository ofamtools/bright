package render

import "testing"

func TestAnEdgeStandsOutFromEveryBackground(t *testing.T) {
	pal := DefaultPalette()
	for _, bg := range []string{"#11111B", "#FFFFFF", "#F59E0B", "#7F7F7F"} {
		e := NewEdge(pal.Amber, pal.Magenta, Hex(bg), 0)
		for i := range 20 {
			if got := contrast(e.at(float64(i)/20), Hex(bg)); got < 2.6 {
				t.Errorf("on %s the contrast at %d of 20 is %.1f", bg, i, got)
			}
		}
	}
}

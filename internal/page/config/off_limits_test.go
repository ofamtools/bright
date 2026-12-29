package config

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestProgramsShowAndSwitchWhatIsOffLimits(t *testing.T) {
	s, p := world{byKind: map[string][]domain.Record{
		"setting": {{Kind: "setting", ID: domain.OffLimitsSetting, Props: map[string]any{"value": "brand:Anthropic"}}},
		"harness": {
			{Kind: "harness", ID: "claude", Props: map[string]any{"title": "Claude", "brand": "Anthropic", "online": "yes"}},
			{Kind: "harness", ID: "mine", Props: map[string]any{"title": "Mine"}},
		},
	}}, Spec().New()
	p.Do(Tab(8), s)
	screen := render.NewScreen(160, 20)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 160, H: 20}, Live: true}, s)
	text := screenText(screen, 160, 20)
	for _, want := range []string{"⊘ off limits  by “brand:Anthropic”", "○ allowed     brand and online not known"} {
		if !strings.Contains(text, want) {
			t.Errorf("the page does not say %q:\n%s", want, text)
		}
	}
	at := strings.Index(strings.Split(text, "\n")[rowsTop+1], "○")
	hit, _ := screen.HitAt(at+2, rowsTop+1)
	got := p.Do(page.Click{Kind: hit.Kind, ID: hit.ID, Index: hit.Index}, s)
	if run, ok := got[0].(page.Run); !ok || run.Action != "record.toggle_off_limits" || run.Args["id"] != "mine" {
		t.Errorf("a click on the mark does %+v", got)
	}
}

func screenText(screen *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		for x := range w {
			if c := screen.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

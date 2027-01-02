package sheet

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
)

func renderViewLines(v View, w, h int, live bool) (*render.Screen, []string) {
	scr, pal := render.NewScreen(w, h), render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	v.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: live}, drawSnapshot{})
	lines := make([]string, h)
	for y := range h {
		var b strings.Builder
		for x := range w {
			b.WriteRune(max(' ', scr.CellAt(x, y).Rune))
		}
		lines[y] = b.String()
	}
	return scr, lines
}

func TestScoreboardBigDigitsAndFallbacks(t *testing.T) {
	gauges := []board.Gauge{
		{Figure: "42", Label: "need you", Detail: "3 agents · 1 decision", Tone: "gold", Share: -1, Section: board.Agents, Filter: board.NeedsYou},
		{Figure: "75%", Label: "release 3/4", Detail: "build & sign", Tone: "cyan", Share: 75, Section: board.Flows, Filter: board.Active},
	}

	t.Run("big digits enabled on wide tile", func(t *testing.T) {
		v := View{
			W: 120, H: 24, Hidden: true, BigDigits: true,
			Places: map[string]Place{}, Section: board.Agents,
			Board: &board.Board{Gauges: gauges},
		}.Arranged()
		_, lines := renderViewLines(v, 120, 24, true)
		gaugeBand := strings.Join(lines[HeaderRows:HeaderRows+v.gaugeRows()], "\n")
		if !strings.ContainsAny(gaugeBand, "█▀▄") {
			t.Fatalf("expected 3-row half-block big digits in gauge band, got:\n%s", gaugeBand)
		}
		for _, want := range []string{"need you", "3 agents · 1 decision", "release 3/4", "build & sign", "▰"} {
			if !strings.Contains(gaugeBand, want) {
				t.Errorf("gauge band missing %q:\n%s", want, gaugeBand)
			}
		}
	})

	t.Run("opt-out disables big digits", func(t *testing.T) {
		v := View{
			W: 120, H: 24, Hidden: true, BigDigits: false,
			Places: map[string]Place{}, Section: board.Agents,
			Board: &board.Board{Gauges: gauges},
		}.Arranged()
		_, lines := renderViewLines(v, 120, 24, true)
		gaugeBand := strings.Join(lines[HeaderRows:HeaderRows+v.gaugeRows()], "\n")
		if strings.ContainsAny(gaugeBand, "█▀▄") {
			t.Fatalf("expected compact single-line figures when BigDigits=false, got:\n%s", gaugeBand)
		}
		if !strings.Contains(gaugeBand, "42") || !strings.Contains(gaugeBand, "75%") {
			t.Errorf("expected single-line figures 42 and 75%%:\n%s", gaugeBand)
		}
	})

	t.Run("narrow tile falls back cleanly to compact figure", func(t *testing.T) {
		// On a 42-wide sheet with 2 columns, each tile is 20 cols wide; "100%" has BigDigitsWidth=15,
		// so 20 < 15+10 triggers the compact single-line fallback without truncation.
		narrow := []board.Gauge{
			{Figure: "100%", Label: "release", Detail: "pushing", Tone: "emerald", Share: 100, Section: board.Flows, Filter: board.Active},
			{Figure: "100%", Label: "ready", Detail: "all set", Tone: "cyan", Share: -1, Section: board.Agents, Filter: board.All},
		}
		v := View{
			W: 42, H: 20, Hidden: true, BigDigits: true,
			Places: map[string]Place{}, Section: board.Flows,
			Board: &board.Board{Gauges: narrow},
		}.Arranged()
		_, lines := renderViewLines(v, 42, 20, true)
		gaugeBand := strings.Join(lines[HeaderRows:HeaderRows+v.gaugeRows()], "\n")
		if strings.ContainsAny(gaugeBand, "█▀▄") {
			t.Fatalf("expected narrow tile to fall back from big digits, got:\n%s", gaugeBand)
		}
		if !strings.Contains(gaugeBand, "100%") || !strings.Contains(gaugeBand, "release") {
			t.Errorf("narrow tile fallback missing figure/label:\n%s", gaugeBand)
		}
	})

	t.Run("vertical scroll clips big digits cleanly below header", func(t *testing.T) {
		v := View{
			W: 120, H: 24, Hidden: true, BigDigits: true, Scroll: 2,
			Places: map[string]Place{}, Section: board.Agents,
			Board: &board.Board{Gauges: gauges},
		}.Arranged()
		_, lines := renderViewLines(v, 120, 24, true)
		header := strings.Join(lines[:HeaderRows], "\n")
		if strings.ContainsAny(header, "█▀▄") {
			t.Fatalf("scrolled big digits bled into header rows:\n%s", header)
		}
	})
}

func TestActiveFlowsStripLayoutRenderingAndAutoCollapse(t *testing.T) {
	now := time.Unix(1000, 0)
	flows := []board.ActiveFlow{
		{
			Record:  domain.Record{Kind: "run", ID: "run-1"},
			Kind:    "release",
			Title:   "Ship v0.3.380",
			Branch:  "feat/dashboard",
			Step:    "Build and verify",
			Status:  "running",
			Done:    3,
			Total:   5,
			Elapsed: now.Add(-125 * time.Second),
			Tone:    "cyan",
		},
		{
			Record:  domain.Record{Kind: "run", ID: "run-2"},
			Kind:    "pipeline",
			Title:   "Nightly audit",
			Step:    "Awaiting approval",
			Status:  "waiting",
			Done:    1,
			Total:   3,
			Elapsed: now.Add(-45 * time.Second),
			Tone:    "amber",
		},
		{
			Record:  domain.Record{Kind: "queue_entry", ID: "qe-3"},
			Kind:    "release",
			Title:   "Queued cleanup",
			Branch:  "fix/cleanup",
			Step:    "queued for release",
			Status:  "queued",
			Elapsed: now.Add(-20 * time.Second),
			Tone:    "slate",
		},
	}
	sections := []board.Section{
		{ID: board.Agents, Title: "Agent tasks", Tone: "teal", Rows: []board.Row{{Title: "Agent one", Share: -1}}},
		{ID: board.Tasks, Title: "Tasks", Tone: "emerald", Rows: []board.Row{{Title: "Task one", Share: -1}}},
	}
	gauges := []board.Gauge{
		{Figure: "1", Label: "running", Detail: "in 1 pane", Tone: "cyan", Share: -1, Section: board.Agents},
	}

	t.Run("renders full-width below scoreboard with progress, overflow, hits, and cards pushed down cleanly", func(t *testing.T) {
		v := View{
			W: 120, H: 40, Hidden: true, BigDigits: true, ShowActiveFlows: true, ActiveFlowsMax: 2,
			Places: map[string]Place{}, Section: board.Agents,
			Board: &board.Board{Gauges: gauges, ActiveFlows: flows, Sections: sections},
		}.Arranged()

		if got, want := v.activeFlowsRows(), 2+3; got != want {
			t.Fatalf("activeFlowsRows() = %d, want %d", got, want)
		}
		wantCardY := v.gaugeRows() + v.activeFlowsRows() + 1
		if v.Cards[0].Y != wantCardY || v.Cards[1].Y != wantCardY {
			t.Fatalf("card Y positions = (%d, %d), want %d (no overlap with strip)", v.Cards[0].Y, v.Cards[1].Y, wantCardY)
		}

		scr, lines := renderViewLines(v, 120, 40, true)
		stripText := strings.Join(lines[HeaderRows+v.gaugeRows():HeaderRows+v.gaugeRows()+v.activeFlowsRows()], "\n")
		for _, want := range []string{
			"ACTIVE RELEASES & PIPELINES",
			"1 running",
			"+1 more",
			"●", "RELEASE", "Ship v0.3.380", "feat/dashboard", "▸ Build and verify", "3/5", "2m",
			"◐", "PIPELINE", "Nightly audit", "▸ Awaiting approval", "1/3", "45s",
		} {
			if !strings.Contains(stripText, want) {
				t.Errorf("active flows strip missing %q:\n%s", want, stripText)
			}
		}
		if strings.Contains(stripText, "Queued cleanup") {
			t.Errorf("3rd flow should be capped behind +1 more:\n%s", stripText)
		}

		// Verify clickable ZoneActiveFlow hits on both visible rows.
		row0Y := HeaderRows + v.gaugeRows() + 2
		hit0, ok0 := scr.HitAt(10, row0Y)
		if !ok0 || hit0.Kind != ZoneActiveFlow || hit0.ID != "run-1" || hit0.Index != 0 {
			t.Errorf("row 0 hit = (%+v, %v), want ZoneActiveFlow run-1 idx 0", hit0, ok0)
		}
		hit1, ok1 := scr.HitAt(10, row0Y+1)
		if !ok1 || hit1.Kind != ZoneActiveFlow || hit1.ID != "run-2" || hit1.Index != 1 {
			t.Errorf("row 1 hit = (%+v, %v), want ZoneActiveFlow run-2 idx 1", hit1, ok1)
		}

		// Verify keyboard stops include both active flow rows between gauges and cards.
		stops, _ := v.Stops(0)
		if len(stops) < 4 || stops[0].Section != StopGauge || stops[1].Section != StopActiveFlow || stops[2].Section != StopActiveFlow || stops[3].Section != 0 {
			t.Fatalf("unexpected stops layout: %+v", stops)
		}
	})

	t.Run("auto-collapses to 0 rows when idle or disabled", func(t *testing.T) {
		idle := View{
			W: 120, H: 40, Hidden: true, ShowActiveFlows: true, ActiveFlowsMax: 4,
			Places: map[string]Place{}, Section: board.Agents,
			Board: &board.Board{Gauges: gauges, Sections: sections},
		}.Arranged()
		if idle.activeFlowsRows() != 0 {
			t.Fatalf("idle activeFlowsRows() = %d, want 0", idle.activeFlowsRows())
		}
		if idle.Cards[0].Y != idle.gaugeRows()+1 {
			t.Fatalf("idle card Y = %d, want %d", idle.Cards[0].Y, idle.gaugeRows()+1)
		}

		disabled := View{
			W: 120, H: 40, Hidden: true, ShowActiveFlows: false, ActiveFlowsMax: 4,
			Places: map[string]Place{}, Section: board.Agents,
			Board: &board.Board{Gauges: gauges, ActiveFlows: flows, Sections: sections},
		}.Arranged()
		if disabled.activeFlowsRows() != 0 {
			t.Fatalf("disabled activeFlowsRows() = %d, want 0", disabled.activeFlowsRows())
		}
		_, lines := renderViewLines(disabled, 120, 40, true)
		if strings.Contains(strings.Join(lines, "\n"), "ACTIVE RELEASES & PIPELINES") {
			t.Fatalf("strip should not render when ShowActiveFlows=false")
		}
	})

	t.Run("max cap respects custom value", func(t *testing.T) {
		many := make([]board.ActiveFlow, 6)
		for i := range many {
			many[i] = board.ActiveFlow{
				Record: domain.Record{Kind: "run", ID: fmt.Sprintf("run-%d", i+1)},
				Kind:   "pipeline",
				Title:  fmt.Sprintf("Pipeline %d", i+1),
				Status: "running",
			}
		}
		v := View{
			W: 120, H: 40, Hidden: true, ShowActiveFlows: true, ActiveFlowsMax: 3,
			Board: &board.Board{ActiveFlows: many},
		}
		shown, overflow := v.ShownActiveFlows()
		if len(shown) != 3 || overflow != 3 {
			t.Fatalf("ShownActiveFlows() = (%d, %d), want (3, 3)", len(shown), overflow)
		}
	})
}

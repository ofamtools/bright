package dashboard

import (
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
)

func TestGaugeNavigationDirectPageLinksAndUnreadFallback(t *testing.T) {
	makePage := func(withUnreadSection bool) *Page {
		p := newPage()
		secs := []board.Section{{ID: board.Agents, Title: "Agent tasks"}}
		if withUnreadSection {
			secs = append([]board.Section{{ID: board.Unread, Title: "Unread"}}, secs...)
		}
		p.view.W, p.view.H = 140, 40
		p.view.Board = &board.Board{
			Gauges: []board.Gauge{
				{Figure: "3+1", Label: "panes + subs", Tone: "cyan", Share: -1, Page: "by_pane"},
				{Figure: "2", Label: "unread", Tone: "gold", Share: -1, Section: board.Unread, Filter: board.All, Page: "feed"},
				{Figure: "1", Label: "need you", Tone: "gold", Share: -1, Section: board.Agents, Filter: board.NeedsYou},
			},
			Sections: secs,
		}
		p.view = p.view.Arranged()
		return p
	}

	t.Run("click, activate, and open on page-linked gauge emit GoTo", func(t *testing.T) {
		p := makePage(true)
		eff := p.Do(page.Click{Kind: sheet.ZoneGauge, Index: 0}, viewSnap{})
		if len(eff) != 1 || eff[0] != (page.GoTo{Page: "by_pane"}) {
			t.Fatalf("click gauge 0 effects = %#v, want GoTo{by_pane}", eff)
		}

		p.view.OnGauges, p.view.Gauge = true, 0
		for _, cmd := range []string{"activate", "open"} {
			eff = p.Do(page.Command{Name: cmd}, viewSnap{})
			if len(eff) != 1 || eff[0] != (page.GoTo{Page: "by_pane"}) {
				t.Fatalf("%s on gauge 0 effects = %#v, want GoTo{by_pane}", cmd, eff)
			}
		}
	})

	t.Run("unread gauge jumps locally when Unread box is visible", func(t *testing.T) {
		p := makePage(true)
		p.view.Section = board.Agents
		eff := p.Do(page.Click{Kind: sheet.ZoneGauge, Index: 1}, viewSnap{})
		if len(eff) != 0 {
			t.Fatalf("expected local jump without GoTo, got %#v", eff)
		}
		if p.view.Section != board.Unread {
			t.Fatalf("focused section = %q, want %q", p.view.Section, board.Unread)
		}
	})

	t.Run("unread gauge falls back to feed page when Unread box is hidden", func(t *testing.T) {
		p := makePage(false)
		eff := p.Do(page.Click{Kind: sheet.ZoneGauge, Index: 1}, viewSnap{})
		if len(eff) != 1 || eff[0] != (page.GoTo{Page: "feed"}) {
			t.Fatalf("hidden unread click effects = %#v, want GoTo{feed}", eff)
		}
	})

	t.Run("legacy gauge focuses local section with filter", func(t *testing.T) {
		p := makePage(true)
		eff := p.Do(page.Click{Kind: sheet.ZoneGauge, Index: 2}, viewSnap{})
		if len(eff) != 0 {
			t.Fatalf("legacy gauge click effects = %#v, want nil", eff)
		}
		if p.view.Section != board.Agents || p.view.Places[board.Agents].Filter != board.NeedsYou {
			t.Fatalf("legacy gauge jumped to section=%q filter=%q", p.view.Section, p.view.Places[board.Agents].Filter)
		}
	})
}

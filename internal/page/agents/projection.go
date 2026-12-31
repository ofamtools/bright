package agents

import (
	"time"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/render"
)

// Work on a detached page. No rail selection, scroll or focus crosses to
// the worker. Only adopt results between frames so keys use the drawn list.
func (p *Page) refreshProjection(s page.Snapshot) {
	host, ok := page.Background(s)
	if !ok {
		return
	}
	p.previews.Swap()
	pal := render.DefaultPalette()
	if colors, ok := s.(interface{ ProjectionPalette() render.Palette }); ok {
		pal = colors.ProjectionPalette()
	}
	key := railRequest{task: p.task, closed: p.includeClosed, nested: nestedNavEnabled(s), search: s.Search(), palette: pal,
		minute: s.Now().Truncate(time.Minute).Unix(), version: page.Version(s), revision: host.ProjectionRevision()}
	if p.pendingRail != nil {
		select {
		case work := <-p.pendingRail:
			p.pendingRail = nil
			if key.sameView(work.rail) {
				p.rail, p.turnsByPane, p.hasMsgByPane, p.navLists = work.rail, work.turnsByPane, work.hasMsgByPane, work.navLists
				// Page shortcuts belong to the live host, not the worker.
				for palette, list := range p.navLists {
					items := panenav.BuildPageItems(s, "agents", palette)
					list.Items = append(list.Items, items...)
					list.SectionCounts[panenav.SecPages] = len(items)
					p.navLists[palette] = list
				}
			}
		default:
			return
		}
	}
	if p.turnsByPane != nil && key == p.rail {
		return
	}
	ready := make(chan *Page, 1)
	if host.BackgroundProjection(func(frozen page.Snapshot) {
		work := &Page{rail: key, navLists: map[render.Palette]panenav.List{}}
		work.turnsByPane = chronologicalTurns(frozen)
		work.hasMsgByPane = paneMessages(frozen)
		if key.hasRail() {
			opts := key.options(frozen)
			for _, palette := range []render.Palette{render.DefaultPalette(), pal} {
				if _, found := work.navLists[palette]; !found {
					work.navLists[palette] = panenav.Build(frozen, opts, palette)
				}
			}
		}
		ready <- work
	}) {
		p.pendingRail = ready
	}
}

type railRequest struct {
	task, search, revision string
	closed, nested         bool
	palette                render.Palette
	minute, version        int64
}

type chatPreview struct {
	pane, task, harness string
	width               int
	palette             render.Palette
}

func (p *Page) chatLines(pane page.Pane, width int, pal render.Palette, s page.Snapshot) ([]nfLine, bool) {
	if _, ok := page.Background(s); !ok {
		return p.buildNoiseFreeLines(pane, width, pal, s), true
	}
	if p.turnsByPane == nil {
		return nil, false
	}
	turns := p.turnsByPane[pane.Record.ID]
	key := chatPreview{pane.Record.ID, pane.Task, pane.Record.StringProp("harness"), width, pal}
	return p.previews.Read(s, key, p.rail.snapshotVersion(), uint64(s.Now().Truncate(time.Minute).Unix()), func(frozen page.Snapshot) []nfLine {
		return formatChat(pane, width, pal, frozen, turns)
	})
}

func (r railRequest) sameView(other railRequest) bool {
	return r.task == other.task && r.closed == other.closed && r.search == other.search && r.nested == other.nested
}
func (r railRequest) hasRail() bool { return r.nested }
func (r railRequest) options(s page.Snapshot) panenav.Options {
	return panenav.Options{TaskFilter: r.task, IncludeClosed: r.closed, StablePanes: s.Flag("ui.by_pane_stable_panes", true)}
}

func (r railRequest) snapshotVersion() int64 { return r.version }

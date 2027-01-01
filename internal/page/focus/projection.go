package focus

import (
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

// The host freezes its window and wakes it after the callback returns.
// Snapshots without a running window use the same projection inline.
type projector interface {
	BackgroundProjection(func(page.Snapshot)) bool
}

// Take new rows only between pictures. An action and its Facts always use
// the rows the owner saw, even if the next reading is already waiting.
func (p *Page) swap(s page.Snapshot) {
	p.swapping = true
	p.host.Refresh(s)
	p.swapping = false
	p.restore(s)
}

// A show or resume can arrive before its rows, including on first open.
func (p *Page) restore(s page.Snapshot) {
	if p.pending != nil {
		return
	}
	if raw := p.resume; raw != nil {
		p.resume = nil
		p.host.Resume(raw, s)
	}
	if p.show.IsZero() {
		return
	}
	i := slices.IndexFunc(p.matches, func(it item) bool { return it.record.Ref() == p.show })
	if i >= 0 {
		if at := i / p.size; at != p.shownPage {
			p.turnTo(at)
			p.host.Refresh(s)
			if p.pending != nil {
				return
			}
		}
		p.host.Focus(rowKey(p.matches[i]))
	}
	p.show = domain.Ref{}
}

func (p *Page) refreshProjection(s page.Snapshot) {
	if p.size == 0 {
		p.size = 1
	}
	source := p.source(s)
	size := pageSize(s)
	key := fmt.Sprintf("%s|%d|%d|%d|%s|%d", source, size, p.contentW(),
		page.Version(s, "turn", "view"), s.Now().Local().Format(domain.DateISO), dotstrip.SubagentStamp(s))
	// One flight, no queue of obsolete searches. A completed reading for
	// the same request may be shown during a stream of writes. If its data
	// already changed, the next reading starts immediately.
	if p.pending != nil {
		if !p.swapping {
			return
		}
		select {
		case done := <-p.pending:
			p.pending = nil
			if done.criteria == p.criteria && done.requested == p.pageAt {
				p.install(done)
			}
		default:
			return
		}
	}
	if key == p.projection && p.pageAt == p.shownPage && p.dotVersion == page.Version(s, p.dotNouns...) {
		if p.reset {
			p.host.Reset()
			p.reset = false
		}
		return
	}
	// The worker owns an independent page. Only the immutable matches may be
	// shared, for example when turning a page or resizing the terminal.
	work := &Page{projection: key, criteria: p.criteria, filter: p.filter, width: p.width,
		requested: p.pageAt, pageAt: p.pageAt, size: size, sourceStamp: p.sourceStamp,
		matches: p.matches, workspaceEmpty: p.workspaceEmpty}
	if bg, ok := s.(projector); ok {
		ready := make(chan *Page, 1)
		if bg.BackgroundProjection(func(frozen page.Snapshot) {
			work.project(frozen, source)
			ready <- work
		}) {
			p.pending = ready
			return
		}
	}
	work.project(s, source)
	p.install(work)
}

func (p *Page) project(s page.Snapshot, source string) {
	p.refreshMatches(s, source)
	p.count(s)
	start := p.pageAt * p.size
	p.visible = p.matches[start : start+min(p.size, len(p.matches)-start)]
	p.ruler = render.NewScreen(1, 1)
	p.views = make([]string, len(p.visible))
	for i, it := range p.visible {
		sub := subagentRows(it, s)
		p.totalLines += height(p.visible, i, i == 0) + sub
		st := startsTask(p.visible, i, i == 0)
		h := 1 + sub
		if st {
			h++
		}
		fields := p.rowValues(it, st, s)
		p.lines = append(p.lines, declarative.Line{Key: rowKey(it), Section: it.section, Heading: true, Height: h, Record: it.record,
			Values: func() []value.Field { return fields }})
	}
	p.dotNouns = []string{"view", "noun"}
	if deps, ok := s.(interface{ DotNouns() []string }); ok {
		if nouns := deps.DotNouns(); nouns == nil || len(nouns) > 0 {
			p.dotNouns = nouns
		}
	}
	p.dotVersion = page.Version(s, p.dotNouns...)
}

func (p *Page) install(done *Page) {
	if p.reset {
		p.host.Reset()
		p.reset = false
	}
	p.generation++
	p.totalLines = done.totalLines
	p.projection, p.sourceStamp = done.projection, done.sourceStamp
	p.pageAt, p.shownPage, p.size = done.pageAt, done.pageAt, done.size
	p.matches, p.visible, p.workspaceEmpty = done.matches, done.visible, done.workspaceEmpty
	p.lines, p.views, p.dots = done.lines, done.views, done.dots
	p.dotNouns, p.dotVersion = done.dotNouns, done.dotVersion
	p.unreadCount, p.serviceCount = done.unreadCount, done.serviceCount
	p.todayCount, p.decisionCount = done.todayCount, done.decisionCount
}

// dotSnapshot lets measurement and painting share the same right-alignment
// code. The paint callback keeps the result, never the worker snapshot.
type dotSnapshot struct {
	dots []domain.DotSpec
	opts render.DotRenderOptions
}

func (d dotSnapshot) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return d.dots, d.opts
}

func paintDots(rec domain.Record, left, right int, dots []domain.DotSpec, opts render.DotRenderOptions) declarative.Painter {
	return func(at declarative.Place) {
		strip, style := dots, opts
		if live, ok := at.Snapshot.(interface {
			ProjectedDots(domain.Record, []domain.DotSpec, render.DotRenderOptions) ([]domain.DotSpec, render.DotRenderOptions)
		}); ok {
			strip, style = live.ProjectedDots(rec, dots, opts)
		}
		page.DrawRightDots(at.Canvas.Screen, at.Rect.X+left, at.Rect.X+at.Rect.W-right, at.Rect.Y, rec, at.Back, at.Canvas.Palette,
			dotSnapshot{dots: strip, opts: style})
	}
}

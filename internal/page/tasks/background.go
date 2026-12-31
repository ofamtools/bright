package tasks

import (
	"maps"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/value"
)

type taskProjector interface {
	ProjectsInBackground() bool
	BackgroundProjection(func(page.Snapshot)) bool
	ProjectionRevision() string
}

func projectionHost(s page.Snapshot) taskProjector {
	if h, ok := s.(taskProjector); ok && h.ProjectsInBackground() {
		return h
	}
	return nil
}

// taskSource names the records behind a projection. The hub is also used
// for arbitrary linked nouns. taskReads tracks their schema membership.
type taskSource struct {
	data            taskStamp
	panes, revision string
	turns           int64
	screen          outlineStamp
	covered         bool
}

func (k taskSource) sameOverlay(other taskSource) bool { return k.revision == other.revision }

// A running agent may publish another turn on every frame. Let the last
// complete conversation through while asking for the next one immediately.
func (k taskSource) matches(other taskSource) bool {
	k.turns = other.turns
	return k == other
}

func (k outlineStamp) controls() outlineStamp {
	k.data, k.hub, k.active = taskStamp{}, 0, 0
	k.folding = false // the source already includes search and the folding setting
	return k
}

func (m *hubMemo) source(s page.Snapshot, h taskProjector, screen outlineStamp, covered bool) taskSource {
	return taskSource{screen: screen.controls(), covered: covered, data: m.reads.stamp(s), panes: paneStamp(s),
		revision: h.ProjectionRevision(), turns: page.Version(s, "turn")}
}

// The index and groups are immutable. A turn update can reuse them, but
// never the mutable strip or view caches used by the foreground renderer.
func (m *hubMemo) forProjection(reuse bool) hubMemo {
	if !reuse {
		return hubMemo{gen: m.gen, rows: m.rows}
	}
	next := *m
	next.projected = false
	next.strips, next.viewCache = map[string]view.Bound{}, view.Cache{}
	return next
}

func (b *board) forProjection() *board {
	next := *b
	next.collapsed = maps.Clone(b.collapsed)
	next.expanded = maps.Clone(b.expanded)
	next.scopeHeld = maps.Clone(b.scopeHeld)
	next.editBuf = nil // editing always lays out live
	return &next
}

func (v *activeView) forProjection() activeView {
	next := *v
	next.created, next.seen = maps.Clone(v.created), maps.Clone(v.seen)
	return next
}

func (p *Page) forProjection(reuse bool) *Page {
	return &Page{
		b: p.b.forProjection(), index: p.index.forProjection(reuse), modal: p.modal,
		activeListID: p.activeListID, modalScoped: p.modalScoped, revealedID: p.revealedID,
		view: p.view, todayOnly: p.todayOnly, todayDate: p.todayDate, todayView: p.todayView,
		screens: p.screens, active: p.active.forProjection(), activeKey: p.activeKey, activeRevision: p.activeRevision,
		drawerOpen: p.drawerOpen, hubFocus: p.hubFocus, dockFocus: p.dockFocus, listsFocus: p.listsFocus,
		notesExpanded: maps.Clone(p.notesExpanded), notesRevision: p.notesRevision,
	}
}

// project starts at most one job. A change while it runs needs no queue:
// the next settle sees the newest inputs and drops obsolete completions.
func (p *Page) project(in page.Settle, s page.Snapshot) {
	host := projectionHost(s)
	if host == nil {
		return
	}
	key := p.index.source(s, host, p.outlineStamp(s), in.Covered)
	if p.pending != nil {
		select {
		case next := <-p.pending:
			p.pending = nil
			if p.requested.matches(key) {
				p.publish(next, p.requested, in.Covered, s)
				if p.pendingReveal != nil {
					p.react(p.pendingReveal, s)
					p.pendingReveal = nil
				}
			}
		default:
			return
		}
	}
	if p.published == key {
		return
	}
	next := p.forProjection(p.published.sameOverlay(key))
	done := make(chan *Page, 1)
	size, palette := p.layouts[1].lastKey().geometry()
	selected := p.selectedID()
	if host.BackgroundProjection(func(frozen page.Snapshot) {
		next.prepare(frozen, selected, in.Covered, size, palette)
		done <- next
	}) {
		p.pending, p.requested = done, key
		p.pendingActive = p.activeRevision
	}
}

func (k layoutStamp) geometry() (value.Size, render.Palette) { return k.size, k.pal }
func (m *projection[K, V]) last() V                          { return m.value }
func (m *projection[K, V]) lastKey() K                       { return m.key }

func (p *Page) selectedID() string {
	if p.b.isEditing() {
		return p.b.editingID()
	}
	rows := p.folded.last().rows()
	if len(rows) != 0 {
		return rows[p.at(len(rows))].ID
	}
	return ""
}

// prepare uses only a worker-owned page and the host's frozen snapshot.
// Warm both palette slots at the last drawn size. A resize or cursor move
// during the read still goes through the ordinary layout stamp.
func (p *Page) prepare(s page.Snapshot, selected string, covered bool, size value.Size, pal render.Palette) {
	idx := p.index.of(s)
	p.forest.of(s)
	p.b.selectByID(p.visible(s), selected)
	if !p.modal {
		p.followActive(covered, s)
		p.heading(s, idx)
		p.listsEntries(s)
	}
	fv := p.foldView(s)
	if covered && !p.modal && !p.twoScreens(s) {
		p.coveredSettle.read(p.outlineStamp(s), func() taskFoldView {
			return p.foldViewFor(filterTasksByScope(allTasks(s), s, "", nil), true, s)
		})
		fv = p.coveredDraw.read(p.outlineStamp(s), func() taskFoldView {
			return p.foldViewFor(p.headings.last().all, true, s)
		})
	}
	if size.W > 0 && size.H > 0 && !p.b.isEditing() {
		cur := p.at(len(fv.rows()))
		p.layOut(size, fv, cur, covered, render.Palette{}, s)
		p.layOut(size, fv, cur, covered, pal, s)
	}
}

// A cold page has nothing to keep drawing yet. Explicit navigation, restored
// state and editing can supply an outline before the first hub is ready.
func (p *Page) cold() bool {
	return p.pending != nil && p.published == (taskSource{}) && !p.folded.ready() && !p.b.isEditing()
}

func (m *projection[K, V]) ready() bool { return m.valid }

func (m *hubMemo) publish() { m.projected = true }

// Only derived data crosses back to the live page. In particular the cursor,
// editor, active list and hub pagers belong to the UI even during a read.
func (p *Page) publish(next *Page, key taskSource, covered bool, s page.Snapshot) {
	selected := p.selectedID()
	p.index, p.published = next.index, key
	p.index.publish()
	p.forest, p.days, p.sidebar = next.forest, next.days, next.sidebar
	if p.pendingActive != p.activeRevision {
		if !covered && selected != "" {
			p.b.selectByID(p.visible(s), selected)
		}
		return
	}
	p.active, p.activeRevision, p.activeKey = next.active, next.activeRevision, next.activeKey
	p.folded, p.headings, p.layouts = next.folded, next.headings, next.layouts
	p.coveredSettle, p.coveredDraw = next.coveredSettle, next.coveredDraw
	if !covered && selected != "" {
		p.b.selectByID(p.folded.last().rows(), selected)
	}
}

package feed

import (
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
)

type feedRequest struct {
	filter                 turnFilter
	taskOnly               bool
	task, search, revision string
	version                int64
}

// Read the filters and reply target on the UI. The worker has its own
// composer and groups and sees only the published window. Offset changes
// pick another card from those groups immediately, without another scan.
func (p *Page) refreshProjection(s page.Snapshot) {
	host, ok := page.Background(s)
	if !ok {
		return
	}
	p.previews.Swap()
	key := feedRequest{filter: p.filterFor(s), taskOnly: p.taskOnly, task: p.composer.Task(), search: s.Search(), revision: host.ProjectionRevision(), version: page.Version(s)}
	if p.pending != nil {
		select {
		case work := <-p.pending:
			p.pending = nil
			if key.sameView(work.request) {
				p.request, p.groups, p.openQuestions = work.request, work.groups, work.openQuestions
				p.cachedSignals, p.sigData, p.signalKey, p.reading = work.cachedSignals, work.cachedSignals, work.signalKey, work.reading
				p.restoreSelection(s)
			}
		default:
			return
		}
	}
	if p.request == key && p.signalKey != "" {
		return
	}
	work := key.worker(maps.Clone(p.paneTurnIdx))
	reply, _ := s.Replying()
	ready := make(chan *Page, 1)
	if host.BackgroundProjection(func(frozen page.Snapshot) {
		work.groups.update(key.turnFilter(), frozen)
		work.groups.cards(work.paneTurnIdx, reply, func(id string, group []domain.Record) int {
			if !reply.IsZero() {
				if at := slices.IndexFunc(group, func(tr domain.Record) bool { return tr.Ref() == reply }); at >= 0 {
					return at
				}
			}
			return clamp(work.paneTurnIdx[id], len(group))
		})
		work.openQuestions = unreadDecisionCount(frozen)
		work.reading = work.readSignals(frozen)
		ready <- work
	}) {
		p.pending = ready
	}
}

func (p *Page) restoreSelection(s page.Snapshot) {
	if p.resume != nil {
		k := p.resume
		p.resume = nil
		p.restoreRows(*k, s)
	}
	if rec := p.target; !rec.Ref().IsZero() {
		p.target = domain.Record{}
		if rec.Ref() == p.shown {
			p.reveal(rec, s)
		} else if rec.Kind == "pane" {
			p.focusPane(rec.ID, s)
		} else {
			p.show(rec, s)
		}
		p.target = domain.Record{}
	}
}

func (p *Page) questionCount(s page.Snapshot) int {
	if _, ok := page.Background(s); ok {
		return p.openQuestions
	}
	return unreadDecisionCount(s)
}

func unreadDecisionCount(s page.Snapshot) int {
	n := 0
	for q := range page.Asks(s) {
		if domain.NeedsAnswer(q) {
			n++
		}
	}
	return n
}

func (r feedRequest) sameView(other feedRequest) bool {
	return r.filter == other.filter && r.taskOnly == other.taskOnly && r.task == other.task && r.search == other.search
}
func (r feedRequest) turnFilter() turnFilter { return r.filter }
func (r feedRequest) snapshotVersion() int64 { return r.version }
func (r feedRequest) worker(offsets map[string]int) *Page {
	comp := composer.New()
	comp.SetTask(r.task)
	return &Page{request: r, groups: &turnGroups{}, composer: comp, taskOnly: r.taskOnly, paneTurnIdx: offsets}
}

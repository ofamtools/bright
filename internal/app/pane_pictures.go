package app

import (
	"slices"
	"sync"

	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/o-term/vt"
)

// A zero size requests a picture without taking size ownership (copy mode).
type pictureRequest struct {
	cols, rows, offset int
}

func (r pictureRequest) read(b mux.Backend, id string) (vt.Snapshot, error) {
	if b == nil {
		return vt.Snapshot{}, nil
	}
	if r.cols > 0 && r.rows > 0 {
		_ = b.Resize(id, r.cols, r.rows)
	}
	if sb, ok := b.(interface {
		SnapshotCellsAt(string, int, []vt.Cell) (vt.Snapshot, error)
	}); ok {
		return sb.SnapshotCellsAt(id, r.offset, nil)
	}
	return b.SnapshotCells(id, nil)
}

// panePictures owns immutable snapshots and the newest complete set of
// visible panes. Neither RPCs nor cell comparisons hold the cache lock.
type panePictures struct {
	mu      sync.Mutex
	wanted  map[string]pictureRequest
	latest  map[string]vt.Snapshot
	pending bool
	running bool
	workers sync.WaitGroup
}

func (p *panePictures) cached(id string) (vt.Snapshot, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.latest[id]
	return s, ok
}

func (p *panePictures) request(b mux.Backend, visible map[string]pictureRequest, wake func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id := range p.latest {
		if _, ok := visible[id]; !ok {
			delete(p.latest, id)
		}
	}
	p.wanted = visible
	p.pending = len(visible) > 0
	if p.pending && !p.running {
		p.running = true
		p.workers.Go(func() { p.run(b, wake) })
	}
}

func (p *panePictures) next() map[string]pictureRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.pending {
		p.running = false
		return nil
	}
	p.pending = false
	return p.wanted
}

func (p *panePictures) wants(id string, req pictureRequest) bool {
	current, ok := p.wanted[id]
	return ok && current == req
}

func (p *panePictures) run(b mux.Backend, wake func()) {
	for batch := p.next(); batch != nil; batch = p.next() {
		for id, req := range batch {
			p.mu.Lock()
			wanted := p.wants(id, req)
			old, had := p.latest[id]
			p.mu.Unlock()
			if !wanted {
				continue
			}
			snap, err := req.read(b, id)
			if err != nil || had && samePicture(old, snap) {
				continue
			}
			p.mu.Lock()
			wanted = p.wants(id, req)
			if wanted {
				if p.latest == nil {
					p.latest = make(map[string]vt.Snapshot)
				}
				p.latest[id] = snap
			}
			p.mu.Unlock()
			if wanted {
				wake()
			}
		}
	}
}

// A redraw caused by publishing a snapshot must not wake itself again.
func samePicture(a, b vt.Snapshot) bool {
	return a.Epoch == b.Epoch && a.Cols == b.Cols && a.Rows == b.Rows &&
		a.ScrollOffset == b.ScrollOffset && a.Scrollback == b.Scrollback &&
		a.CursorX == b.CursorX && a.CursorY == b.CursorY && a.CursorVisible == b.CursorVisible &&
		a.Title == b.Title && slices.Equal(a.Cells, b.Cells) && slices.Equal(a.Links, b.Links)
}

func (p *panePictures) stop() {
	p.request(nil, nil, nil)
	p.workers.Wait()
}

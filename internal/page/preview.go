package page

// ProjectionHost supplies a private, snapshot-backed reader to page workers.
// A host without an event loop keeps the ordinary synchronous page behavior.
type ProjectionHost interface {
	BackgroundProjection(func(Snapshot)) bool
	ProjectionRevision() string
	BackgroundEnabled() bool
}

func Background(s Snapshot) (ProjectionHost, bool) {
	host, ok := s.(ProjectionHost)
	return host, ok && host.BackgroundEnabled()
}

// Previews batches the visible requests from measurement and paint. Only the
// UI owns the cache. A worker gets detached requests and publishes one map.
// K identifies a presentation (record, geometry and style). V is immutable.
type Previews[K comparable, V any] struct {
	shown   map[K]preview[V]
	wanted  map[K]func(Snapshot) preview[V]
	pending <-chan map[K]preview[V]
}

type preview[V any] struct {
	version int64
	live    uint64
	value   V
}

// Swap accepts a completed batch before measurement, never part way through paint.
func (p *Previews[K, V]) Swap() {
	select {
	case p.shown = <-p.pending:
		p.pending = nil
	default:
	}
	p.wanted = nil
}

// Read keeps the last picture of this same item while its text is changing.
func (p *Previews[K, V]) Read(s Snapshot, key K, version int64, live uint64, format func(Snapshot) V) (V, bool) {
	if _, ok := Background(s); !ok {
		return format(s), true
	}
	old, found := p.shown[key]
	if p.pending == nil {
		if p.wanted == nil {
			p.wanted = make(map[K]func(Snapshot) preview[V])
		}

		if found && old.version == version && old.live == live {
			p.wanted[key] = nil
		} else {
			p.wanted[key] = func(frozen Snapshot) preview[V] {
				return preview[V]{version: version, live: live, value: format(frozen)}
			}
		}
	}
	return old.value, found
}

// Finish sends at most one batch, with no queue behind it. Only requests
// still visible survive the next swap, including unchanged visible entries.
func (p *Previews[K, V]) Finish(s Snapshot) {
	host, ok := Background(s)
	if !ok || p.pending != nil {
		return
	}
	wanted := p.wanted
	p.wanted = nil
	var changed bool
	for _, build := range wanted {
		if build != nil {
			changed = true
			break
		}
	}
	if !changed {
		return
	}
	ready := make(chan map[K]preview[V], 1)
	shown := p.shown
	if host.BackgroundProjection(func(frozen Snapshot) {
		out := make(map[K]preview[V], len(wanted))
		for key, build := range wanted {
			if build == nil {
				out[key] = shown[key]
			} else {
				out[key] = build(frozen)
			}
		}
		ready <- out
	}) {
		p.pending = ready
	}
}

package render

// Contains reports whether cell coordinate (x, y) lies inside r.
func (r Rect) Contains(x, y int) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// HitZone records one clickable rectangle painted during the current frame.
// Zones are appended in paint order so later zones (such as overlays, modals,
// or inner rows) naturally take z-order priority over earlier background zones.
type HitZone struct {
	Rect  Rect
	Scope string // "shell", "modal", "page", "term"
	Kind  string // "tab", "badge", "region", "row", "cell", "term", "card", "dock", etc.
	ID    string // target identifier (tab/pane/region/record id)
	Index int    // optional row/slot index
	Sub   int    // optional secondary index (e.g. column index)
}

// AddHit registers a clickable hit zone for the current frame.
func (s *Screen) AddHit(z HitZone) {
	if s == nil || z.Rect.W <= 0 || z.Rect.H <= 0 {
		return
	}
	s.hits = append(s.hits, z)
}

// HitAt returns the topmost hit zone containing (x, y) from the last rendered frame.
func (s *Screen) HitAt(x, y int) (HitZone, bool) {
	if s == nil {
		return HitZone{}, false
	}
	for i := len(s.hits) - 1; i >= 0; i-- {
		if s.hits[i].Rect.Contains(x, y) {
			return s.hits[i], true
		}
	}
	return HitZone{}, false
}

// HitsAt returns all hit zones containing (x, y), ordered topmost-first.
func (s *Screen) HitsAt(x, y int) []HitZone {
	if s == nil {
		return nil
	}
	var out []HitZone
	for i := len(s.hits) - 1; i >= 0; i-- {
		if s.hits[i].Rect.Contains(x, y) {
			out = append(out, s.hits[i])
		}
	}
	return out
}

// FindHit returns the topmost hit zone of the frame for one target.
func (s *Screen) FindHit(scope, kind, id string, index int) (HitZone, bool) {
	if s == nil {
		return HitZone{}, false
	}
	for i := len(s.hits) - 1; i >= 0; i-- {
		if z := s.hits[i]; z.Scope == scope && z.Kind == kind && z.ID == id && z.Index == index {
			return z, true
		}
	}
	return HitZone{}, false
}

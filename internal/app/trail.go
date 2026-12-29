package app

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

const trailLength = 64

type navEntry struct {
	page         pageID
	ref          domain.Ref
	idx          int
	showRef      domain.Ref
	customPageID string
}

// navTrail is where the owner was, and how far back they went in it.
type navTrail struct {
	places []navEntry
	at     int
}

// push adds a place, and drops those that were ahead.
func (t *navTrail) push(cur navEntry) {
	t.places = t.places[:min(t.at, len(t.places))]
	if n := len(t.places); n > 0 && t.places[n-1] == cur {
		return
	}
	t.places = append(t.places, cur)
	t.places = t.places[max(0, len(t.places)-trailLength):]
	t.at = len(t.places)
}

// back is the place before. The first step back also keeps the current place, for the way forward.
func (t *navTrail) back(cur func() navEntry) (navEntry, bool) {
	if t.at <= 0 || len(t.places) == 0 {
		return navEntry{}, false
	}
	if t.at == len(t.places) {
		t.places = append(t.places, cur())
	}
	t.at--
	return t.places[t.at], true
}

func (t *navTrail) forward() (navEntry, bool) {
	if t.at+1 >= len(t.places) {
		return navEntry{}, false
	}
	t.at++
	return t.places[t.at], true
}

// backTo goes to the last place that ok allows.
func (t *navTrail) backTo(ok func(navEntry) bool) (navEntry, bool) {
	for i, e := range slices.Backward(t.places[:min(t.at, len(t.places))]) {
		if ok(e) {
			t.at = i
			return e, true
		}
	}
	return navEntry{}, false
}

func (t *navTrail) keep() (places []keptPlace, at int) {
	for _, e := range t.places {
		places = append(places, keptPlace{Page: string(e.page), Ref: e.ref, At: e.idx, Shown: e.showRef, Custom: e.customPageID})
	}
	return places, t.at
}

func (t *navTrail) resume(places []keptPlace, at int) {
	t.places = nil
	for _, e := range places {
		t.places = append(t.places, navEntry{page: pageID(e.Page), ref: e.Ref, idx: max(0, e.At), showRef: e.Shown, customPageID: e.Custom})
	}
	t.at = max(0, min(at, len(t.places)))
}

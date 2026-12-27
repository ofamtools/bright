package app

import (
	"iter"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/releasebook"
)

// outInHost keeps which releases the work for each record is in. It is read again only when something
// shows it and one of its records changed, so a row costs one look into a table.
type outInHost struct {
	places *releasebook.Places
	at     int64 // the load that it was read from
}

func (h *outInHost) of(load int64, read func() *releasebook.Places) *releasebook.Places {
	if h.places == nil || h.at != load {
		h.places, h.at = read(), load
	}
	return h.places
}

// releaseSource reads all records of a noun, whatever the search and the project of the page are.
type releaseSource struct {
	snap   pageSnapshot
	stored func(kind string) []domain.Record
	tracks map[domain.Ref][]string
}

func (s releaseSource) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(s.stored(kind))
}
func (s releaseSource) Run(run domain.Record) page.RunInfo { return s.snap.Run(run) }
func (s releaseSource) StepOutput(run domain.Record, i int) string {
	return s.snap.StepOutput(run, i)
}
func (s releaseSource) TrackedTasks(lane domain.Ref) []string { return s.tracks[lane] }

func (a *App) releasePlaces() (*releasebook.Places, bool) {
	if !a.settingBool(domain.ReleaseOnRecordsSetting, true) {
		return nil, false
	}
	return a.outIn.of(a.ui.workReleased(), func() *releasebook.Places {
		return releasebook.PlacesOf(releaseSource{
			snap: newPageSnapshot(a), stored: a.ui.storedList,
			tracks: domain.TracksOf(a.relations("tracks"), func(ref domain.Ref) bool { return ref.Kind == "lane" }),
		})
	}), true
}

// OutIn and OutInShort are the page.Releases capability.
func (d pageSnapshot) OutIn(ref domain.Ref) page.OutIn {
	places, on := d.app.releasePlaces()
	if !on {
		return page.OutIn{}
	}
	return places.OutIn(d, ref, time.Now())
}

func (d pageSnapshot) OutInShort(ref domain.Ref) string {
	places, on := d.app.releasePlaces()
	if !on {
		return ""
	}
	return places.Short(ref)
}

package app

import (
	"cmp"
	"reflect"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// recordVersions numbers the loaded records of each noun, so that a page can keep what it
// made of them. The epoch of the store moves on every write; a number here moves only when
// the records of that noun are not the same any more, whoever changed them and however. They
// are compared when somebody asks, at most once after each load.
type recordVersions struct{ kinds map[string]kindVersion }

type kindVersion struct {
	number int64
	from   kindSource
	shown  []domain.Record // as pages get them
	all    []domain.Record // without the filters of the lists, by ID
}

// kindSource says where the records came from. While it is the same, so are they.
type kindSource struct {
	load     int64      // the one that last made the list of this noun
	stored   bool       // turns as they are stored, not the copies for reading
	revealed domain.Ref // the record that is listed because enter went to it
	epoch    int64      // of the store, when there is such a record: it is read anew each time
}

func (v *recordVersions) version(kind string, from kindSource, read func() (shown, all []domain.Record)) int64 {
	last, known := v.kinds[kind]
	if known && last.from == from {
		return last.number
	}
	shown, all := read()
	if !known || !slices.EqualFunc(last.shown, shown, sameRecord) || !slices.EqualFunc(last.all, all, sameRecord) {
		last.number++
	}
	if v.kinds == nil {
		v.kinds = map[string]kindVersion{}
	}
	v.kinds[kind] = kindVersion{number: last.number, from: from, shown: shown, all: all}
	return last.number
}

func sameRecord(x, y domain.Record) bool {
	return x.ID == y.ID && x.Kind == y.Kind && x.Epoch == y.Epoch &&
		x.CreatedAt.Equal(y.CreatedAt) && x.UpdatedAt.Equal(y.UpdatedAt) &&
		reflect.DeepEqual(x.Props, y.Props)
}

func (a *App) recordsVersion(kind string) int64 {
	from := kindSource{load: a.ui.listedAt(kind), stored: a.ui.showsProperties()}
	if rec, ok := a.revealedOf(kind); ok {
		from.revealed, from.epoch = rec.Ref(), a.store.Latest().Number()
	}
	return a.versions.version(kind, from, func() (shown, all []domain.Record) {
		return slices.Collect(a.withRevealed(kind, a.lib.cachedRecords(kind))), a.ui.recordsOf(kind)
	})
}

// recordsOf is every loaded record of a noun, whatever the filters of the lists, by ID.
func (u *uiState) recordsOf(kind string) []domain.Record {
	out := u.cache.records(kind, func(domain.Record) bool { return true })
	slices.SortFunc(out, func(x, y domain.Record) int { return cmp.Compare(x.ID, y.ID) })
	return out
}

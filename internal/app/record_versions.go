package app

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash"
	"math"
	"reflect"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// recordVersions numbers the loaded records of each noun, so that a page can keep what it
// made of them. The epoch of the store moves on every write; a number here moves only when
// the records of that noun are not the same any more, whoever changed them and however. They
// are compared via a canonical content digest when somebody asks, at most once after each
// load, so recordVersions retains zero record slices or Props maps in memory.
type recordVersions struct{ kinds map[string]kindVersion }

type kindVersion struct {
	number int64
	from   kindSource
	digest [32]byte
}

// kindSource says where the records came from. While it is the same, so are they.
type kindSource struct {
	load     int64      // the one that last made the list of this noun
	stored   bool       // turns as they are stored, not the copies for reading
	revealed domain.Ref // the record that is listed because enter went to it
	epoch    int64      // of the store, when there is such a record: it is read anew each time
}

func (v *recordVersions) version(kind string, from kindSource, feed func(hash.Hash)) int64 {
	last, known := v.kinds[kind]
	if known && last.from == from {
		return last.number
	}
	h := sha256.New()
	feed(h)
	var sum [32]byte
	h.Sum(sum[:0])
	if !known || last.digest != sum {
		last.number++
	}
	if v.kinds == nil {
		v.kinds = map[string]kindVersion{}
	}
	v.kinds[kind] = kindVersion{number: last.number, from: from, digest: sum}
	return last.number
}

func sameRecord(x, y domain.Record) bool {
	return x.ID == y.ID && x.Kind == y.Kind && x.Epoch == y.Epoch &&
		x.CreatedAt.Equal(y.CreatedAt) && x.UpdatedAt.Equal(y.UpdatedAt) &&
		reflect.DeepEqual(x.Props, y.Props)
}

func hashLen(h hash.Hash, n int) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(n))
	_, _ = h.Write(b[:])
}

func hashInt64(h hash.Hash, n int64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(n))
	_, _ = h.Write(b[:])
}

func hashString(h hash.Hash, s string) {
	hashLen(h, len(s))
	_, _ = h.Write([]byte(s))
}

func hashRecord(h hash.Hash, rec domain.Record) {
	_, _ = h.Write([]byte{'R'})
	hashString(h, rec.ID)
	hashString(h, rec.Kind)
	hashInt64(h, rec.Epoch)
	hashInt64(h, rec.CreatedAt.UTC().UnixNano())
	hashInt64(h, rec.UpdatedAt.UTC().UnixNano())
	if rec.Props == nil {
		_, _ = h.Write([]byte{'N'})
		return
	}
	_, _ = h.Write([]byte{'M'})
	hashPropsMap(h, rec.Props)
}

func hashPropsMap(h hash.Hash, m map[string]any) {
	hashLen(h, len(m))
	if len(m) == 0 {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		hashString(h, k)
		hashValue(h, m[k])
	}
}

func hashValue(h hash.Hash, v any) {
	switch t := v.(type) {
	case nil:
		_, _ = h.Write([]byte{'0'})
	case bool:
		if t {
			_, _ = h.Write([]byte{'T'})
		} else {
			_, _ = h.Write([]byte{'F'})
		}
	case string:
		_, _ = h.Write([]byte{'S'})
		hashString(h, t)
	case int:
		_, _ = h.Write([]byte{'i'})
		hashInt64(h, int64(t))
	case int64:
		_, _ = h.Write([]byte{'I'})
		hashInt64(h, t)
	case float64:
		_, _ = h.Write([]byte{'D'})
		hashInt64(h, int64(math.Float64bits(t)))
	case []string:
		if t == nil {
			_, _ = h.Write([]byte{'z'})
			return
		}
		_, _ = h.Write([]byte{'A'})
		hashLen(h, len(t))
		for _, s := range t {
			hashString(h, s)
		}
	case []any:
		if t == nil {
			_, _ = h.Write([]byte{'y'})
			return
		}
		_, _ = h.Write([]byte{'L'})
		hashLen(h, len(t))
		for _, item := range t {
			hashValue(h, item)
		}
	case map[string]any:
		if t == nil {
			_, _ = h.Write([]byte{'n'})
			return
		}
		_, _ = h.Write([]byte{'P'})
		hashPropsMap(h, t)
	default:
		_, _ = h.Write([]byte{'?'})
		hashString(h, fmt.Sprintf("%T:%#v", v, v))
	}
}

func (a *App) recordsVersion(kind string) int64 {
	from := kindSource{load: a.ui.listedAt(kind), stored: a.ui.showsProperties()}
	if rec, ok := a.revealedOf(kind); ok {
		from.revealed, from.epoch = rec.Ref(), a.store.Latest().Number()
	}
	return a.versions.version(kind, from, func(h hash.Hash) {
		_, _ = h.Write([]byte("shown:"))
		for rec := range a.withRevealed(kind, a.lib.cachedRecords(kind)) {
			hashRecord(h, rec)
		}
		_, _ = h.Write([]byte("|all:"))
		a.ui.forEachActive(kind, func(rec domain.Record) {
			hashRecord(h, rec)
		})
	})
}

// recordsOf is every loaded record of a noun, whatever the filters of the lists, by ID.
func (u *uiState) recordsOf(kind string) []domain.Record {
	out := u.cache.records(kind, func(domain.Record) bool { return true })
	slices.SortFunc(out, func(x, y domain.Record) int { return cmp.Compare(x.ID, y.ID) })
	return out
}

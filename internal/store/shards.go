package store

import (
	"hash/maphash"
	"maps"
)

// shards is a map that nobody changes. To get another one, somebody edits it: then only the parts
// with other entries are copied, and the old map stays as it is for those who read it.
type shards[K comparable, V any] struct {
	parts *[shardCount]map[K]V // nil is empty
}

// shardCount keeps a part small also with 100,000 records, and is little to copy by itself.
const shardCount = 256

var shardSeed = maphash.MakeSeed()

func shardOf[K comparable](key K) int { return int(maphash.Comparable(shardSeed, key) % shardCount) }

func (s shards[K, V]) get(key K) (V, bool) {
	if s.parts == nil {
		var none V
		return none, false
	}
	v, ok := s.parts[shardOf(key)][key]
	return v, ok
}

// edit begins another map with the same entries. One goroutine uses it, until done.
func (s shards[K, V]) edit() *shardEdit[K, V] {
	parts := new([shardCount]map[K]V)
	if s.parts != nil {
		*parts = *s.parts
	}
	return &shardEdit[K, V]{parts: parts}
}

type shardEdit[K comparable, V any] struct {
	parts *[shardCount]map[K]V
	own   [shardCount]bool // the part is a copy already
}

func (e *shardEdit[K, V]) get(key K) (V, bool) {
	v, ok := e.parts[shardOf(key)][key]
	return v, ok
}

func (e *shardEdit[K, V]) set(key K, v V) { e.part(key)[key] = v }

func (e *shardEdit[K, V]) drop(key K) { delete(e.part(key), key) }

func (e *shardEdit[K, V]) part(key K) map[K]V {
	at := shardOf(key)
	if !e.own[at] {
		e.own[at] = true
		if e.parts[at] = maps.Clone(e.parts[at]); e.parts[at] == nil {
			e.parts[at] = map[K]V{}
		}
	}
	return e.parts[at]
}

// done gives the map. Nobody edits it after that.
func (e *shardEdit[K, V]) done() shards[K, V] { return shards[K, V]{parts: e.parts} }

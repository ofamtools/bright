package store

import (
	"context"
	"errors"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
)

// Guard says whether a record may become after. before is the record as it is, or empty for
// a new one. It is asked before the write and may read the store.
type Guard func(ctx context.Context, before, after domain.Record) error

type writeGuards struct {
	mu     sync.RWMutex
	byKind map[string]Guard
}

func (g *writeGuards) set(kind string, guard Guard) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.byKind == nil {
		g.byKind = map[string]Guard{}
	}
	g.byKind[kind] = guard
}

func (g *writeGuards) of(kind string) Guard {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.byKind[kind]
}

// GuardWrites has every new or changed record of a noun checked, whoever writes it. A noun
// has one guard; nil takes it off. Undo and starting values are not asked.
func (s *Store) GuardWrites(kind string, guard Guard) { s.guards.set(kind, guard) }

func (s *Store) guardNew(ctx context.Context, kind, id string, props map[string]any) error {
	guard := s.guards.of(kind)
	if guard == nil {
		return nil
	}
	return guard(ctx, domain.Record{}, domain.Record{Kind: kind, ID: id, Props: props})
}

func (s *Store) guardChange(ctx context.Context, ref domain.Ref, patch map[string]any) error {
	kind := ref.Kind
	if to, ok := patch["kind"].(string); ok && strings.TrimSpace(to) != "" {
		kind = strings.TrimSpace(to) // as setCore saves it
	}
	guard := s.guards.of(kind)
	if guard == nil {
		return nil
	}
	before, err := s.Get(ctx, ref)
	if errors.Is(err, ErrNotFound) {
		return nil // the write itself says so
	}
	if err != nil {
		return err
	}
	after := before.Clone()
	after.Kind = kind
	for k, v := range patch {
		if v == nil {
			delete(after.Props, k)
		} else {
			after.Props[k] = v
		}
	}
	return guard(ctx, before, after)
}

// HasProperty is whether a record of one of the nouns has the property. No nouns means any
// noun, and no property any record.
func (s *Store) HasProperty(ctx context.Context, kinds []string, prop string) (bool, error) {
	query, args := `SELECT 1 FROM records WHERE 1=1`, []any{}
	if len(kinds) > 0 {
		query += ` AND kind IN (?`
		for i, k := range kinds {
			if i > 0 {
				query += `,?`
			}
			args = append(args, k)
		}
		query += `)`
	}
	if prop != "" {
		query += ` AND EXISTS (SELECT 1 FROM json_each(props_json) WHERE key = ?)`
		args = append(args, prop)
	}
	return s.hasEvent(ctx, `SELECT EXISTS(`+query+`)`, args...)
}

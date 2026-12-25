package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"bright/internal/domain"
)

// ConnectedNode represents one record connected to a root record through a typed relation edge.
type ConnectedNode struct {
	Record    domain.Record `json:"record"`
	Direction string        `json:"direction"` // "out" or "in"
	Edge      string        `json:"edge"`
	Auto      bool          `json:"auto,omitempty"`
	Depth     int           `json:"depth"` // 1 = direct, 2 = indirect via neighbor
	ViaRef    domain.Ref    `json:"viaRef,omitempty"`
	ViaLabel  string        `json:"viaLabel,omitempty"`
}

// ConnectedGraph is the live, dynamic relation neighborhood around any record.
type ConnectedGraph struct {
	Root     domain.Record   `json:"root"`
	Direct   []ConnectedNode `json:"direct"`
	Indirect []ConnectedNode `json:"indirect,omitempty"`
}

type refEdge struct {
	prop   string
	target domain.Ref
}

func refEdgesForRecord(schema domain.NounSchema, rec domain.Record) []refEdge {
	var out []refEdge
	for prop := range rec.Props {
		for target := range domain.PropertyRefs(schema, rec, prop) {
			if target != rec.Ref() {
				out = append(out, refEdge{prop: prop, target: target})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].prop != out[j].prop {
			return out[i].prop < out[j].prop
		}
		return out[i].target.String() < out[j].target.String()
	})
	return out
}

func syncRefRelationsTx(ctx context.Context, tx *sql.Tx, rec domain.Record, schema domain.NounSchema, now time.Time) error {
	if rec.Kind == "noun" {
		return nil
	}
	// Remove previous auto-synced outgoing edges for this record (never touches manual or tag edges).
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM relations WHERE from_kind=? AND from_id=? AND meta_json LIKE '%"auto":true%'`,
		rec.Kind, rec.ID,
	); err != nil {
		return err
	}
	edges := refEdgesForRecord(schema, rec)
	if len(edges) == 0 {
		return nil
	}
	ts := now.UTC().Format(time.RFC3339Nano)
	for _, e := range edges {
		metaRaw, _ := json.Marshal(map[string]any{"auto": true, "prop": e.prop})
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
			rec.Kind, rec.ID, e.prop, e.target.Kind, e.target.ID, string(metaRaw), ts,
		); err != nil {
			return err
		}
	}
	return nil
}

// BackfillRefRelations materializes all ref properties across existing records into
// the relations table so every existing record participates in the deep connected graph.
func (s *Store) BackfillRefRelations(ctx context.Context) error {
	schemas, err := s.NounSchemas(ctx)
	if err != nil {
		return err
	}
	schemaByKind := make(map[string]domain.NounSchema, len(schemas))
	for _, sc := range schemas {
		schemaByKind[sc.Kind] = sc
	}
	all, err := s.List(ctx, domain.Query{})
	if err != nil {
		return err
	}

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	now := time.Now().UTC()
	for _, rec := range all {
		if rec.Kind == "noun" {
			continue
		}
		if err := syncRefRelationsTx(ctx, tx, rec, schemaByKind[rec.Kind], now); err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	return nil
}

// BackfillPipelineStepRelations migrates any legacy 1:N `step.pipelineId` references
// into ordered many-to-many `pipeline -[has_step {order}]-> step` relations so every
// step can be freely reused across multiple pipelines in independent positions.
func (s *Store) BackfillPipelineStepRelations(ctx context.Context) error {
	steps, err := s.List(ctx, domain.Query{Kind: "step"})
	if err != nil {
		return err
	}
	for _, stp := range steps {
		pid := strings.TrimSpace(stp.StringProp("pipelineId"))
		if pid == "" {
			continue
		}
		pipeRef := domain.Ref{Kind: "pipeline", ID: pid}
		existing, _ := s.Related(ctx, pipeRef, "has_step")
		already := false
		for _, rel := range existing {
			if rel.From == pipeRef && rel.To == stp.Ref() {
				already = true
				break
			}
		}
		if already {
			continue
		}
		order := stp.IntProp("order")
		if order <= 0 {
			order = (len(existing) + 1) * 10
		}
		_, _ = s.Relate(ctx, pipeRef, "has_step", stp.Ref(), map[string]any{"order": order})
	}
	return nil
}

// ConnectedGraph returns the hydrated 1-hop direct and optional 2-hop indirect
// relation graph around ref across all noun kinds.
func (s *Store) ConnectedGraph(ctx context.Context, ref domain.Ref, maxDepth int) (ConnectedGraph, error) {
	if maxDepth < 1 {
		maxDepth = 1
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	root, err := s.getLocked(ctx, ref)
	if err != nil {
		return ConnectedGraph{}, err
	}
	g := ConnectedGraph{Root: root}
	recCache := map[domain.Ref]domain.Record{ref: root}
	missing := map[domain.Ref]bool{}
	getCached := func(target domain.Ref) (domain.Record, bool) {
		if rec, ok := recCache[target]; ok {
			return rec, true
		}
		if missing[target] {
			return domain.Record{}, false
		}
		rec, err := s.getLocked(ctx, target)
		if err != nil {
			missing[target] = true
			return domain.Record{}, false
		}
		recCache[target] = rec
		return rec, true
	}

	directRels, err := s.relatedLocked(ctx, ref)
	if err != nil {
		return ConnectedGraph{}, err
	}

	directRefs := map[domain.Ref]bool{ref: true}
	seenDirect := map[string]bool{}
	for _, rel := range directRels {
		dir := "out"
		other := rel.To
		if rel.To == ref {
			dir = "in"
			other = rel.From
		}
		if other == ref {
			continue
		}
		key := dir + "|" + rel.Edge + "|" + other.String()
		if seenDirect[key] {
			continue
		}
		rec, ok := getCached(other)
		if !ok {
			continue
		}
		seenDirect[key] = true
		directRefs[other] = true
		auto, _ := rel.Meta["auto"].(bool)
		g.Direct = append(g.Direct, ConnectedNode{
			Record:    rec,
			Direction: dir,
			Edge:      rel.Edge,
			Auto:      auto,
			Depth:     1,
		})
	}

	sortConnectedNodes(g.Direct)

	if maxDepth >= 2 {
		// Prioritize structural neighbors over hub nouns (`tag`, `harness`, `mode`) so 2-hop
		// indirect discovery surfaces rich task/pane/turn/run/doc/PR/question context first.
		neighbors := make([]ConnectedNode, len(g.Direct))
		copy(neighbors, g.Direct)
		sort.SliceStable(neighbors, func(i, j int) bool {
			return domain.HubRank(neighbors[i].Record.Kind) < domain.HubRank(neighbors[j].Record.Kind)
		})

		seenNeighbor := map[domain.Ref]bool{}
		seenIndirect := map[domain.Ref]bool{}
		const maxIndirect = 24
		for _, nb := range neighbors {
			if len(g.Indirect) >= maxIndirect {
				break
			}
			// Skip traversing through global hub nouns unless the root itself is that hub.
			if domain.HubRank(nb.Record.Kind) >= 2 && root.Kind != nb.Record.Kind {
				continue
			}
			nbRef := nb.Record.Ref()
			if seenNeighbor[nbRef] {
				continue
			}
			seenNeighbor[nbRef] = true
			nbRels, err := s.relatedLocked(ctx, nbRef)
			if err != nil {
				continue
			}
			for _, rel := range nbRels {
				if len(g.Indirect) >= maxIndirect {
					break
				}
				dir := "out"
				other := rel.To
				if rel.To == nbRef {
					dir = "in"
					other = rel.From
				}
				if directRefs[other] || seenIndirect[other] {
					continue
				}
				rec, ok := getCached(other)
				if !ok {
					continue
				}
				seenIndirect[other] = true
				auto, _ := rel.Meta["auto"].(bool)
				g.Indirect = append(g.Indirect, ConnectedNode{
					Record:    rec,
					Direction: dir,
					Edge:      rel.Edge,
					Auto:      auto,
					Depth:     2,
					ViaRef:    nbRef,
					ViaLabel:  nb.Record.Title(),
				})
			}
		}
		sortConnectedNodes(g.Indirect)
	}

	return g, nil
}

func (s *Store) relatedLocked(ctx context.Context, ref domain.Ref) ([]domain.Relation, error) {
	return s.relationsLocked(ctx, " WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)", ref.Kind, ref.ID, ref.Kind, ref.ID)
}

// AllRelations returns newest edges first for the shared UI index.
func (s *Store) AllRelations(ctx context.Context) ([]domain.Relation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.relationsLocked(ctx, "")
}

// RelationsOf returns all relations of one kind of link, newest first.
func (s *Store) RelationsOf(ctx context.Context, edge string) ([]domain.Relation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.relationsLocked(ctx, " WHERE edge=?", edge)
}

func (s *Store) relationsLocked(ctx context.Context, where string, args ...any) ([]domain.Relation, error) {
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT from_kind, from_id, edge, to_kind, to_id, meta_json, created_at FROM relations`+where+" ORDER BY created_at DESC, from_kind, from_id, edge, to_kind, to_id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Relation
	for rows.Next() {
		var fk, fi, e, tk, ti, metaRaw, tsStr string
		if err := rows.Scan(&fk, &fi, &e, &tk, &ti, &metaRaw, &tsStr); err != nil {
			return nil, err
		}
		meta := map[string]any{}
		_ = json.Unmarshal([]byte(metaRaw), &meta)
		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		out = append(out, domain.Relation{
			From:      domain.Ref{Kind: fk, ID: fi},
			Edge:      e,
			To:        domain.Ref{Kind: tk, ID: ti},
			Meta:      meta,
			CreatedAt: ts,
		})
	}
	return out, rows.Err()
}

func sortConnectedNodes(nodes []ConnectedNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Record.Kind != nodes[j].Record.Kind {
			return nodes[i].Record.Kind < nodes[j].Record.Kind
		}
		if nodes[i].Direction != nodes[j].Direction {
			return nodes[i].Direction < nodes[j].Direction
		}
		if nodes[i].Edge != nodes[j].Edge {
			return nodes[i].Edge < nodes[j].Edge
		}
		return strings.ToLower(nodes[i].Record.Title()) < strings.ToLower(nodes[j].Record.Title())
	})
}

// ResolveDots reads the owner and its neighborhood under one store read lock.
func (s *Store) ResolveDots(ctx context.Context, ref domain.Ref, propNames []string) ([]domain.DotSpec, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	owner, err := s.getLocked(ctx, ref)
	if err != nil {
		return nil, err
	}
	rels, err := s.relatedLocked(ctx, ref)
	if err != nil {
		return nil, err
	}
	lookup := func(target domain.Ref) (domain.Record, bool) {
		if err != nil {
			return domain.Record{}, false
		}
		rec, e := s.getLocked(ctx, target)
		if e != nil && !errors.Is(e, ErrNotFound) {
			err = e
		}
		return rec, e == nil
	}
	schemas := map[string]domain.NounSchema{}
	schemaOf := func(kind string) (domain.NounSchema, bool) {
		if schema, ok := schemas[kind]; ok {
			return schema, true
		}
		noun, ok := lookup(domain.Ref{Kind: "noun", ID: kind})
		if !ok {
			return domain.NounSchema{}, false
		}
		schema := noun.NounSchema()
		schemas[kind] = schema
		return schema, true
	}
	dots := domain.BuildDotSpecs(owner, propNames, rels, lookup, schemaOf)
	if err != nil {
		return nil, err
	}
	return dots, nil
}

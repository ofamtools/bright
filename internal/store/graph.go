package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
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

// syncRefRelationsTx makes the automatic relations of a record those that its properties name. It
// writes only the ones that came, went or have other data, so that the others keep their time and
// the memory has nothing to do for them. It never takes away a relation that somebody made by hand.
func syncRefRelationsTx(ctx context.Context, tx *sql.Tx, rec domain.Record, schema domain.NounSchema, now time.Time) error {
	var rules captureSpec
	if slices.Contains(captureDefaults.Kinds, rec.Kind) {
		var dedupe bool
		var err error
		rules, dedupe, err = (tables{from: tx}).captureRules(ctx)
		if err != nil {
			return err
		}
		if !dedupe {
			rules = captureSpec{}
		}
	}
	return syncRefsTx(ctx, tx, rec, schema, now, rules)
}

func syncRefsTx(ctx context.Context, tx *sql.Tx, rec domain.Record, schema domain.NounSchema, now time.Time, rules captureSpec) error {
	if rec.Kind == "noun" || rec.Kind == "binding" {
		return nil
	}
	saved, err := autoEdgesTx(ctx, tx, rec.Ref())
	if err != nil {
		return err
	}
	return syncRefsWithSavedTx(ctx, tx, rec, schema, now, rules, saved)
}

func syncRefsWithSavedTx(ctx context.Context, tx *sql.Tx, rec domain.Record, schema domain.NounSchema, now time.Time, rules captureSpec, saved map[refEdge]string) error {
	if rec.Kind == "noun" || rec.Kind == "binding" {
		return nil
	}
	edges := refEdgesForRecord(schema, rec)
	if len(edges) == 0 && len(saved) == 0 {
		return nil
	}
	ts := now.UTC().Format(time.RFC3339Nano)
	for _, e := range edges {
		if link, ok := rules.named(rec.Ref(), e); ok {
			covered, err := (tables{from: tx}).covers(ctx, link)
			if err != nil {
				return err
			}
			if covered {
				continue // a saved automatic twin, if any, is removed below
			}
		}
		meta := refMeta(e.prop)
		have, ok := saved[e]
		delete(saved, e)
		if ok && sameJSON(json.RawMessage(have), json.RawMessage(meta)) {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
			rec.Kind, rec.ID, e.prop, e.target.Kind, e.target.ID, meta, ts,
		); err != nil {
			return err
		}
	}
	for e := range saved { // no property names these any more
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM relations WHERE from_kind=? AND from_id=? AND edge=? AND to_kind=? AND to_id=?`,
			rec.Kind, rec.ID, e.prop, e.target.Kind, e.target.ID,
		); err != nil {
			return err
		}
	}
	return nil
}

func allAutoEdgesTx(ctx context.Context, tx *sql.Tx) (map[domain.Ref]map[refEdge]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT from_kind, from_id, edge, to_kind, to_id, meta_json FROM relations WHERE meta_json LIKE '%"auto":true%'`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[domain.Ref]map[refEdge]string{}
	for rows.Next() {
		var from domain.Ref
		var e refEdge
		var meta string
		if err := rows.Scan(&from.Kind, &from.ID, &e.prop, &e.target.Kind, &e.target.ID, &meta); err != nil {
			return nil, err
		}
		if out[from] == nil {
			out[from] = map[refEdge]string{}
		}
		out[from][e] = meta
	}
	return out, rows.Err()
}

func autoEdgesForKindTx(ctx context.Context, tx *sql.Tx, kind string) (map[string]map[refEdge]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT from_id, edge, to_kind, to_id, meta_json FROM relations WHERE from_kind=? AND meta_json LIKE '%"auto":true%'`,
		kind,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[refEdge]string{}
	for rows.Next() {
		var id, meta string
		var e refEdge
		if err := rows.Scan(&id, &e.prop, &e.target.Kind, &e.target.ID, &meta); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[refEdge]string{}
		}
		out[id][e] = meta
	}
	return out, rows.Err()
}

// autoEdgesTx reads the automatic relations that start at a record, with their data as it is stored.
func autoEdgesTx(ctx context.Context, tx *sql.Tx, from domain.Ref) (map[refEdge]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT edge, to_kind, to_id, meta_json FROM relations WHERE from_kind=? AND from_id=? AND meta_json LIKE '%"auto":true%'`,
		from.Kind, from.ID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	saved := map[refEdge]string{}
	for rows.Next() {
		var e refEdge
		var meta string
		if err := rows.Scan(&e.prop, &e.target.Kind, &e.target.ID, &meta); err != nil {
			return nil, err
		}
		saved[e] = meta
	}
	return saved, rows.Err()
}

// BackfillRefRelations materializes all ref properties across existing records into
// the relations table so every existing record participates in the deep connected graph.
func (s *Store) BackfillRefRelations(ctx context.Context) error {
	schemas, err := s.NounSchemas(ctx)
	if err != nil {
		return err
	}
	schemaByKind := make(map[string]domain.NounSchema, len(schemas))
	refKinds := make(map[string]bool, len(schemas))
	for _, sc := range schemas {
		schemaByKind[sc.Kind] = sc
		if sc.Kind != "noun" && sc.Kind != "binding" && schemaHasRefs(sc) {
			refKinds[sc.Kind] = true
		}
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
	rules, dedupe, err := (tables{from: tx}).captureRules(ctx)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if !dedupe {
		rules = captureSpec{}
	}
	autoByFrom, err := allAutoEdgesTx(ctx, tx)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	for from := range autoByFrom {
		if from.Kind != "noun" && from.Kind != "binding" {
			refKinds[from.Kind] = true
		}
	}
	var all []domain.Record
	if len(refKinds) > 0 {
		placeholders := make([]string, 0, len(refKinds))
		args := make([]any, 0, len(refKinds))
		for k := range refKinds {
			placeholders = append(placeholders, "?")
			args = append(args, k)
		}
		rows, qerr := tx.QueryContext(ctx, `SELECT kind, id, props_json FROM records WHERE kind IN (`+strings.Join(placeholders, ",")+`)`, args...)
		if qerr != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return qerr
		}
		for rows.Next() {
			var rec domain.Record
			var raw string
			if serr := rows.Scan(&rec.Kind, &rec.ID, &raw); serr != nil {
				_ = rows.Close()
				_ = tx.Rollback()
				s.mu.Unlock()
				return serr
			}
			_ = json.Unmarshal([]byte(raw), &rec.Props)
			if rec.Props == nil {
				rec.Props = map[string]any{}
			}
			all = append(all, rec)
		}
		rerr := rows.Err()
		_ = rows.Close()
		if rerr != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return rerr
		}
	}
	for _, rec := range all {
		if err := syncRefsWithSavedTx(ctx, tx, rec, schemaByKind[rec.Kind], now, rules, autoByFrom[rec.Ref()]); err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return err
		}
	}
	s.moveEpochBlindLocked()
	if err := s.signalTx(ctx, tx, anyRecord); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.published(ctx)
	return nil
}

// BackfillPipelineStepRelations repairs databases from when a step named its pipeline in
// pipelineId: it makes the has_step links that are missing. It runs once for a database, because
// later a missing link means that somebody took the step out. In that one run the history says
// which were taken out before, as far as it goes back. After it, linkStepTx makes the link.
func (s *Store) BackfillPipelineStepRelations(ctx context.Context) error {
	_, err := ApplySeedBatchOnce(Automatic(ctx), s, "step-links-v1", "Steps Are Linked to Their Pipelines", "1", func() (int, error) {
		steps, err := s.List(ctx, domain.Query{Kind: "step", IncludeArchived: true})
		if err != nil {
			return 0, err
		}
		linked := 0
		for _, stp := range steps {
			pid := strings.TrimSpace(stp.StringProp("pipelineId"))
			if pid == "" {
				continue
			}
			pipeRef := domain.Ref{Kind: "pipeline", ID: pid}
			existing, err := s.Related(ctx, pipeRef, "has_step")
			if err != nil {
				return linked, err
			}
			known, err := s.everLinked(ctx, pipeRef, "has_step", stp.Ref())
			if err != nil {
				return linked, err
			}
			if known || slices.ContainsFunc(existing, func(r domain.Relation) bool { return r.From == pipeRef && r.To == stp.Ref() }) {
				continue
			}
			order := stp.IntProp("order")
			if order <= 0 {
				order = (len(existing) + 1) * 10
			}
			if _, err := s.Relate(Automatic(ctx), pipeRef, "has_step", stp.Ref(), map[string]any{"order": order}); err != nil {
				return linked, err
			}
			linked++
		}
		return linked, nil
	})
	return err
}

// everLinked reports whether the history knows this link: made once, or taken away.
func (s *Store) everLinked(ctx context.Context, from domain.Ref, edge string, to domain.Ref) (bool, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	var known bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE ref_kind=? AND ref_id=? AND (
		(kind='relation.created' AND json_extract(payload_json,'$.relation.edge')=? AND json_extract(payload_json,'$.relation.to.kind')=? AND json_extract(payload_json,'$.relation.to.id')=?) OR
		(kind='relation.deleted' AND json_extract(payload_json,'$.edge')=? AND json_extract(payload_json,'$.to.kind')=? AND json_extract(payload_json,'$.to.id')=?)))`,
		from.Kind, from.ID, edge, to.Kind, to.ID, edge, to.Kind, to.ID).Scan(&known)
	return known, err
}

// linkStepTx puts a step into the pipeline that a write names in its pipelineId. A write that
// leaves pipelineId as it was links nothing, so a step that was taken out stays out.
func (s *Store) linkStepTx(ctx context.Context, tx *sql.Tx, before, after domain.Record) ([]domain.Event, error) {
	pid := strings.TrimSpace(after.StringProp("pipelineId"))
	if after.Kind != "step" || pid == "" || pid == strings.TrimSpace(before.StringProp("pipelineId")) {
		return nil, nil
	}
	var others, there int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(to_kind=? AND to_id=?), 0) FROM relations WHERE from_kind='pipeline' AND from_id=? AND edge='has_step'`,
		after.Kind, after.ID, pid).Scan(&others, &there); err != nil || there > 0 {
		return nil, err
	}
	order := after.IntProp("order")
	if order <= 0 {
		order = (others + 1) * 10
	}
	rel := domain.Relation{From: domain.Ref{Kind: "pipeline", ID: pid}, Edge: "has_step", To: after.Ref(), Meta: map[string]any{"order": order}, CreatedAt: time.Now().UTC()}
	meta, err := json.Marshal(rel.Meta)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		rel.From.Kind, rel.From.ID, rel.Edge, rel.To.Kind, rel.To.ID, string(meta), rel.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return nil, err
	}
	s.moveEpochLocked(linked(rel.From))
	ev, err := s.appendEventTx(Automatic(ctx), tx, "relation.created", rel.From, map[string]any{"relation": rel}) // it goes with the step, also when that is undone
	return []domain.Event{ev}, err
}

func connectedGraph(from surroundings, ref domain.Ref, maxDepth int) (ConnectedGraph, error) {
	if maxDepth < 1 {
		maxDepth = 1
	}
	root, err := from.look(ref)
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
		rec, err := from.look(target)
		if err != nil {
			missing[target] = true
			return domain.Record{}, false
		}
		recCache[target] = rec
		return rec, true
	}

	directRels, err := from.related(ref)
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
			nbRels, err := from.related(nbRef)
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

// own is the graph with records that share nothing with those that it was made of.
func (g ConnectedGraph) own() ConnectedGraph {
	g.Root = ownRecord(g.Root)
	for _, nodes := range [][]ConnectedNode{g.Direct, g.Indirect} {
		for i := range nodes {
			nodes[i].Record = ownRecord(nodes[i].Record)
		}
	}
	return g
}

func (t tables) related(ctx context.Context, ref domain.Ref) ([]domain.Relation, error) {
	return t.relations(ctx, " WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)", ref.Kind, ref.ID, ref.Kind, ref.ID)
}

// AllRelations returns newest edges first for the shared UI index.
func (s *Store) AllRelations(ctx context.Context) ([]domain.Relation, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return db.relations(ctx, "")
}

// RelationsOf returns all relations of one kind of link, newest first.
func (s *Store) RelationsOf(ctx context.Context, edge string) ([]domain.Relation, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return db.relations(ctx, " WHERE edge=?", edge)
}

func (t tables) relations(ctx context.Context, where string, args ...any) ([]domain.Relation, error) {
	var out []domain.Relation
	if err := t.eachLink(ctx, where, args, func(link storedLink) { out = append(out, link.relation()) }); err != nil {
		return nil, err
	}
	return out, nil
}

// eachLink reads relations, the newest first.
func (t tables) eachLink(ctx context.Context, where string, args []any, found func(storedLink)) error {
	rows, err := t.QueryContext(ctx, `SELECT from_kind, from_id, edge, to_kind, to_id, meta_json, created_at FROM relations`+where+" ORDER BY created_at DESC, from_kind, from_id, edge, to_kind, to_id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var fk, fi, e, tk, ti, metaRaw, tsStr string
		if err := rows.Scan(&fk, &fi, &e, &tk, &ti, &metaRaw, &tsStr); err != nil {
			return err
		}
		meta := map[string]any{}
		_ = json.Unmarshal([]byte(metaRaw), &meta)
		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		found(storedLink{made: tsStr, rel: domain.Relation{
			From:      domain.Ref{Kind: fk, ID: fi},
			Edge:      e,
			To:        domain.Ref{Kind: tk, ID: ti},
			Meta:      meta,
			CreatedAt: ts,
		}})
	}
	return rows.Err()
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

// ResolveDots reads the owner and its neighborhood in one reading.
func (s *Store) ResolveDots(ctx context.Context, ref domain.Ref, propNames []string) ([]domain.DotSpec, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	owner, err := db.look(ctx, ref)
	if err != nil {
		return nil, err
	}
	rels, err := db.related(ctx, ref)
	if err != nil {
		return nil, err
	}
	lookup := func(target domain.Ref) (domain.Record, bool) {
		if err != nil {
			return domain.Record{}, false
		}
		rec, e := db.look(ctx, target)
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
		schema := domain.ResolveFields(noun.NounSchema(), lookup)
		schemas[kind] = schema
		return schema, true
	}
	dots := domain.BuildDotSpecs(owner, propNames, rels, lookup, schemaOf)
	if err != nil {
		return nil, err
	}
	return dots, nil
}

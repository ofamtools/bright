package store

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/domain"
)

// ErrWriteGated is returned to whoever changes a record of a VirtualNoun by hand. Reading is free.
var ErrWriteGated = errors.New("write-gated")

//go:embed virtual_nouns.json
var virtualNounsFile []byte

// sideNouns are the twelve side tables. Three prove or signal something and stay apart from the
// records. Six stay because of what telemetry_bench_test.go measured. Two are folded. The recent
// actions stay because every call of an action writes one.
var sideNouns = readSideNouns()

func readSideNouns() []VirtualNoun {
	var specs []virtualNounSpec
	dec := json.NewDecoder(bytes.NewReader(virtualNounsFile))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&specs); err != nil {
		panic(fmt.Sprintf("virtual_nouns.json: %v", err)) // it comes with the build
	}
	out := make([]VirtualNoun, len(specs))
	for i, spec := range specs {
		out[i] = VirtualNoun{spec: spec}
	}
	return out
}

// virtualNounSpec is an entry of virtual_nouns.json.
type virtualNounSpec struct {
	Noun    domain.NounSchema `json:"noun"`
	Table   string            `json:"table"`   // empty when its rows are ordinary records
	ID      string            `json:"id"`      // SQL for the ID
	At      string            `json:"at"`      // SQL for when it was made
	Title   string            `json:"title"`   // SQL for the title
	Columns map[string]string `json:"columns"` // SQL for a property that is not a column of the same name
	Writer  string            `json:"writer"`  // who writes it, and why nobody else
}

// VirtualNoun shows the rows of a table of its own as records. Get and List read them like any
// other record; only the action that the table is for writes them.
type VirtualNoun struct{ spec virtualNounSpec }

func (v VirtualNoun) kind() string              { return v.spec.Noun.Kind }
func (v VirtualNoun) schema() domain.NounSchema { return v.spec.Noun }
func (v VirtualNoun) hasTable() bool            { return v.spec.Table != "" }
func (v VirtualNoun) orderedBy() string         { return " ORDER BY " + v.spec.At + " DESC, rowid DESC" }
func (v VirtualNoun) refusal() error {
	return fmt.Errorf("%w: %s %s", ErrWriteGated, v.kind(), v.spec.Writer)
}

// noun is the `noun` record of it, for a store that has none saved.
func (v VirtualNoun) noun() (domain.Record, error) {
	raw, err := json.Marshal(v.spec.Noun)
	if err != nil {
		return domain.Record{}, err
	}
	rec := domain.Record{Kind: "noun", ID: v.kind()}
	if err := json.Unmarshal(raw, &rec.Props); err != nil {
		return domain.Record{}, err
	}
	delete(rec.Props, "kind") // the kind of this record is noun; what it describes is its ID
	rec.Props["title"] = v.spec.Noun.Plural
	return rec, nil
}

// query reads its rows as ID, time and properties.
func (v VirtualNoun) query() string {
	pairs := []string{"'title', " + v.spec.Title}
	for _, p := range v.spec.Noun.Properties {
		if p.Name == "title" {
			continue
		}
		col := v.spec.Columns[p.Name]
		if col == "" {
			col = snakeCase(p.Name)
		}
		switch p.Type {
		case domain.PropBool:
			col = "json(iif(" + col + ", 'true', 'false'))"
		case domain.PropJSON:
			col = "json(nullif(" + col + ", ''))"
		}
		pairs = append(pairs, "'"+p.Name+"', "+col)
	}
	return "SELECT " + v.spec.ID + ", " + v.spec.At + ", json_object(" + strings.Join(pairs, ", ") + ") FROM " + v.spec.Table
}

func snakeCase(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('_')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// rowReader is Store.eachRow, or Store.scanLocked for a caller that holds the lock.
type rowReader func(ctx context.Context, query string, scan func(*sql.Rows) error, args ...any) error

func (v VirtualNoun) read(ctx context.Context, each rowReader, rest string, args ...any) ([]domain.Record, error) {
	var out []domain.Record
	err := each(ctx, v.query()+rest, func(rows *sql.Rows) error {
		var id, at, props string
		if err := rows.Scan(&id, &at, &props); err != nil {
			return err
		}
		rec, err := decodeRecord(v.kind(), id, props, at, at, 0)
		out = append(out, rec)
		return err
	}, args...)
	return out, err
}

func (v VirtualNoun) getLocked(ctx context.Context, s *Store, id string) (domain.Record, error) {
	recs, err := v.read(ctx, s.scanLocked, " WHERE "+v.spec.ID+" = ?", id)
	if err == nil && len(recs) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return domain.Record{}, err
	}
	return recs[0], nil
}

// list answers a query as Store.List does for a table of records.
func (v VirtualNoun) list(ctx context.Context, s *Store, q domain.Query) ([]domain.Record, error) {
	recs, err := v.read(ctx, s.eachRow, v.orderedBy())
	if err != nil {
		return nil, err
	}
	recs = slices.DeleteFunc(recs, func(rec domain.Record) bool { return !q.MatchesFilters(rec) })
	sorts, limit := q.EffectiveSorts(), q.Limit
	if len(sorts) > 0 {
		q.SortBy, q.Sorts, q.Limit = "", nil, 0
	}
	recs = arrange(q, recs, func(string) string { return v.spec.Noun.EffectiveLabelProp() })
	if len(sorts) > 0 {
		sort.SliceStable(recs, func(i, j int) bool { return domain.CompareRecordsByQuerySorts(recs[i], recs[j], sorts) < 0 })
		if limit > 0 && len(recs) > limit {
			recs = recs[:limit]
		}
	}
	return recs, nil
}

// virtualNoun finds the noun of a kind whose rows are not in the table of records.
func virtualNoun(kind string) (VirtualNoun, bool) {
	i := slices.IndexFunc(sideNouns, func(v VirtualNoun) bool { return v.kind() == kind && v.hasTable() })
	if i < 0 {
		return VirtualNoun{}, false
	}
	return sideNouns[i], true
}

// refuseSideNouns refuses to write records of these kinds when one of them has a table of its
// own. Every generic write asks it itself, so no guard and no way of reading can get around it.
func refuseSideNouns(kinds ...string) error {
	for _, kind := range kinds {
		if v, ok := virtualNoun(strings.TrimSpace(kind)); ok {
			return v.refusal()
		}
	}
	return nil
}

// sideNounRecord is the noun of a side table, for a store that has no record of it.
func sideNounRecord(kind string) (domain.Record, error) {
	for _, v := range sideNouns {
		if v.kind() == kind {
			return v.noun()
		}
	}
	return domain.Record{}, ErrNotFound
}

// withSideNoun lays props over the noun of a side table that has no record yet, as Patch does
// over a saved one. Without it, the first change would save a noun of only what was changed.
func withSideNoun(kind, id string, props map[string]any) map[string]any {
	if kind != "noun" {
		return props
	}
	noun, err := sideNounRecord(id)
	if err != nil {
		return props
	}
	maps.Copy(noun.Props, props)
	maps.DeleteFunc(noun.Props, func(_ string, value any) bool { return value == nil })
	return noun.Props
}

// withSideNouns adds the nouns of the side tables that have no record of their own.
func withSideNouns(have []domain.NounSchema) []domain.NounSchema {
	for _, v := range sideNouns {
		if !slices.ContainsFunc(have, func(n domain.NounSchema) bool { return n.Kind == v.kind() }) {
			have = append(have, v.schema())
		}
	}
	return have
}

// Kinds returns every noun that has a record or a saved schema. It is what the memory has too.
func (s *Store) Kinds(ctx context.Context) ([]string, error) {
	return s.recordIDs(ctx, `SELECT kind FROM records WHERE kind<>'' UNION SELECT id FROM records WHERE kind='noun' AND id<>'' ORDER BY 1`)
}

// ListKinds is every noun that Get and List can read: those of Kinds, and those of the side tables.
func (s *Store) ListKinds(ctx context.Context) ([]string, error) {
	kinds, err := s.Kinds(ctx)
	if err != nil {
		return nil, err
	}
	for _, v := range sideNouns {
		kinds = append(kinds, v.kind())
	}
	slices.Sort(kinds)
	return slices.Compact(kinds), nil
}

// sideSchema is every table beside the records.
const sideSchema = signalSchema + messageSchema + checkSchema + topicSortSchema + summaryCallSchema + summaryAskSchema +
	aiCallSchema + historyRunSchema + sourceReadSchema + sourceDetailSchema + actionhistory.Schema

// updateSideTables brings the side tables of an older database up to date.
func updateSideTables(db *sql.DB) error {
	return errors.Join(addOkayPane(db), addAIUse(db), addSummaryTexts(db), foldTelemetry(db))
}

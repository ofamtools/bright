package store

import (
	"context"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// jsonPathForField returns a safely quoted SQLite JSON1 path for a property key.
// Single keys become `$."key"`; dotted sub-paths become `$."a"."b"`.
func jsonPathForField(field string) string {
	parts := strings.Split(field, ".")
	var b strings.Builder
	b.WriteByte('$')
	for _, part := range parts {
		b.WriteString(`."`)
		b.WriteString(strings.ReplaceAll(part, `"`, `\"`))
		b.WriteByte('"')
	}
	return b.String()
}

// sqlFieldExpr returns the SQLite expression and any bound parameter for a field.
func sqlFieldExpr(field string) (expr string, args []any, isCore bool) {
	switch field {
	case "id":
		return "id", nil, true
	case "kind":
		return "kind", nil, true
	case "createdAt":
		return "created_at", nil, true
	case "updatedAt":
		return "updated_at", nil, true
	case "epoch":
		return "epoch", nil, true
	default:
		return "json_extract(props_json, ?)", []any{jsonPathForField(field)}, false
	}
}

// BuildRecordQuerySQL compiles a domain.Query into a parameterized SQLite SELECT
// using json_extract(props_json, ?) for JSON property filters and sorting.
func BuildRecordQuerySQL(q domain.Query) (string, []any) {
	var where []string
	var args []any

	if q.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, q.Kind)
	}

	if len(q.Conditions) > 0 {
		var condSQL []string
		for _, raw := range q.Conditions {
			cond, ok := raw.Normalized()
			if !ok {
				continue
			}
			clause, cargs := buildConditionSQL(cond)
			if clause != "" {
				condSQL = append(condSQL, "("+clause+")")
				args = append(args, cargs...)
			}
		}
		if len(condSQL) > 0 {
			joiner := " AND "
			if domain.NormalizeQueryMatch(q.Match) == domain.QueryMatchAny {
				joiner = " OR "
			}
			where = append(where, "("+strings.Join(condSQL, joiner)+")")
		}
	}

	var b strings.Builder
	b.WriteString("SELECT kind, id, props_json, created_at, updated_at, epoch FROM records")
	if len(where) > 0 {
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(where, " AND "))
	}

	sorts := q.EffectiveSorts()
	if len(sorts) > 0 {
		var orderParts []string
		for _, s := range sorts {
			expr, eargs, _ := sqlFieldExpr(s.Field)
			// Place missing/empty values after populated values in both directions.
			orderParts = append(orderParts, "CASE WHEN "+expr+" IS NULL OR TRIM(CAST("+expr+" AS TEXT)) = '' THEN 1 ELSE 0 END ASC")
			args = append(args, eargs...)
			args = append(args, eargs...)
			dir := "ASC"
			if s.Desc {
				dir = "DESC"
			}
			orderParts = append(orderParts, "LOWER(CAST("+expr+" AS TEXT)) "+dir)
			args = append(args, eargs...)
		}
		orderParts = append(orderParts, "updated_at DESC")
		b.WriteString(" ORDER BY ")
		b.WriteString(strings.Join(orderParts, ", "))
	} else if q.Kind != "" {
		b.WriteString(" ORDER BY updated_at DESC")
	} else {
		b.WriteString(" ORDER BY kind ASC, updated_at DESC")
	}

	return b.String(), args
}

func buildConditionSQL(cond domain.QueryCondition) (string, []any) {
	expr, eargs, isCore := sqlFieldExpr(cond.Field)
	var args []any
	addExpr := func() {
		args = append(args, eargs...)
	}

	switch cond.Op {
	case domain.QueryOpExists:
		if isCore {
			return expr + " IS NOT NULL AND TRIM(CAST(" + expr + " AS TEXT)) != ''", nil
		}
		jp := jsonPathForField(cond.Field)
		return "json_type(props_json, ?) IS NOT NULL AND json_type(props_json, ?) != 'null' AND TRIM(CAST(json_extract(props_json, ?) AS TEXT)) NOT IN ('', '[]', '{}')",
			[]any{jp, jp, jp}

	case domain.QueryOpEmpty:
		if isCore {
			return expr + " IS NULL OR TRIM(CAST(" + expr + " AS TEXT)) = ''", nil
		}
		jp := jsonPathForField(cond.Field)
		return "json_type(props_json, ?) IS NULL OR json_type(props_json, ?) = 'null' OR TRIM(CAST(json_extract(props_json, ?) AS TEXT)) IN ('', '[]', '{}')",
			[]any{jp, jp, jp}

	case domain.QueryOpEq:
		if strings.TrimSpace(cond.Value) == "" {
			return buildConditionSQL(domain.QueryCondition{Field: cond.Field, Op: domain.QueryOpEmpty})
		}
		if b, ok := parseBoolToken(cond.Value); ok {
			addExpr()
			if b {
				return "LOWER(CAST(" + expr + " AS TEXT)) IN ('1', 'true')", args
			}
			return "LOWER(CAST(" + expr + " AS TEXT)) IN ('0', 'false')", args
		}
		if num, ok := domain.QueryNumber(cond.Value); ok {
			// One argument for each placeholder, in the order of the text below.
			addExpr()
			args = append(args, cond.Value)
			addExpr()
			addExpr()
			args = append(args, num)
			return "(LOWER(TRIM(CAST(" + expr + " AS TEXT))) = LOWER(?) OR (typeof(" + expr + ") IN ('integer','real') AND CAST(" + expr + " AS REAL) = ?))", args
		}
		addExpr()
		args = append(args, cond.Value)
		return "LOWER(TRIM(CAST(" + expr + " AS TEXT))) = LOWER(?)", args

	case domain.QueryOpNeq:
		if b, ok := parseBoolToken(cond.Value); ok {
			addExpr()
			addExpr()
			if b {
				return expr + " IS NULL OR LOWER(CAST(" + expr + " AS TEXT)) NOT IN ('1', 'true')", args
			}
			return expr + " IS NULL OR LOWER(CAST(" + expr + " AS TEXT)) NOT IN ('0', 'false')", args
		}
		addExpr()
		addExpr()
		args = append(args, cond.Value)
		return expr + " IS NULL OR LOWER(TRIM(CAST(" + expr + " AS TEXT))) != LOWER(?)", args

	case domain.QueryOpContains:
		addExpr()
		args = append(args, cond.Value)
		return "LOWER(CAST(" + expr + " AS TEXT)) LIKE '%' || LOWER(?) || '%'", args

	case domain.QueryOpGt, domain.QueryOpLt:
		op := ">"
		if cond.Op == domain.QueryOpLt {
			op = "<"
		}
		if num, ok := domain.QueryNumber(cond.Value); ok {
			addExpr()
			addExpr()
			addExpr()
			args = append(args, num)
			return expr + " IS NOT NULL AND TRIM(CAST(" + expr + " AS TEXT)) != '' AND CAST(" + expr + " AS REAL) " + op + " ?", args
		}
		addExpr()
		addExpr()
		addExpr()
		args = append(args, cond.Value)
		return expr + " IS NOT NULL AND TRIM(CAST(" + expr + " AS TEXT)) != '' AND LOWER(TRIM(CAST(" + expr + " AS TEXT))) " + op + " LOWER(?)", args

	case domain.QueryOpIn:
		// Each value is matched as "=" matches it, so booleans and numbers are found too.
		var anyOf []string
		for _, v := range cond.EffectiveValues() {
			clause, cargs := buildConditionSQL(domain.QueryCondition{Field: cond.Field, Op: domain.QueryOpEq, Value: v})
			anyOf = append(anyOf, "("+clause+")")
			args = append(args, cargs...)
		}
		return strings.Join(anyOf, " OR "), args
	}
	return "", nil
}

func parseBoolToken(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

// ExplainQuerySQL returns the parameterized SQLite JSON query and bound args for q.
func (s *Store) ExplainQuerySQL(q domain.Query) (string, []any) {
	return BuildRecordQuerySQL(q)
}

// QueryRecords executes q using SQLite json_extract pushdown for conditions and sorting,
// then applies Go-side filter verification, search matching, numeric-aware sorting, and limit.
func (s *Store) QueryRecords(ctx context.Context, q domain.Query) ([]domain.Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}

	sqlStr, sqlArgs := BuildRecordQuerySQL(q)
	rows, err := db.QueryContext(ctx, sqlStr, sqlArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Record
	for rows.Next() {
		var kind, id, raw, createdStr, updatedStr string
		var ep int64
		if err := rows.Scan(&kind, &id, &raw, &createdStr, &updatedStr, &ep); err != nil {
			return nil, err
		}
		rec, err := decodeRecord(kind, id, raw, createdStr, updatedStr, ep)
		if err != nil {
			return nil, err
		}
		if !q.MatchesFilters(rec) {
			continue
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Apply search matching via arrange without clobbering multi-column/numeric sorts.
	sorts := q.EffectiveSorts()
	noSortQ := q
	noSortQ.SortBy = ""
	noSortQ.Sorts = nil
	noSortQ.Limit = 0
	out = arrange(noSortQ, out, func(kind string) string {
		noun, _ := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: kind})
		return noun.NounSchema().EffectiveLabelProp()
	})
	if len(sorts) > 0 {
		sort.SliceStable(out, func(i, j int) bool {
			return domain.CompareRecordsByQuerySorts(out[i], out[j], sorts) < 0
		})
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

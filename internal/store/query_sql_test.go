package store_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestQueryRecordsJSONOperatorsCombinatorsAndSorting(t *testing.T) {
	st := openSeeded(t, false)
	ctx := context.Background()

	mustCreate(t, st, "task", "t-1", map[string]any{
		"title": "Build SQLite JSON Query Builder", "status": "in_progress", "priority": 2, "starred": true, "notes": "urgent query work",
	})
	mustCreate(t, st, "task", "t-2", map[string]any{
		"title": "Fix Table Column Clipping", "status": "todo", "priority": 10, "starred": false,
	})
	mustCreate(t, st, "task", "t-3", map[string]any{
		"title": "Archive Old Files", "status": "done", "priority": 1, "starred": true, "notes": "cleanup complete",
	})

	ids := func(recs []domain.Record) []string {
		out := make([]string, len(recs))
		for i, r := range recs {
			out[i] = r.ID
		}
		return out
	}

	// 1. Numeric > comparison + ascending numeric sort over JSON props.
	recs, err := st.QueryRecords(ctx, domain.Query{
		Kind:       "task",
		Conditions: []domain.QueryCondition{{Field: "priority", Op: domain.QueryOpGt, Value: "1"}},
		SortBy:     "priority",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(recs); !slices.Equal(got, []string{"t-1", "t-2"}) {
		t.Fatalf("priority > 1 asc = %v, want [t-1 t-2]", got)
	}

	// 2. AND combination: starred = true AND status != done.
	recs, err = st.List(ctx, domain.Query{
		Kind: "task",
		Conditions: []domain.QueryCondition{
			{Field: "starred", Op: domain.QueryOpEq, Value: "true"},
			{Field: "status", Op: domain.QueryOpNeq, Value: "done"},
		},
		Match: domain.QueryMatchAll,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(recs); !slices.Equal(got, []string{"t-1"}) {
		t.Fatalf("starred=true AND status!=done = %v, want [t-1]", got)
	}

	// 3. OR combination: status = todo OR priority < 2, sorted desc by priority.
	recs, err = st.QueryRecords(ctx, domain.Query{
		Kind: "task",
		Conditions: []domain.QueryCondition{
			{Field: "status", Op: domain.QueryOpEq, Value: "todo"},
			{Field: "priority", Op: domain.QueryOpLt, Value: "2"},
		},
		Match:  domain.QueryMatchAny,
		SortBy: "priority",
		Desc:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(recs); !slices.Equal(got, []string{"t-2", "t-3"}) {
		t.Fatalf("OR query desc = %v, want [t-2 t-3]", got)
	}

	// 4. contains, exists, empty, in operators.
	recs, err = st.QueryRecords(ctx, domain.Query{
		Kind:       "task",
		Conditions: []domain.QueryCondition{{Field: "notes", Op: domain.QueryOpContains, Value: "QUERY"}},
	})
	if err != nil || !slices.Equal(ids(recs), []string{"t-1"}) {
		t.Fatalf("notes contains QUERY = %v (err=%v), want [t-1]", ids(recs), err)
	}

	recs, err = st.QueryRecords(ctx, domain.Query{
		Kind:       "task",
		Conditions: []domain.QueryCondition{{Field: "notes", Op: domain.QueryOpEmpty}},
	})
	if err != nil || !slices.Equal(ids(recs), []string{"t-2"}) {
		t.Fatalf("notes empty = %v (err=%v), want [t-2]", ids(recs), err)
	}

	recs, err = st.QueryRecords(ctx, domain.Query{
		Kind:       "task",
		Conditions: []domain.QueryCondition{{Field: "notes", Op: domain.QueryOpExists}},
		SortBy:     "id",
	})
	if err != nil || !slices.Equal(ids(recs), []string{"t-1", "t-3"}) {
		t.Fatalf("notes exists = %v (err=%v), want [t-1 t-3]", ids(recs), err)
	}

	recs, err = st.QueryRecords(ctx, domain.Query{
		Kind:       "task",
		Conditions: []domain.QueryCondition{{Field: "status", Op: domain.QueryOpIn, Value: "todo, done"}},
		SortBy:     "id",
	})
	if err != nil || !slices.Equal(ids(recs), []string{"t-2", "t-3"}) {
		t.Fatalf("status in (todo, done) = %v (err=%v), want [t-2 t-3]", ids(recs), err)
	}

	// 5. ExplainQuerySQL emits parameterized json_extract SQL (never raw interpolated values).
	sqlStr, sqlArgs := st.ExplainQuerySQL(domain.Query{
		Kind:       "task",
		Conditions: []domain.QueryCondition{{Field: "status", Op: domain.QueryOpEq, Value: "todo"}},
	})
	if !strings.Contains(sqlStr, "json_extract(props_json, ?)") || len(sqlArgs) < 3 {
		t.Fatalf("ExplainQuerySQL = %q args=%v", sqlStr, sqlArgs)
	}
}

// The SQL may never drop a record that domain.MatchQueryCondition matches.
func TestQueryRecordsMatchesNumbersBooleansAndEmptyValues(t *testing.T) {
	st := openSeeded(t, false)
	mustCreate(t, st, "task", "t-1", map[string]any{"title": "one", "score": 2, "flag": true, "memo": "nan"})
	mustCreate(t, st, "task", "t-2", map[string]any{"title": "two", "score": 2.5, "flag": false, "memo": ""})
	mustCreate(t, st, "task", "t-3", map[string]any{"title": "three", "score": 10})

	for _, tc := range []struct {
		field, op, value string
		want             []string
	}{
		{"score", domain.QueryOpEq, "2", []string{"t-1"}},
		{"score", domain.QueryOpEq, "2.0", []string{"t-1"}},
		{"score", domain.QueryOpIn, "2.50, 10", []string{"t-2", "t-3"}},
		{"flag", domain.QueryOpIn, "true", []string{"t-1"}},
		{"flag", domain.QueryOpIn, "true, false", []string{"t-1", "t-2"}},
		{"memo", domain.QueryOpEq, "", []string{"t-2", "t-3"}},
		{"memo", domain.QueryOpEq, "NaN", []string{"t-1"}},
		{"score", domain.QueryOpGt, "NaN", nil},
		{"score", domain.QueryOpLt, "Inf", []string{"t-1", "t-2", "t-3"}},
	} {
		recs, err := st.QueryRecords(context.Background(), domain.Query{
			Kind: "task", SortBy: "id",
			Conditions: []domain.QueryCondition{{Field: tc.field, Op: tc.op, Value: tc.value}},
		})
		if err != nil {
			t.Errorf("%s %s %q: %v", tc.field, tc.op, tc.value, err)
			continue
		}
		var got []string
		for _, r := range recs {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %s %q = %v, want %v", tc.field, tc.op, tc.value, got, tc.want)
		}
	}
}

// A limit gives the first records of the same list without one, whoever does the cutting.
func TestListLimitIsTheStartOfTheWholeList(t *testing.T) {
	t.Parallel()
	st := openSeeded(t, false)
	for i, archived := range []any{nil, true, false, "true", "false", "1", "yes", "YES", "", 1, 0, 2.5, []any{"x"}, map[string]any{"a": 1}} {
		mustCreate(t, st, "limited", fmt.Sprintf("l-%02d", i), map[string]any{
			"title": fmt.Sprintf("Record %d", 20-i), "archived": archived, "status": []string{"Todo", "done"}[i%2], "tags": []string{"red", "blue"}[i%2 : i%2+1],
		})
	}
	for name, q := range map[string]domain.Query{
		"plain":           {},
		"with archived":   {IncludeArchived: true},
		"only archived":   {Filters: map[string]string{"archived": "true"}},
		"filter":          {Filters: map[string]string{"status": "todo"}},
		"empty filter":    {Filters: map[string]string{"status": ""}},
		"tag":             {Tag: "blue"},
		"search":          {Search: "record 1"},
		"sort":            {SortBy: "title"},
		"sorts":           {Sorts: []domain.QuerySort{{Field: "title", Desc: true}}},
		"condition":       {Conditions: []domain.QueryCondition{{Field: "status", Op: domain.QueryOpEq, Value: "done"}}},
		"with every kind": {IncludeArchived: true, Filters: map[string]string{"kind": "limited"}},
	} {
		if name != "with every kind" {
			q.Kind = "limited"
		}
		whole, err := st.List(context.Background(), q)
		if err != nil || len(whole) < 2 {
			t.Fatalf("%s: %d records (%v)", name, len(whole), err)
		}
		for limit := 1; limit <= len(whole)+1; limit++ {
			q.Limit = limit
			got, err := st.List(context.Background(), q)
			if want := whole[:min(limit, len(whole))]; err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: the first %d are %v, want %v (%v)", name, limit, got, want, err)
			}
		}
	}
}

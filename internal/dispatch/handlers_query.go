package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"bright/internal/domain"
)

func (d *Dispatcher) dispatchQueryAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "query.run":
		q, savedTitle, err := d.buildQueryFromArgs(ctx, args)
		if err != nil {
			return Result{}, true, err
		}
		recs, err := d.store.QueryRecords(ctx, q)
		if err != nil {
			return Result{}, true, err
		}
		sqlStr, _ := d.store.ExplainQuerySQL(q)
		summary := domain.FormatQuerySummary(q)
		if savedTitle != "" {
			summary = savedTitle + " (" + summary + ")"
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d record(s) matched · %s", len(recs), summary),
			Data:     recs,
			Meta: map[string]any{
				"count":   len(recs),
				"summary": summary,
				"sql":     sqlStr,
			},
		}, true, nil

	case "query.save":
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		targetKind := strings.TrimSpace(strArg(args, "targetKind"))
		if targetKind == "" {
			targetKind = strings.TrimSpace(strArg(args, "kind"))
		}
		if targetKind == "" {
			return Result{}, true, errors.New("targetKind is required")
		}
		conds, err := parseQueryArgsConditions(args)
		if err != nil {
			return Result{}, true, err
		}
		q := domain.Query{
			Kind:            targetKind,
			Conditions:      conds,
			Match:           domain.NormalizeQueryMatch(strArg(args, "match")),
			SortBy:          strings.TrimSpace(strArg(args, "sortBy")),
			Desc:            strings.EqualFold(strings.TrimSpace(strArg(args, "sortDir")), "desc") || boolArg(args, "desc", false),
			Search:          strings.TrimSpace(strArg(args, "search")),
			Tag:             strings.TrimSpace(strArg(args, "tag")),
			Limit:           intArg(args, "limit"),
			IncludeArchived: boolArg(args, "includeArchived", false),
		}
		props := domain.QueryRecordProps(title, strings.TrimSpace(strArg(args, "description")), q)
		rec, err := d.store.Create(ctx, "query", "", props)
		if err != nil {
			return Result{}, true, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Saved query %q (%s)", rec.Title(), domain.FormatQuerySummary(q)),
			Done:     rec,
		}, true, nil

	case "query.list":
		q := domain.Query{Kind: "query"}
		if tk := strings.TrimSpace(strArg(args, "targetKind")); tk != "" {
			q.Filters = map[string]string{"targetKind": tk}
		}
		recs, err := d.store.List(ctx, q)
		if err != nil {
			return Result{}, true, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d saved query record(s)", len(recs)),
			Data:     recs,
		}, true, nil

	case "query.open":
		id := strings.TrimSpace(strArg(args, "id"))
		if id == "" {
			return Result{}, true, errors.New("query id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "query", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		q := domain.QueryFromRecord(rec)
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Opened query %q in Data Explorer (%s)", rec.Title(), domain.FormatQuerySummary(q)),
			Done:     rec,
			UIEffect: "data.apply_query",
		}, true, nil
	}
	return Result{}, false, nil
}

func (d *Dispatcher) buildQueryFromArgs(ctx context.Context, args map[string]any) (domain.Query, string, error) {
	var q domain.Query
	var savedTitle string
	if id := strings.TrimSpace(strArg(args, "id")); id != "" {
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "query", ID: id})
		if err != nil {
			return domain.Query{}, "", err
		}
		q = domain.QueryFromRecord(rec)
		savedTitle = rec.Title()
	}
	if kind := strings.TrimSpace(strArg(args, "kind")); kind != "" {
		q.Kind = kind
	}
	if extra, err := parseQueryArgsConditions(args); err != nil {
		return domain.Query{}, "", err
	} else if len(extra) > 0 {
		q.Conditions = append(q.Conditions, extra...)
	}
	if m := strings.TrimSpace(strArg(args, "match")); m != "" {
		q.Match = domain.NormalizeQueryMatch(m)
	}
	if sb := strings.TrimSpace(strArg(args, "sortBy")); sb != "" {
		q.SortBy = sb
	}
	if _, hasDesc := args["desc"]; hasDesc {
		q.Desc = boolArg(args, "desc", false)
	}
	if sd := strings.TrimSpace(strArg(args, "sortDir")); sd != "" {
		q.Desc = strings.EqualFold(sd, "desc")
	}
	if s := strings.TrimSpace(strArg(args, "search")); s != "" {
		q.Search = s
	}
	if tag := strings.TrimSpace(strArg(args, "tag")); tag != "" {
		q.Tag = tag
	}
	if lim := intArg(args, "limit"); lim > 0 {
		q.Limit = lim
	}
	if _, hasArch := args["includeArchived"]; hasArch {
		q.IncludeArchived = boolArg(args, "includeArchived", false)
	}
	return q, savedTitle, nil
}

func parseQueryArgsConditions(args map[string]any) ([]domain.QueryCondition, error) {
	var out []domain.QueryCondition
	if raw, ok := args["conditions"]; ok && raw != nil {
		parsed, err := domain.ParseQueryConditions(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, parsed...)
	}
	if field := strings.TrimSpace(strArg(args, "field")); field != "" {
		op := domain.NormalizeQueryOp(strArg(args, "op"))
		if op == "" {
			return nil, fmt.Errorf("unsupported query operator %q", strArg(args, "op"))
		}
		c := domain.QueryCondition{
			Field: field,
			Op:    op,
			Value: strArg(args, "value"),
		}
		norm, ok := c.Normalized()
		if !ok {
			return nil, fmt.Errorf("invalid condition for field %q", field)
		}
		out = append(out, norm)
	}
	return out, nil
}

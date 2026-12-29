// Package storeport gives the session of a window its records from the store.
package storeport

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"

	"ofam.dev/mabuchii/internal/appstate"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-tui/value"
)

var _ appstate.Records = Records{}

// Records is the store as the session of a window sees it.
type Records struct{ store *store.Store }

func New(st *store.Store) Records { return Records{store: st} }

func (r Records) Read(ref value.Ref) (out value.Loaded[value.Record]) {
	rec, err := r.store.Get(context.Background(), domain.Ref(ref))
	if err == nil {
		out.Value, err = recordValue(rec)
	}
	return loadedOr(out, err)
}

func (r Records) Query(q appstate.Query) (out value.Loaded[appstate.RecordList]) {
	ask := domain.Query{Kind: q.Kind, Search: q.Search, Limit: q.Limit}
	for _, c := range q.Where {
		cond := domain.QueryCondition{Field: c.Property, Op: c.Op, Value: c.Value.String()}
		if list, ok := c.Value.List(); ok {
			for _, v := range list {
				cond.Values = append(cond.Values, v.String())
			}
		}
		ask.Conditions = append(ask.Conditions, cond)
	}
	for _, by := range q.Sort {
		ask.Sorts = append(ask.Sorts, domain.QuerySort{Field: by.Property, Desc: by.Descending})
	}
	out.Value.Epoch = appstate.Epoch{Scope: appstate.Scope(q.Kind), Number: r.store.Epoch()} // before, so that it is never too new
	recs, err := r.store.List(context.Background(), ask)
	for _, rec := range recs {
		one, wrong := recordValue(rec)
		out.Value.Records, err = append(out.Value.Records, one), errors.Join(err, wrong)
	}
	return loadedOr(out, err)
}

func loadedOr[T any](out value.Loaded[T], err error) value.Loaded[T] {
	if out.State = value.Ready; err != nil {
		out.State, out.Err = value.Failed, err
	}
	return out
}

func recordValue(rec domain.Record) (value.Record, error) {
	raw, err := json.Marshal(rec.Props)
	var props value.Fields
	if err == nil {
		err = props.UnmarshalJSON(raw)
	}
	core := []value.Field{
		{Name: "id", Value: value.TextOf(rec.ID)}, {Name: "kind", Value: value.TextOf(rec.Kind)},
		{Name: "createdAt", Value: value.TimeOf(rec.CreatedAt)}, {Name: "updatedAt", Value: value.TimeOf(rec.UpdatedAt)},
	}
	return value.Record{Ref: value.Ref(rec.Ref()), Fields: append(core, props...)}, err
}

// Commit saves one record after the other, since the store has no change of several. One that fails does not
// keep back the others: the error names it. The receipt is that of the last change.
func (r Records) Commit(ctx context.Context, cmd appstate.CommitCommand) (appstate.Receipt, error) {
	var last atomic.Int64
	var failed error
	for _, op := range cmd.Ops {
		patch, ok := op.(value.OpPatch)
		if !ok {
			failed = errors.Join(failed, errors.New("the store takes only changes of properties here"))
			continue
		}
		ref := domain.Ref(patch.Ref)
		set := map[string]any{}
		raw, err := value.Fields(patch.Set).MarshalJSON()
		if err == nil {
			err = json.Unmarshal(raw, &set)
		}
		if err == nil {
			stop := r.store.Subscribe(func(ev domain.Event) {
				if ev.Ref == ref && ev.Seq > 0 {
					last.Store(ev.Seq)
				}
			})
			_, err = r.store.Patch(ctx, ref, set)
			stop()
		}
		if err != nil {
			failed = errors.Join(failed, errors.New(cmd.Summary+": "+ref.String()+": "+err.Error()))
		}
	}
	return appstate.Receipt{Change: appstate.ChangeSetID(last.Load()), Undo: last.Load() > 0}, failed
}

func (r Records) Subscribe(changed func(value.Ref, int64)) {
	r.store.Subscribe(func(ev domain.Event) { changed(value.Ref(ev.Ref), r.store.Epoch()) })
}

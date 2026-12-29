package dispatch

import (
	"context"
	"fmt"
	"reflect"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/view"
)

// viewLibrary is what the store and the catalog have for checking a view.
type viewLibrary struct {
	ctx     context.Context
	st      *store.Store
	specs   func(context.Context) []catalog.ActionSpec
	schemas []domain.NounSchema
	views   map[string]domain.Record
	actions []string
}

func (d *Dispatcher) viewLibrary(ctx context.Context) (*viewLibrary, error) {
	schemas, err := d.store.NounSchemas(ctx)
	if err != nil {
		return nil, err
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "view", SortBy: "id", IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	views := map[string]domain.Record{}
	for _, rec := range recs {
		views[rec.ID] = rec
	}
	return &viewLibrary{ctx: ctx, st: d.store, specs: d.AllActionSpecs, schemas: schemas, views: views}, nil
}

func (l *viewLibrary) Schemas() []domain.NounSchema { return l.schemas }

func (l *viewLibrary) View(id string) (domain.Record, bool) {
	rec, ok := l.views[id]
	return rec, ok
}

func (l *viewLibrary) ViewIDs() []string {
	var out []string
	for id := range l.views {
		out = append(out, id)
	}
	return out
}

func (l *viewLibrary) Holds(kinds []string, prop string) bool {
	has, err := l.st.HasProperty(l.ctx, kinds, prop)
	return err == nil && has
}

func (l *viewLibrary) Actions() []string {
	if l.actions == nil {
		for _, spec := range l.specs(l.ctx) {
			l.actions = append(l.actions, spec.ID)
		}
	}
	return l.actions
}

// checkView keeps a layout that cannot be drawn as it was meant out of the store, whoever
// writes it. A view that is already wrong can still be changed, as long as it gets no worse.
func (d *Dispatcher) checkView(ctx context.Context, before, after domain.Record) error {
	same := func(prop string) bool { return reflect.DeepEqual(before.Props[prop], after.Props[prop]) }
	if before.ID != "" && same("layout") && same("noun") && same("shape") {
		return nil
	}
	if domain.FormatValue(before.Props["layout"]) == "" && domain.FormatValue(after.Props["layout"]) == "" {
		return nil // a new view can get its layout later
	}
	lib, err := d.viewLibrary(ctx)
	if err != nil {
		return err
	}
	old := view.Report{}
	if domain.FormatValue(before.Props["layout"]) != "" {
		old = view.Check(before, lib)
	}
	if err := view.Check(after, lib).Added(old); err != nil {
		return fmt.Errorf("view %s is not saved. %w", after.ID, err)
	}
	return nil
}

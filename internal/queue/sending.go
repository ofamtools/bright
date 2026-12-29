package queue

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// GivenBackError means that something would go out that a person gave back meanwhile.
type GivenBackError struct{ titles []string }

func (e *GivenBackError) Error() string {
	return "given back meanwhile, so this has to begin again without it: " + strings.Join(e.titles, ", ")
}

// Sending says that a run sends its entries out now. isIn says of a commit whether it goes along. From
// then on none of them can be given back. When one was given back before, nothing may go: that is a
// GivenBackError. notSent takes the word back when nothing went out.
func Sending(ctx context.Context, st *store.Store, runID string, isIn func(commit string) bool) (notSent func(), err error) {
	none := func() {}
	if runID == "" {
		return none, nil
	}
	all, err := takenBy(ctx, st, runID)
	if err != nil {
		return none, err
	}
	all = slices.DeleteFunc(all, func(e domain.Record) bool {
		return isOneOf(e, domain.EntryTaken, domain.EntryGivenBack) != nil || !isIn(e.StringProp("readyCommit"))
	})
	var marked []string
	notSent = func() {
		ctx := context.WithoutCancel(ctx)
		for _, id := range marked {
			_, _ = change(ctx, st, id, map[string]any{"sendingAt": nil}, domain.EntryTaken)
		}
	}
	var back []string
	for _, e := range all {
		// In one go with the look at its state: who gives it back comes before this, or too late.
		_, err := change(ctx, st, e.ID, map[string]any{"sendingAt": stamp(time.Now())}, domain.EntryTaken)
		var other *StateError
		switch {
		case err == nil:
			marked = append(marked, e.ID)
		case errors.As(err, &other):
			back = append(back, fmt.Sprintf("%q", e.Title()))
		default:
			notSent()
			return none, err
		}
	}
	if len(back) > 0 {
		notSent()
		return none, &GivenBackError{titles: back}
	}
	return notSent, nil
}

// WentOut is Done for a run that used the entry. When a person gave the entry back and it was too late
// for that, it is in all the same, and it says so.
func WentOut(ctx context.Context, st *store.Store, runID, entryID string) error {
	err := Done(ctx, st, entryID)
	var other *StateError
	if !errors.As(err, &other) || !other.is(domain.EntryGivenBack) {
		return err
	}
	all, terr := takenBy(ctx, st, runID)
	if terr != nil {
		return terr
	}
	i := slices.IndexFunc(all, func(e domain.Record) bool { return e.ID == entryID })
	if i < 0 {
		return err
	}
	why := "It was given back too late, and went out all the same\n" + all[i].StringProp("reason")
	return move(ctx, st, entryID, to(domain.EntryDone, strings.TrimSpace(why), time.Now()), domain.EntryGivenBack)
}

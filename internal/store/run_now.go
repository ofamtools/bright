package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
)

// RunNow is a run, or the one that goes on from it after a restart. An agent that outlived the
// restart, and whoever noted the ID before, know only the first one.
func (s *Store) RunNow(ctx context.Context, id string) (domain.Record, error) {
	run, err := s.Get(ctx, domain.Ref{Kind: "run", ID: id})
	if err != nil {
		return run, err
	}
	run = domain.RunNow(run, func(id string) (domain.Record, bool) {
		next, getErr := s.Get(ctx, domain.Ref{Kind: "run", ID: id})
		if getErr != nil && !errors.Is(getErr, ErrNotFound) {
			err = getErr
		}
		return next, getErr == nil
	})
	return run, err
}

// RunAndBefore is a run and those that it goes on from, the newest first. What was deleted is left out.
func (s *Store) RunAndBefore(ctx context.Context, id string) (runs []domain.Record, err error) {
	for seen := map[string]bool{"": true}; !seen[id]; {
		seen[id] = true
		run, err := s.Get(ctx, domain.Ref{Kind: "run", ID: id})
		if errors.Is(err, ErrNotFound) {
			break
		}
		if err != nil {
			return runs, err
		}
		runs, id = append(runs, run), run.StringProp("goesOnFrom")
	}
	return runs, nil
}

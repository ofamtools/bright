package store

import (
	"context"
	"errors"

	"bright/internal/domain"
)

// RunNow is a run, or the one that goes on from it after a restart. An agent that outlived the
// restart, and whoever noted the ID before, know only the first one. A run names the next one before
// that has its record, so until then it is still the run itself.
func (s *Store) RunNow(ctx context.Context, id string) (domain.Record, error) {
	run, err := s.Get(ctx, domain.Ref{Kind: "run", ID: id})
	for seen := map[string]bool{id: true}; err == nil; {
		next := run.StringProp("goesOnAs")
		if next == "" || seen[next] {
			break
		}
		seen[next] = true
		later, err := s.Get(ctx, domain.Ref{Kind: "run", ID: next})
		if errors.Is(err, ErrNotFound) {
			break
		}
		if err != nil {
			return run, err
		}
		run = later
	}
	return run, err
}

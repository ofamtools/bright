package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// ApplySeedBatchOnce runs fn at most once per store, tracked by the first-class
// inspectable record `seed:<batchID>`. If `seed:<batchID>` already exists, it
// skips fn cleanly and returns (false, nil) so user edits and deletions are
// never overwritten or resurrected on subsequent startups.
func ApplySeedBatchOnce(ctx context.Context, s *Store, batchID, title, version string, fn func() (int, error)) (bool, error) {
	if s == nil {
		return false, errors.New("store is required")
	}
	batchID = strings.TrimSpace(batchID)
	if batchID == "" {
		return false, errors.New("seed batchID is required")
	}

	markerRef := domain.Ref{Kind: "seed", ID: batchID}
	if _, err := s.Get(ctx, markerRef); err == nil {
		return false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return false, err
	}

	appliedCount := 0
	if fn != nil {
		n, err := fn()
		if err != nil {
			return false, err
		}
		appliedCount = n
	}

	if strings.TrimSpace(title) == "" {
		title = batchID
	}
	_, err := s.Create(ctx, "seed", batchID, map[string]any{
		"title":        title,
		"version":      version,
		"appliedAt":    time.Now().UTC().Format(time.RFC3339),
		"appliedCount": appliedCount,
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

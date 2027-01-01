package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store/projectnorm"
	"ofam.dev/mabuchii/internal/store/tailor"
)

// EnsureTailorRoot returns the active root task and root lane for "Tailor every noun",
// creating whichever is missing. If a root exists in archived form, it is unarchived
// rather than duplicated.
func (s *Store) EnsureTailorRoot(ctx context.Context, projectID string) (taskRec, laneRec domain.Record, err error) {
	return tailor.EnsureRoot(ctx, s, projectID)
}

// EnsureNounTailor ensures that nounRec has its own child task and child lane under
// "Tailor every noun" whenever an active Tailor root already exists in the store.
// Archived Tailor roots or children are respected and never recreated unasked.
func (s *Store) EnsureNounTailor(ctx context.Context, nounRec domain.Record) (taskRec, laneRec domain.Record, err error) {
	return tailor.EnsureNoun(ctx, s, nounRec)
}

// ensureNounTailors runs EnsureNounTailor across a batch of newly created nouns
// while scanning tasks and lanes at most once.
func (s *Store) ensureNounTailors(ctx context.Context, nouns []domain.Record) {
	tailor.EnsureNouns(ctx, s, nouns)
}

// SyncAllNounTailors ensures every noun record in the store has a child task and lane
// under "Tailor every noun" using a single scan of tasks and lanes (zero writes when
// nothing is missing). When createRoot is false, it only runs if an active Tailor root
// already exists.
func (s *Store) SyncAllNounTailors(ctx context.Context, createRoot bool, projectID string) (int, error) {
	return tailor.SyncAll(ctx, s, createRoot, projectID)
}

// AddMissingAction creates a missing-action task under the noun's Tailor task (creating
// the Tailor root and noun task/lane if absent). Works even when the noun's Tailor task
// is already marked done.
func (s *Store) AddMissingAction(ctx context.Context, nounKind, title, details string) (domain.Record, error) {
	return tailor.AddMissingAction(ctx, s, nounKind, title, details)
}

func (s *Store) finishSeedDefaults(ctx context.Context) error {
	if err := s.BackfillPipelineStepRelations(ctx); err != nil {
		return err
	}
	if _, err := ApplySeedBatchOnce(Automatic(ctx), s, "single-main-project-v1", "Single Main Project on Tasks & Checklist Items", "1", func() (int, error) { return projectnorm.NormalizeAll(Automatic(ctx), s) }); err != nil {
		return err
	}
	_, err := s.SyncAllNounTailors(ctx, false, "")
	return err
}

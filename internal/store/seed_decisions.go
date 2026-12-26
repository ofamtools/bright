package store

import (
	"context"

	"bright/internal/domain"
)

// repairOwnerQuestions puts the owner's questions right that were saved as an agent's: only
// their direction was given, and the kind was filled in as "for_me". IDs, links and dates stay,
// and a second run finds nothing to do.
func repairOwnerQuestions(ctx context.Context, s *Store) error {
	recs, err := s.List(ctx, domain.Query{Kind: "question", IncludeArchived: true})
	if err != nil {
		return err
	}
	for _, q := range recs {
		if domain.AskKind(q) == domain.AskQuestion && q.StringProp("questionKind") == "for_me" {
			if err := s.CorrectStatus(ctx, q, "questionKind", "my_question"); err != nil {
				return err
			}
		}
	}
	return nil
}

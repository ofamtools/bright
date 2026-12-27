package store

import (
	"context"
	"errors"

	"bright/internal/domain"
)

// seedMissingNounMinorModes ensures every MinorMode declared by built-in NounSchemas
// exists as a first-class inspectable `mode` record.
func seedMissingNounMinorModes(ctx context.Context, s *Store) error {
	modes := map[string]map[string]any{
		"minor.attachment": {
			"title":       "Attachment Mode",
			"targetKind":  "attachment",
			"enabled":     true,
			"priority":    68,
			"description": "Contextual actions for clipboard and file attachments linked to turns and tasks.",
		},
		"minor.cli_action": {
			"title":       "CLI Action Mode",
			"targetKind":  "cli_action",
			"enabled":     true,
			"priority":    68,
			"description": "Contextual actions for registered local CLI actions and external command wrappers.",
		},
		"minor.extension": {
			"title":       "Extension Mode",
			"targetKind":  "extension",
			"enabled":     true,
			"priority":    68,
			"description": "Contextual actions for discovered Bright extensions and plugin integrations.",
		},
		"minor.verb": {
			"title":       "Composed Verb Mode",
			"targetKind":  "verb",
			"enabled":     true,
			"priority":    68,
			"description": "Contextual actions for user-defined composed verbs.",
		},
	}
	for id, props := range modes {
		if _, err := s.Get(ctx, domain.Ref{Kind: "mode", ID: id}); err == nil {
			continue
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		if _, err := s.Upsert(ctx, "mode", id, props); lockedOut(err) != nil {
			return err
		}
	}
	return nil
}

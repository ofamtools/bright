package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// seedFolderLists says once in the noun of an older database that the dirs of a project are
// folders. What the noun says already stays.
func seedFolderLists(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "folder-lists-v1", "The Folders of a Project Are Places", "1", func() (int, error) {
		rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "project"})
		if err != nil {
			return 0, nil // the user removed this noun
		}
		props, _ := rec.Props["properties"].([]any)
		for _, p := range props {
			have, _ := p.(map[string]any)
			if have["name"] != "dirs" || domain.FormatValue(have["listOf"]) != "" {
				continue
			}
			have["listOf"] = domain.ListOfFolders
			_, err := s.Patch(ctx, rec.Ref(), map[string]any{"properties": props})
			return 1, err
		}
		return 0, nil
	})
	return err
}

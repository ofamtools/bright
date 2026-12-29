package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// seedNounComposition non-destructively wires composable noun metadata (`also`) on legacy
// databases and relaxes legacy `focusedKind==file` guards on built-in `minor.file` bindings.
func seedNounComposition(ctx context.Context, s *Store) error {
	// Non-destructively attach default compositions on existing databases when `also` is unset.
	// An empty list is a choice of the owner: that noun composes nothing.
	for kind, also := range map[string][]string{
		"attachment": {"file", "image", "clipboard"},
		"image":      {"file"},
	} {
		if rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
			if rec.Props["also"] == nil {
				if _, err := s.SetProperty(ctx, rec.Ref(), "also", also); lockedOut(err) != nil {
					return err
				}
			}
		}
	}

	// Non-destructively relax legacy `focusedKind==file` guards on built-in `minor.file` bindings
	// so composed nouns (`attachment`, `image`, etc.) inherit `minor.file` keybindings cleanly.
	for _, id := range []string{
		"spec.file.open_bright",
		"spec.file.open_os",
		"spec.file.reveal",
		"spec.file.copy_path",
		"spec.file.copy_dirname",
		"spec.file.copy_basename",
		"spec.file.edit",
	} {
		if bRec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: id}); err == nil {
			if bRec.BoolProp("builtin") && bRec.StringProp("when") == "focusedKind==file" {
				if _, err := s.SetProperty(ctx, bRec.Ref(), "when", ""); lockedOut(err) != nil {
					return err
				}
			}
		}
	}
	return nil
}

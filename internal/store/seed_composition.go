package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// seedNounComposition non-destructively wires composable noun metadata (`also`) on legacy
// databases and aligns built-in `minor.file` / `minor.dir` binding guards for composed nouns.
func seedNounComposition(ctx context.Context, s *Store) error {
	// Non-destructively attach default compositions on existing databases when `also` is unset.
	// An empty list is a choice of the owner: that noun composes nothing.
	for kind, also := range map[string][]string{
		"attachment": {"file", "image", "clipboard"},
		"image":      {"file"},
		"document":   {"file"},
		"code_file":  {"file"},
		"video":      {"file"},
		"worktree":   {"dir"},
		"repo":       {"dir"},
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
	// so composed nouns (`attachment`, `image`, `document`, `code_file`, `video`) inherit
	// `minor.file` keybindings cleanly without colliding with noun-specific `o` bindings.
	for _, id := range []string{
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
	for _, up := range []struct {
		id     string
		old    []string
		target string
	}{
		{
			id:     "spec.file.open_mabuchii",
			old:    []string{"", "focusedKind==file"},
			target: "focusedKind!=document && focusedKind!=video",
		},
		{
			id:     "spec.dir.open_mabuchii",
			old:    []string{"", "focusedKind==dir"},
			target: "page!=worktrees && page!=repos",
		},
		{
			id:     "spec.dir.reveal",
			old:    []string{"", "focusedKind==dir"},
			target: "page!=worktrees && page!=repos && page!=dirty",
		},
	} {
		if bRec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: up.id}); err == nil && bRec.BoolProp("builtin") {
			cur := bRec.StringProp("when")
			for _, legacy := range up.old {
				if cur == legacy {
					if _, err := s.SetProperty(ctx, bRec.Ref(), "when", up.target); lockedOut(err) != nil {
						return err
					}
					break
				}
			}
		}
	}
	return nil
}

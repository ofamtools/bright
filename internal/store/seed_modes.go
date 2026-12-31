package store

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// dropRedundantModeGuards takes out of the saved built-in keys the guard that their mode already
// is: `focusedKind==task` in `minor.task`, and `page==tasks` in `minor.page.tasks`. It changes
// only what then says what this build brings, so a mode or guard that the user changed stays.
func dropRedundantModeGuards(ctx context.Context, s *Store) error {
	saved, err := s.List(ctx, domain.Query{Kind: "binding", IncludeArchived: true})
	if err != nil {
		return err
	}
	for _, rec := range saved {
		b, ok := Default(rec.Ref())
		when := rec.StringProp("when")
		if !ok || !rec.BoolProp("builtin") || rec.StringProp("mode") != b.Mode || when == b.When || withoutModeGuard(b.Mode, when) != b.When {
			continue
		}
		if _, err := s.SetProperty(Automatic(ctx), rec.Ref(), "when", b.When); lockedOut(err) != nil {
			return err
		}
	}
	return nil
}

// withoutModeGuard is when without the clauses that say again what mode says.
func withoutModeGuard(mode, when string) string {
	if strings.HasPrefix(mode, "minor.trait.") {
		return when
	}
	guard := "focusedKind==" + strings.TrimPrefix(mode, "minor.")
	if rest, ok := strings.CutPrefix(mode, "minor.page."); ok {
		page, _, _ := strings.Cut(rest, ".")
		guard = "page==" + page
	} else if !strings.HasPrefix(mode, "minor.") {
		return when
	}
	var branches []string
	for _, branch := range strings.Split(when, "||") {
		var clauses []string
		for _, clause := range strings.Split(branch, "&&") {
			if clause = strings.TrimSpace(clause); clause != guard {
				clauses = append(clauses, clause)
			}
		}
		if len(clauses) == 0 {
			return "" // this branch always holds, so the others do not matter
		}
		branches = append(branches, strings.Join(clauses, " && "))
	}
	return strings.Join(branches, " || ")
}

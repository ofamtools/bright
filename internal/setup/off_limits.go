package setup

import (
	"context"

	"ofam.dev/mabuchii/internal/store"
)

// offLimits tells an agent what must not be started on this machine. Nothing when the list is
// empty.
func offLimits(ctx context.Context, st *store.Store) string {
	if st == nil {
		return ""
	}
	list, err := st.OffLimits(ctx)
	if err != nil || list.Empty() {
		return ""
	}
	return "\n" + list.Note() + "\n"
}

// SkillFor is the skill text with what is off limits on this machine now.
func SkillFor(ctx context.Context, dbPath string) string {
	st, err := store.OpenReadOnly(dbPath)
	if err != nil {
		return SkillMarkdown // no database yet, so no list
	}
	defer st.Close()
	return SkillMarkdown + offLimits(ctx, st)
}

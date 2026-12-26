package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"bright/internal/buildinfo"
	"bright/internal/domain"
)

// The daemon moves the saved data on when it starts, and nobody else does while it runs. So a
// newer window or command can miss records that come with its own version.

// SavedBy is the newest release that moved the saved data on, by the changes that it wrote. It
// is empty for data from before Bright kept its changes, and for new data.
func (s *Store) SavedBy(ctx context.Context) (string, error) {
	recs, err := s.List(ctx, domain.Query{Kind: "change", IncludeArchived: true})
	if err != nil {
		return "", err
	}
	newest := ""
	for _, rec := range recs {
		if v := rec.StringProp("version"); newest == "" || buildinfo.Newer(v, newest) {
			newest = v
		}
	}
	return newest, nil
}

// NotSaved says why ref is not there, when it comes with this version and the daemon has not
// moved the saved data on yet. Any other error stays as it is.
func (s *Store) NotSaved(ctx context.Context, ref domain.Ref, err error) error {
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	if _, ok := Default(ref); !ok {
		return err
	}
	saved, serr := s.SavedBy(ctx)
	needs, listed := CameWith(ref)
	if !listed {
		needs = buildinfo.Current().Release()
	}
	if serr != nil || !buildinfo.Newer(needs, saved) {
		return err // it was deleted, or nobody knows
	}
	return &notSavedError{what: "the " + ref.Kind + " " + ref.ID, needs: needs, saved: saved, err: err}
}

// NotAnother is for a name that was looked up and gave found or err. What comes with this
// version and is not saved yet must not end up as another record with a name like it.
func (s *Store) NotAnother(ctx context.Context, asked domain.Ref, found domain.Record, err error) error {
	if err == nil && found.ID == asked.ID {
		return nil
	}
	if missing := s.NotSaved(ctx, asked, ErrNotFound); missing != ErrNotFound {
		return missing
	}
	return err
}

type notSavedError struct {
	what, needs, saved string
	err                error
}

func (e *notSavedError) Error() string { return Follows(e.what, e.needs, e.saved) }
func (e *notSavedError) Unwrap() error { return e.err }

// Follows is the one sentence for all that has to wait for the daemon.
func Follows(what, needs, daemon string) string {
	return fmt.Sprintf("%s needs %s; the daemon is %s and follows when no pipeline is at work; g U does it now", what, needs, daemon)
}

// CameWith is the release that brought a setting, binding or noun of this build. What no
// release has listed is older than the lists, or so new that it is not in them yet.
func CameWith(ref domain.Ref) (version string, listed bool) {
	for _, entry := range buildinfo.Changelog() {
		r, ok := buildinfo.Release(entry.Version)
		if !ok {
			continue
		}
		items := map[string][]domain.ReleaseItem{"binding": r.Keys, "setting": r.Settings, "noun": r.Nouns}[ref.Kind]
		if slices.ContainsFunc(items, func(it domain.ReleaseItem) bool { return it.What == domain.ReleaseNew && it.Now.ID == ref.ID }) {
			return entry.Version, true
		}
	}
	return "", false
}

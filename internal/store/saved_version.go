package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

// The daemon moves the saved data on when it starts, and nobody else does while it runs. So a
// newer window or command can miss records that come with its own version.

const dataVersionKind = "data_version"

func dataVersionRef() domain.Ref { return domain.Ref{Kind: dataVersionKind, ID: "mabuchii"} }

func dataVersionNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        dataVersionKind,
		LabelProp:   "title",
		Plural:      "Data Versions",
		Icon:        "◷",
		Color:       "sky",
		Description: "The release of Mabuchii whose keys, settings and nouns are saved here. The daemon writes it when it has added all of them.",
		Columns:     []string{"title", "version"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "version", Type: domain.PropString},
		},
	}
}

// MoveOn adds what this version brings, and then notes its release. Data of a newer version stay
// as they are.
func (s *Store) MoveOn(ctx context.Context) error {
	saved, err := s.SavedBy(ctx)
	if err != nil || buildinfo.NewerThanRunning(saved) {
		return err
	}
	if err := SeedDefaults(ctx, s); err != nil {
		return err
	}
	here := buildinfo.Current().Release()
	if log := buildinfo.Changelog(); here == "" && len(log) > 0 { // a development build
		here = log[0].Version
	}
	if noted, err := s.notedVersion(ctx); err != nil || noted == here || buildinfo.Newer(noted, here) {
		return err
	}
	_, err = s.Upsert(Automatic(ctx), dataVersionKind, dataVersionRef().ID, map[string]any{"title": "Saved data", "version": here})
	return err
}

// lockedOut gives err back when another program kept the write from being done. Such a write has
// to be tried again, so a move must not go on without it.
func lockedOut(err error) error {
	var e *sqlite.Error
	if errors.As(err, &e) && (e.Code()&0xff == sqlite3.SQLITE_BUSY || e.Code()&0xff == sqlite3.SQLITE_LOCKED) {
		return err
	}
	return nil
}

func (s *Store) notedVersion(ctx context.Context) (string, error) { return notedVersion(ctx, s.Get) }

func notedVersion(ctx context.Context, get getter) (string, error) {
	rec, err := get(ctx, dataVersionRef())
	if errors.Is(err, ErrNotFound) {
		rec, err = get(ctx, domain.Ref{Kind: dataVersionKind, ID: "bright"})
		if errors.Is(err, ErrNotFound) {
			return "", nil
		}
	}
	return rec.StringProp("version"), err
}

// SavedBy is the release that moved the saved data on. Data from before Mabuchii noted that have
// only the changes of each release. It is empty when there are none either, and for new data.
func (s *Store) SavedBy(ctx context.Context) (string, error) { return savedBy(ctx, s.Get, s.List) }

type (
	getter func(context.Context, domain.Ref) (domain.Record, error)
	lister func(context.Context, domain.Query) ([]domain.Record, error)
)

func savedBy(ctx context.Context, get getter, list lister) (string, error) {
	if v, err := notedVersion(ctx, get); err != nil || buildinfo.Newer(v, "v0.0.0") {
		return v, err
	}
	recs, err := list(ctx, domain.Query{Kind: "change", IncludeArchived: true})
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

func (e *notSavedError) Error() string {
	return fmt.Sprintf("%s needs %s; the saved data are of %s until the daemon moves them on; g U does it now, or right after a release that runs", e.what, e.needs, e.saved)
}
func (e *notSavedError) Unwrap() error { return e.err }

// Follows is the sentence for what a daemon that is too old does not know.
func Follows(what, needs, daemon string) string {
	return fmt.Sprintf("%s needs %s; the daemon is %s and follows when no pipeline is at work; g U does it now, or right after a release that runs", what, needs, daemon)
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

// UnsavedChanges are this build's changelog records for releases newer than saved, up to the
// running version, so What's new shows them before the background daemon updates the database.
func (s *Store) UnsavedChanges(ctx context.Context, saved string, fresh int) []domain.Record {
	here := buildinfo.Current().Release()
	log := buildinfo.Changelog()
	if len(log) == 0 || (saved != "" && here != "" && !buildinfo.Newer(here, saved)) || (saved != "" && here == "" && !buildinfo.Newer(log[0].Version, saved)) {
		return nil
	}
	entries := buildinfo.ChangesAfter(saved)
	if here != "" {
		entries = slices.DeleteFunc(entries, func(e buildinfo.ChangelogEntry) bool { return buildinfo.Newer(e.Version, here) })
	}
	if len(entries) == 0 {
		return nil
	}
	var out []domain.Record
	for at, entry := range entries {
		state := domain.ChangeSeen
		if at < fresh {
			state = domain.ChangeNew
		}
		for i, c := range entry.Details {
			props := changeProps(ctx, s, entry, i, c)
			props["state"] = state
			out = append(out, domain.Record{Kind: "change", ID: domain.ChangeID(entry.Version, i), Props: props})
		}
	}
	return out
}

// MergeChanges appends extra change records whose versions are not in storedAll, filtered by match.
func MergeChanges(recs, storedAll, extra []domain.Record, match domain.FilterMatcher) []domain.Record {
	if len(extra) == 0 {
		return recs
	}
	seen, added := map[string]bool{}, map[string]bool{}
	for _, rec := range storedAll {
		seen[rec.StringProp("version")] = true
	}
	out := recs[:len(recs):len(recs)]
	for _, rec := range extra {
		ver := rec.StringProp("version")
		if seen[ver] || added[rec.ID] {
			continue
		}
		added[rec.ID] = true
		if _, ok := match.MatchText(rec.Title() + " " + ver + " " + rec.StringProp("feature")); ok || match.IsEmpty() {
			out = append(out, rec)
		}
	}
	return out
}

// IsRunningChangeID reports whether id matches a changelog entry built into the running binary.
func IsRunningChangeID(id string) bool {
	ver, _, ok := strings.Cut(id, "-")
	if !ok || ver == "" {
		return false
	}
	cur := buildinfo.Current().Release()
	if cur != "" && buildinfo.Newer(ver, cur) {
		return false
	}
	for _, entry := range buildinfo.Changelog() {
		if entry.Version != ver {
			continue
		}
		for i := range entry.Details {
			if domain.ChangeID(entry.Version, i) == id {
				return true
			}
		}
	}
	return false
}

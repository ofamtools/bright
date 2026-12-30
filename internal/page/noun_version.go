package page

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// NounVersions is an optional Snapshot capability: a number that moves only when the records of
// these nouns, or the relations that start at one of them, can be others.
type NounVersions interface {
	NounVersion(kinds ...string) int64
}

// Version is what a page puts into its stamp for the nouns that it reads. Writes to any other noun
// leave it as it is, so the page keeps what it made. A page has to name every noun that it reads,
// settings too: see SettingsRead. Without a noun it moves with every record.
//
// A Snapshot that does not count by noun gives a number that moves with every write.
func Version(s Snapshot, kinds ...string) int64 {
	if v, ok := s.(NounVersions); ok {
		return v.NounVersion(kinds...)
	}
	return s.Version() + s.Epoch()
}

// ProjectNouns are what decides to which project a record belongs, besides the record itself.
var ProjectNouns = []string{"project", "task", "pane", "repo", "worktree", "checklist"}

// EveryNounBut is for a page that shows whatever is linked to something: it reads all nouns but the
// few that it names, which are those that are written all the time and never show there.
type EveryNounBut struct {
	known bool
	at    int64 // of the nouns themselves
	nouns []string
}

// Version moves with the records of all nouns except these. Give the same ones each time.
func (r *EveryNounBut) Version(s Snapshot, but ...string) int64 {
	if _, ok := s.(NounVersions); !ok {
		return Version(s)
	}
	if at := Version(s, "noun"); !r.known || r.at != at {
		r.known, r.at, r.nouns = true, at, []string{"noun"} // it is never empty, which would stand for all
		for _, sc := range s.Schemas() {
			if sc.Kind != "noun" && !slices.Contains(but, sc.Kind) {
				r.nouns = append(r.nouns, sc.Kind)
			}
		}
	}
	return Version(s, r.nouns...)
}

// SettingsRead is what the settings say that a page reads, for its stamp. It is worked out again
// only when some setting is another, so a page does not care about the settings of others.
type SettingsRead struct {
	known bool
	at    int64
	words string
}

// Stamp moves when one of these settings has another value. A name that ends with * stands for all
// that begin so. Give the same names each time.
func (r *SettingsRead) Stamp(s Snapshot, names ...string) string {
	if at := Version(s, "setting"); !r.known || r.at != at {
		r.known, r.at, r.words = true, at, settingsOf(s, names)
	}
	return r.words
}

func settingsOf(s Snapshot, names []string) string {
	var said []string
	for rec := range s.Records("setting") {
		if namesSetting(names, rec.ID) {
			said = append(said, rec.ID+"="+domain.FormatValue(rec.Props["value"]))
		}
	}
	slices.Sort(said)
	return strings.Join(said, "\n")
}

func namesSetting(names []string, id string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		if start, all := strings.CutSuffix(name, "*"); all {
			return strings.HasPrefix(id, start)
		}
		return id == name
	})
}

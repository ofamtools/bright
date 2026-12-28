package whatsnew

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/render"
	"bright/internal/vt"
)

const updateAction = "app.upgrade"

// window is the version that this window runs and the key that updates it. Bright's daemon
// updates first and makes the entries, so the list can hold releases this window does not have
// yet. Without a version (a development build, or the setting is off) nothing counts as newer.
type window struct {
	version, key string
	highlight    bool // what is newer has a look of its own
}

func windowOf(s page.Snapshot) window {
	w, ok := s.(page.RunningWindow)
	if !ok || !s.Flag(domain.WhatsNewHereSetting, true) {
		return window{}
	}
	return window{version: w.RunningVersion(), key: w.KeyFor(updateAction), highlight: s.Flag(domain.WhatsNewIncomingSetting, true)}
}

func (w window) updatedBy(key string) window {
	w.key = key
	return w
}

func (w window) known() bool              { return w.version != "" }
func (w window) runs(version string) bool { return w.known() && w.version == version }
func (w window) hasBar(ver string) bool   { return w.highlight && w.newer(ver) }

// newer is true for a release that this window gets only with its next update.
func (w window) newer(version string) bool {
	a, b := versionParts(version), versionParts(w.version)
	return w.known() && slices.Compare(a[:], b[:]) > 0
}

// border is the first row that this window has, below the newer ones; len(recs) when it has
// none of them, and -1 when nothing listed is newer.
func (w window) border(recs []domain.Record) int {
	if len(recs) == 0 || !w.newer(recs[0].StringProp("version")) {
		return -1
	}
	if i := slices.IndexFunc(recs, func(r domain.Record) bool { return !w.newer(r.StringProp("version")) }); i >= 0 {
		return i
	}
	return len(recs)
}

// updateFirst says that version is not in this window yet, and offers to get it.
// With see, one of the choices shows everything that the update brings.
func (w window) updateFirst(version string, recs []domain.Record, see bool) []page.Effect {
	newer := w.coming(recs)
	choices := []page.Choice{
		{ID: "update", Label: "Update Bright now", Badge: cmp.Or(w.key, "update"), Detail: "Restarts this app, and the daemon if needed. Panes keep running.", Color: "emerald"},
		{ID: "see", Label: "See what you get", Badge: "list", Detail: "All that is new, in About", Color: "sky"},
		{ID: "stay", Label: "Stay on " + w.version, Badge: "later", Detail: "Nothing changes", Color: "slate"},
	}
	if !see {
		choices = slices.Delete(choices, 1, 2)
	}
	return []page.Effect{page.Pick{
		Title:   version + " is not in the app you're running yet",
		Hint:    "You're running " + w.version + ". Updating gives you " + newer.Gives() + ".",
		Choices: choices,
		Arg:     "update",
	}}
}

func (w window) updateHint(key string) string {
	return "You're running " + w.version + ": enter or " + key + " updates Bright"
}

// sign is the version for the top line of the page.
func (w window) sign(newer Coming, long bool) string {
	switch {
	case len(newer.Versions) == 0:
		return "you're running " + w.version
	case long:
		return fmt.Sprintf("you're running %s · %d newer, %s", w.version, len(newer.Versions), counted(newer.Changes, "change"))
	}
	return fmt.Sprintf("you're running %s · %d newer", w.version, len(newer.Versions))
}

func (w window) borderText(width int, newer Coming) string {
	text := " You are on " + w.version + " "
	long := text + "· " + counted(len(newer.Versions), "newer release") + " above, " + counted(newer.Changes, "change") + " "
	if w.key != "" {
		long += "· " + w.key + " to update "
	}
	if len([]rune(long)) <= width-8 {
		text = long
	}
	n := len([]rune(text))
	tail := max(0, width-4-n)
	return "━━━━" + text + strings.Repeat("━", tail)
}

func (w window) versionHeader(version string, width int) (badge string, words []declarative.Word) {
	if !w.newer(version) {
		return "", []declarative.Word{{Text: version + "  ", Tone: "cyan", Bold: true, Cut: true}}
	}
	if !w.highlight {
		return "", []declarative.Word{{Text: version + "  ", Tone: "dim", Cut: true}}
	}
	text := "NEW IN " + version
	if long := text + " · pending update"; width >= 70 {
		text = long
	}
	if len(text)+2 <= width {
		return " " + text + " ", nil
	}
	return "", []declarative.Word{{Text: version + "  ", Tone: "violet", Bold: true, Cut: true}}
}

// afterUpdate is the look of an entry that nobody here has tried or marked, because this
// window does not have it.
func (w window) afterUpdate(rec domain.Record) bool {
	st := stateOf(rec)
	return w.newer(rec.StringProp("version")) && (st == domain.ChangeNew || st == domain.ChangeSeen)
}

func (w window) textTone() string {
	if w.highlight {
		return "text"
	}
	return "muted"
}

func stateTone(state string) (rune, string, string) {
	switch state {
	case domain.ChangeWorks:
		return '✔', "works", "emerald"
	case domain.ChangeBroken:
		return '✖', "broken", "rose"
	case domain.ChangeSeen:
		return '·', "seen", "muted"
	}
	return '●', "new", "sky"
}

func (w window) lookTone(rec domain.Record) (rune, string, string) {
	if w.afterUpdate(rec) {
		if w.highlight {
			return '⇡', "after update", "violet"
		}
		return '○', "after update", "muted"
	}
	return stateTone(stateOf(rec))
}

func (w window) look(rec domain.Record, pal render.Palette) (rune, string, vt.Color) {
	mark, word, tone := w.lookTone(rec)
	if w.afterUpdate(rec) && w.highlight {
		return mark, word, pal.Incoming
	}
	return mark, word, pal.SemanticColor(tone)
}

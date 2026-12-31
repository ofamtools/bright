package whatsnew

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/here"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// window is the version that this window runs, as here.Window says, with how What's new shows it.
type window struct {
	at        here.Window
	highlight bool // what is newer has a look of its own
}

func windowOf(s page.Snapshot) window {
	at := here.Of(s)
	return window{at: at, highlight: at.Known() && s.Flag(domain.WhatsNewIncomingSetting, true)}
}

func (w window) updatedBy(key string) window {
	w.at = w.at.UpdatedBy(key)
	return w
}

func (w window) version() string           { return w.at.Version() }
func (w window) key() string               { return w.at.Key() }
func (w window) known() bool               { return w.at.Known() }
func (w window) runs(version string) bool  { return w.at.Runs(version) }
func (w window) newer(version string) bool { return w.at.Newer(version) }
func (w window) highlights() bool          { return w.highlight }
func (w window) hasBar(ver string) bool    { return w.highlight && w.newer(ver) }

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
		{ID: "update", Label: "Update Mabuchii now", Badge: cmp.Or(w.key(), "update"), Detail: "Restarts this app, and the daemon if needed. Panes keep running.", Color: "emerald"},
		{ID: "see", Label: "See what you get", Badge: "list", Detail: "All that is new, in About", Color: "sky"},
		{ID: "stay", Label: "Stay on " + w.version(), Badge: "later", Detail: "Nothing changes", Color: "slate"},
	}
	if !see {
		choices = slices.Delete(choices, 1, 2)
	}
	return []page.Effect{page.Pick{
		Title:   version + " is not in the app you're running yet",
		Hint:    "You're running " + w.version() + ". Updating gives you " + newer.Gives() + ".",
		Choices: choices,
		Arg:     "update",
	}}
}

func (w window) updateHint(key string) string {
	return "You're running " + w.version() + ": enter or " + key + " updates Mabuchii"
}

// sign is the version for the top line of the page.
func (w window) sign(newer Coming, daemon string, long bool) string {
	switch {
	case len(newer.Versions) == 0 && w.aheadOf(daemon):
		if long {
			return fmt.Sprintf("you're running %s · daemon on %s", w.version(), daemon)
		}
		return fmt.Sprintf("%s · daemon on %s", w.version(), daemon)
	case len(newer.Versions) == 0:
		return "you're running " + w.version()
	case long:
		return fmt.Sprintf("you're running %s · %d newer, %s", w.version(), len(newer.Versions), counted(newer.Changes, "change"))
	}
	return fmt.Sprintf("you're running %s · %d newer", w.version(), len(newer.Versions))
}

func (w window) aheadOf(daemon string) bool {
	if !w.known() || daemon == "" {
		return false
	}
	a, b := here.Parts(w.version()), here.Parts(daemon)
	return slices.Compare(a[:], b[:]) > 0
}

func daemonOf(s page.Snapshot) string {
	if d, ok := s.(page.DaemonVersion); ok {
		return d.DaemonVersion()
	}
	return ""
}

func (w window) borderText(width int, newer Coming) string {
	return w.at.Line(width, "", counted(len(newer.Versions), "newer release")+" above, "+counted(newer.Changes, "change"), true)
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

package prs

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// Folds are the folded groups that the owner opened.
type Folds struct{ open []string }

func (f Folds) Has(name string) bool {
	for _, o := range f.open {
		if o == name {
			return true
		}
	}
	return false
}

// Toggle opens a folded group, or closes it.
func (f *Folds) Toggle(name string) {
	if !f.Has(name) {
		f.open = append(f.open, name)
		return
	}
	var keep []string
	for _, o := range f.open {
		if o != name {
			keep = append(keep, o)
		}
	}
	f.open = keep
}

// FoldNote is what the line of a folded group says besides its count: when the next snoozed one
// comes back, and whether something happened on an archived one.
func FoldNote(how string, recs []domain.Record, open bool, now time.Time) string {
	var parts []string
	switch how {
	case domain.PullSnoozed:
		var next time.Time
		for _, rec := range recs {
			if _, until := domain.PullAway(rec, now); next.IsZero() || until.Before(next) {
				next = until
			}
		}
		parts = append(parts, "the next comes back in "+domain.Since(now.Add(now.Sub(next)), now))
	case domain.PullArchived:
		news := 0
		for _, rec := range recs {
			if domain.PullNewsAway(rec) {
				news++
			}
		}
		if news > 0 {
			parts = append(parts, fmt.Sprintf("%d with something new since", news))
		}
		parts = append(parts, "kept in Bright only, GitHub is not changed")
	}
	parts = append(parts, map[bool]string{true: "enter folds", false: "enter shows them"}[open])
	return strings.Join(parts, " · ")
}

// AwayEffects marks a pull request, archives it or snoozes it, or brings it back: the row in
// focus, or all the marked ones when there are any. Nothing of it leaves Bright; u takes it back.
func AwayEffects(in page.Command, focus domain.Record, marked []domain.Record, now time.Time) []page.Effect {
	ref := func(rec domain.Record) map[string]any { return map[string]any{"kind": rec.Kind, "id": rec.ID} }
	if in.Name == "mark" {
		return []page.Effect{page.Run{Action: "record.toggle_mark", Args: ref(focus)}}
	}
	on := marked
	if len(on) == 0 {
		on = []domain.Record{focus}
	}
	count := func(what string) string {
		if len(on) == 1 {
			return what + ": " + domain.OthersText(on[0].Title())
		}
		return fmt.Sprintf("%s %d pull requests", what, len(on))
	}
	var out []page.Effect
	how, _ := domain.PullAway(focus, now)
	switch {
	case in.Name == "archive" && how == domain.PullArchived:
		for _, rec := range on {
			out = append(out, page.Run{Action: "record.restore", Args: ref(rec)})
		}
		return append(out, page.Status{Text: count("Back from the archive") + " (u takes it back)"})
	case in.Name == "archive" && len(on) > 1:
		var refs []string
		for _, rec := range on {
			refs = append(refs, rec.Kind+":"+rec.ID)
		}
		return []page.Effect{page.Run{Action: "bulk.archive", Args: map[string]any{"refs": strings.Join(refs, ",")}}, page.Status{Text: count("Archived in Bright only") + " (u takes it back)"}}
	case in.Name == "archive":
		return []page.Effect{page.Run{Action: "record.delete", Args: ref(focus)}, page.Status{Text: count("Archived in Bright only") + " (u takes it back)"}}
	case how == domain.PullSnoozed:
		for _, rec := range on {
			out = append(out, page.Patch{Ref: rec.Ref(), Props: map[string]any{"snoozedUntil": "", "marked": false}})
		}
		return append(out, page.Status{Text: count("Back from snooze")})
	}
	until := domain.SnoozeUntil(now, in.N)
	for _, rec := range on {
		out = append(out, page.Patch{Ref: rec.Ref(), Props: map[string]any{"snoozedUntil": until.UTC().Format(time.RFC3339), "marked": false}})
	}
	return append(out, page.Status{Text: count("Snoozed until "+until.Format("Mon 15:04")) + " (z on it brings it back, 3 z is three days)"})
}

package prs

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Folds are the folded groups that the owner opened.
type Folds struct{ open []string }

func (f Folds) Has(name string) bool     { return slices.Contains(f.open, name) }
func (f Folds) Names() []string          { return f.open }
func (f *Folds) OpenOnly(names []string) { f.open = names }

// Toggle opens a folded group, or closes it.
func (f *Folds) Toggle(name string) {
	if i := slices.Index(f.open, name); i >= 0 {
		f.open = slices.Delete(f.open, i, i+1)
		return
	}
	f.open = append(f.open, name)
}

// FoldNote is what the line of a folded group says besides its count.
func FoldNote(how string, recs []domain.Record, open bool, now time.Time) string {
	var parts []string
	if how == domain.PullSnoozed {
		var next time.Time
		for _, rec := range recs {
			if _, until := domain.PullAway(rec, now); next.IsZero() || until.Before(next) {
				next = until
			}
		}
		parts = append(parts, "the next comes back in "+domain.Since(now.Add(now.Sub(next)), now))
	} else if how == domain.PullArchived {
		news := 0
		for _, rec := range recs {
			if domain.PullNewsAway(rec) {
				news++
			}
		}
		if news > 0 {
			parts = append(parts, fmt.Sprintf("%d with something new since", news))
		}
		parts = append(parts, "kept in Mabuchii only, GitHub is not changed")
	}
	return strings.Join(append(parts, pick(open, "enter folds", "enter shows them")), " · ")
}

// AwayEffects marks, archives or snoozes pull requests, or brings them back. Nothing leaves Mabuchii; u takes it back.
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
		return pick(len(on) == 1, what+": "+domain.OthersText(on[0].Title()), fmt.Sprintf("%s %d pull requests", what, len(on)))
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
		refs := make([]string, len(on))
		for i, rec := range on {
			refs[i] = rec.Kind + ":" + rec.ID
		}
		return []page.Effect{page.Run{Action: "bulk.archive", Args: map[string]any{"refs": strings.Join(refs, ",")}}, page.Status{Text: count("Archived in Mabuchii only") + " (u takes it back)"}}
	case in.Name == "archive":
		return []page.Effect{page.Run{Action: "record.delete", Args: ref(focus)}, page.Status{Text: count("Archived in Mabuchii only") + " (u takes it back)"}}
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

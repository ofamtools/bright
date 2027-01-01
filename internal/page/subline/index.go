// Package subline makes the line of subagents that stands below the name of a pane: which
// subagents it has, the marks for them, and what , and . step through. The shell says what is
// set and what is lit, and page/dotstrip draws it.
package subline

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/view"
)

// Index is the list of subagents by pane, and what was made of it, so that a row costs one
// lookup while a frame is drawn.
type Index struct {
	at         time.Time // the frame that the list was read for
	list       []domain.Subagent
	byPane     map[string][]domain.Subagent
	generation uint64 // of the list

	marks      map[string][]view.Mark // by pane, as the view lists them
	marksAt    uint64
	marksViews int64
	views      view.Cache

	turns   map[string]string // the newest turn of each pane
	turnsAt int64
}

// Take keeps list as the list of the frame at, and counts a new generation when it is another.
func (x *Index) Take(at time.Time, list []domain.Subagent) {
	x.at = at
	if x.byPane != nil && slices.Equal(x.list, list) {
		return
	}
	x.list, x.byPane = list, map[string][]domain.Subagent{}
	x.generation++
	for _, s := range list {
		x.byPane[s.PaneID] = append(x.byPane[s.PaneID], s)
	}
}

// Fresh reports whether the list was read for the frame at.
func (x *Index) Fresh(at time.Time) bool { return x.byPane != nil && x.at.Equal(at) }

// Listed is the whole list, and Of the part of one pane. Version changes with the list.
func (x *Index) Listed() []domain.Subagent          { return x.list }
func (x *Index) Of(paneID string) []domain.Subagent { return x.byPane[paneID] }
func (x *Index) Empty() bool                        { return len(x.byPane) == 0 }
func (x *Index) Version() uint64                    { return x.generation }

// NewestTurn is the ID of the newest turn of a pane, from turns as they are at version.
func (x *Index) NewestTurn(paneID string, version int64, turns func() []domain.Record) (string, bool) {
	if x.turns == nil || x.turnsAt != version {
		x.turns, x.turnsAt = map[string]string{}, version
		newest := map[string]domain.Record{}
		for _, tr := range turns() {
			pane := tr.StringProp("paneId")
			if had, ok := newest[pane]; !ok || tr.CreatedAt.After(had.CreatedAt) || tr.CreatedAt.Equal(had.CreatedAt) && tr.ID > had.ID {
				newest[pane] = tr
			}
		}
		for pane, tr := range newest {
			x.turns[pane] = tr.ID
		}
	}
	id, ok := x.turns[paneID]
	return id, ok
}

// Marks are the marks of a pane as made by bind, kept until the list or the views change.
func (x *Index) Marks(paneID string, views int64, bind func(*view.Cache) []view.Mark) []view.Mark {
	if x.marks == nil || x.marksAt != x.generation || x.marksViews != views {
		x.marks, x.marksAt, x.marksViews = map[string][]view.Mark{}, x.generation, views
	}
	marks, ok := x.marks[paneID]
	if !ok {
		marks = bind(&x.views)
		x.marks[paneID] = marks
	}
	return marks
}

// OwnerPane is the pane whose subagents rec shows: a pane its own, and the newest or open
// turn of a pane those of that pane.
func (x *Index) OwnerPane(rec domain.Record, version int64, turns func() []domain.Record) string {
	switch rec.Kind {
	case "pane":
		return rec.ID
	case "turn":
		paneID := strings.TrimSpace(rec.StringProp("paneId"))
		if paneID == "" {
			return ""
		}
		if domain.UnfinishedStatus(rec.StringProp("status")) || rec.BoolProp(domain.HookOpenProp) {
			return paneID
		}
		if newest, ok := x.NewestTurn(paneID, version, turns); !ok || newest == rec.ID {
			return paneID
		}
	}
	return ""
}

package reading

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/panenav"
)

type topicStats struct {
	linked      int
	unreadTurns int
	last        time.Time
}

// topics lists non-archived topic records sorted by pinned, most recently active/updated, and
// linked item count, using only in-memory snapshot data (zero SQLite reads).
func (x *reader) topics() list {
	l := list{
		id: board.Topics, title: "Topics", tone: "emerald", newKind: "topic", add: "+ New topic", empty: "No topics yet",
		chips: []board.Filter{
			{ID: board.Unread, Label: "Unread"},
			{ID: board.Pinned, Label: "Pinned"},
		},
	}
	stats := x.collectTopicStats()
	for rec := range x.snap.Records("topic") {
		if rec.BoolProp("archived") {
			continue
		}
		if !x.found(rec.Title(), rec.StringProp("summary"), rec.StringProp("description"), rec.StringProp("otherNames")) {
			continue
		}
		st := stats[rec.ID]
		at := rec.UpdatedAt
		if st.last.After(at) {
			at = st.last
		}
		if at.IsZero() {
			at = rec.CreatedAt
		}
		unread := rec.BoolProp("unread") || st.unreadTurns > 0
		pinned := rec.BoolProp("pinned")
		rank, order := 1, 0
		if pinned {
			rank = 0
		} else if at.IsZero() {
			rank = 2
			order = -st.linked
		}
		e := entry{
			rec:    rec,
			at:     at,
			rank:   rank,
			order:  order,
			unread: unread,
			status: cmp.Or(rec.StringProp("madeBy"), "topic"),
		}
		if unread {
			e.in = append(e.in, board.Unread)
		}
		if pinned {
			e.in = append(e.in, board.Pinned)
		}
		l.put(e)
	}
	l.drawnBy(func(e entry) board.Row {
		return x.topicRow(e, stats[e.rec.ID])
	})
	return l
}

func (x *reader) collectTopicStats() map[string]topicStats {
	stats := map[string]topicStats{}
	if x.snap == nil {
		return stats
	}
	turnAt := map[string]time.Time{}
	turnUnread := map[string]bool{}
	for turn := range x.snap.Records("turn") {
		if turn.BoolProp("archived") {
			continue
		}
		turnAt[turn.ID] = turn.CreatedAt
		if panenav.IsFinishedUnreadTurn(turn) {
			turnUnread[turn.ID] = true
		}
	}
	seen := map[string]map[domain.Ref]bool{}
	addRef := func(topicID string, other domain.Ref) {
		if topicID == "" || other.ID == "" {
			return
		}
		if seen[topicID] == nil {
			seen[topicID] = map[domain.Ref]bool{}
		}
		if seen[topicID][other] {
			return
		}
		seen[topicID][other] = true
		st := stats[topicID]
		st.linked++
		if other.Kind == "turn" {
			if at := turnAt[other.ID]; at.After(st.last) {
				st.last = at
			}
			if turnUnread[other.ID] {
				st.unreadTurns++
			}
		}
		stats[topicID] = st
	}
	for _, rel := range x.snap.Relations("") {
		if rel.To.Kind == "topic" && rel.From.Kind != "topic" {
			addRef(rel.To.ID, rel.From)
		} else if rel.From.Kind == "topic" && rel.To.Kind != "topic" {
			addRef(rel.From.ID, rel.To)
		}
	}
	return stats
}

func (x *reader) topicRow(e entry, st topicStats) board.Row {
	rec := e.rec
	var pills []board.Pill
	if st.linked > 0 {
		label := fmt.Sprintf("%d items", st.linked)
		if st.linked == 1 {
			label = "1 item"
		}
		pills = append(pills, board.Pill{Text: label, Tone: "emerald"})
	}
	if st.unreadTurns > 0 {
		pills = append(pills, board.Pill{Text: fmt.Sprintf("%d unread", st.unreadTurns), Tone: "gold"})
	}
	glyph, tone := x.snap.Style("topic")
	otherNames := strings.Join(domain.SplitTopicNames(rec.StringProp("otherNames")), ", ")
	row := board.Row{
		Record: rec,
		Title:  cmp.Or(rec.Title(), rec.ID),
		Status: e.status,
		Glyph:  cmp.Or(domain.FirstLine(rec.StringProp("icon")), glyph, "◈"),
		Tone:   cmp.Or(rec.StringProp("color"), tone, "emerald"),
		Pills:  pills,
		Detail: cmp.Or(domain.FirstLine(rec.StringProp("summary")), domain.FirstLine(rec.StringProp("description")), otherNames),
		Since:  e.at,
		Unread: e.unread,
		Share:  -1,
	}
	row.Body = append(row.Body, body("Summary", "emerald", rec.StringProp("summary"))...)
	row.Body = append(row.Body, body("Description", "muted", rec.StringProp("description"))...)
	row.Body = append(row.Body, body("Also known as", "muted", otherNames)...)
	return row
}

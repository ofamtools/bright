package reading

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// newFromAgents lists non-archived agent-created custom pages, unread first then newest-first,
// matching the sidebar's NEW FROM AGENTS semantics with Requested / Auto / Unread filters.
func (x *reader) newFromAgents() list {
	l := list{
		id: board.NewFromAgents, title: "New from agents", tone: "violet", newKind: "page", empty: "No new pages from agents yet",
		chips: []board.Filter{
			{ID: board.Unread, Label: "Unread"},
			{ID: board.Requested, Label: "Requested"},
			{ID: board.Auto, Label: "Auto"},
		},
		row: x.newFromAgentsRow,
	}
	for rec := range x.snap.Records("page") {
		if !domain.PageVisible(rec) || !isAgentCreatedPage(rec) {
			continue
		}
		origin := strings.ToLower(strings.TrimSpace(rec.StringProp("origin")))
		if !x.found(rec.Title(), rec.StringProp("summary"), rec.StringProp("body"), rec.StringProp("slug"), origin) {
			continue
		}
		at := domain.PageNewsAt(rec)
		if at.IsZero() {
			at = rec.UpdatedAt
		}
		if at.IsZero() {
			at = rec.CreatedAt
		}
		unread := rec.BoolProp("unread") || domain.PageSign(rec) != ""
		rank := 1
		if unread {
			rank = 0
		}
		e := entry{
			rec:    rec,
			at:     at,
			rank:   rank,
			unread: unread,
			status: cmp.Or(origin, domain.PageSign(rec), "page"),
		}
		if unread {
			e.in = append(e.in, board.Unread)
		}
		switch origin {
		case "requested":
			e.in = append(e.in, board.Requested)
		case "auto":
			e.in = append(e.in, board.Auto)
		}
		l.put(e)
	}
	return l
}

func isAgentCreatedPage(rec domain.Record) bool {
	return !domain.PageNewsAt(rec).IsZero() ||
		strings.TrimSpace(rec.StringProp("news")) != "" ||
		strings.TrimSpace(rec.StringProp("paneId")) != "" ||
		strings.TrimSpace(rec.StringProp("origin")) != ""
}

func (x *reader) newFromAgentsRow(e entry) board.Row {
	rec := e.rec
	origin := strings.ToLower(strings.TrimSpace(rec.StringProp("origin")))
	var pills []board.Pill
	switch origin {
	case "requested":
		pills = append(pills, board.Pill{Text: "requested", Tone: "teal"})
	case "auto":
		pills = append(pills, board.Pill{Text: "auto", Tone: "amber"})
	}
	if sign := domain.PageSign(rec); sign != "" {
		pills = append(pills, board.Pill{Text: sign, Tone: "gold"})
	} else if e.unread {
		pills = append(pills, board.Pill{Text: "unread", Tone: "gold"})
	}

	glyph, tone := x.snap.Style("page")
	row := board.Row{
		Record: rec,
		Pane:   rec.StringProp("paneId"),
		Title:  cmp.Or(rec.Title(), rec.ID),
		Status: e.status,
		Glyph:  cmp.Or(glyph, "▤"),
		Tone:   cmp.Or(tone, "violet"),
		Pills:  pills,
		Detail: cmp.Or(domain.FirstLine(rec.StringProp("summary")), domain.FirstLine(rec.StringProp("body"))),
		Since:  e.at,
		Unread: e.unread,
		Share:  -1,
	}
	row.Body = append(row.Body, body("Summary", "violet", rec.StringProp("summary"))...)
	row.Body = append(row.Body, body("Page", "muted", rec.StringProp("body"))...)
	return row
}

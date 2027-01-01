package reading

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/scoreboard"
)

type unreadSource struct {
	chip  string
	badge board.Pill
	l     list
}

// unread aggregates unread attention items across agent tasks/turns, agent-created pages,
// my_question records, and links/PRs/docs, deduplicated by record ref and preserving full row
// metadata so enter (open), r (toggleRead), p (prompt), and space (expanded card) work seamlessly.
func (x *reader) unread(agentTasks, agentTurns, agentPages, questions, links list) (list, scoreboard.UnreadCounts) {
	l := list{
		id: board.Unread, title: "Unread", tone: "gold", empty: "All caught up",
		chips: []board.Filter{
			{ID: board.Agents, Label: "Agents"},
			{ID: board.Pages, Label: "Pages"},
			{ID: board.Questions, Label: "Questions"},
			{ID: board.Links, Label: "Links"},
		},
	}
	sources := []unreadSource{
		{chip: board.Agents, badge: board.Pill{Text: "agent", Tone: "teal"}, l: agentTasks},
		{chip: board.Agents, badge: board.Pill{Text: "agent", Tone: "teal"}, l: agentTurns},
		{chip: board.Pages, badge: board.Pill{Text: "page", Tone: "violet"}, l: agentPages},
		{chip: board.Questions, badge: board.Pill{Text: "question", Tone: "violet"}, l: questions},
		{chip: board.Links, l: links},
	}
	seen := map[domain.Ref]bool{}
	rowByRef := map[domain.Ref]func(entry) board.Row{}
	badgeByRef := map[domain.Ref]board.Pill{}
	var counts scoreboard.UnreadCounts
	for _, src := range sources {
		for _, e := range src.l.entries {
			if !e.unread || e.rec.ID == "" {
				continue
			}
			ref := e.rec.Ref()
			if seen[ref] {
				continue
			}
			seen[ref] = true
			item := e
			item.rank, item.order, item.unread = 0, 0, true
			item.in = []string{src.chip}
			l.put(item)
			rowByRef[ref] = src.l.row
			badgeByRef[ref] = unreadBadge(src.badge, e.rec)
			counts.Total++
			switch src.chip {
			case board.Agents:
				counts.Agents++
			case board.Pages:
				counts.Pages++
			case board.Questions:
				counts.Questions++
			case board.Links:
				counts.Links++
			}
		}
	}
	l.drawnBy(func(e entry) board.Row {
		ref := e.rec.Ref()
		var row board.Row
		if build := rowByRef[ref]; build != nil {
			row = build(e)
		} else {
			row = board.Row{Record: e.rec, Title: e.rec.Title(), Since: e.at, Share: -1}
		}
		row.Unread = true
		if badge := badgeByRef[ref]; badge.Text != "" {
			row.Pills = append([]board.Pill{badge}, row.Pills...)
		}
		return row
	})
	return l, counts
}

func unreadBadge(base board.Pill, rec domain.Record) board.Pill {
	if base.Text != "" {
		return base
	}
	switch rec.Kind {
	case "pr":
		return board.Pill{Text: "PR", Tone: "gold"}
	case "document":
		return board.Pill{Text: "doc", Tone: "gold"}
	case "page":
		return board.Pill{Text: "page", Tone: "violet"}
	default:
		return board.Pill{Text: "link", Tone: "gold"}
	}
}

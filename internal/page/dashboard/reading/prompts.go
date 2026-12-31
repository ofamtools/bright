package reading

import (
	"cmp"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// prompts are the saved ones: the pinned first, then the starred, then the newest.
func (x *reader) prompts() list {
	l := list{id: board.Prompts, title: "Prompts", tone: "violet", newKind: "prompt", add: "+ New prompt", empty: "No prompt is saved yet", row: x.promptRow,
		chips: []board.Filter{{ID: board.Starred, Label: "Starred"}, {ID: board.Pinned, Label: "Pinned"}}}
	for rec := range x.snap.Records("prompt") {
		if rec.BoolProp("archived") || !x.found(rec.Title(), rec.StringProp("body"), rec.StringProp("category"), rec.StringProp("group")) {
			continue
		}
		e := entry{rec: rec, at: rec.UpdatedAt, rank: 2, status: cmp.Or(rec.StringProp("category"), "general")}
		if x.snap.Starred(rec) {
			e.rank, e.in = 1, append(e.in, board.Starred)
		}
		if rec.BoolProp("pinned") {
			e.rank, e.in = 0, append(e.in, board.Pinned)
		}
		l.entries = append(l.entries, e)
	}
	return l
}

func (x *reader) promptRow(e entry) board.Row {
	text := e.rec.StringProp("body")
	row := board.Row{Record: e.rec, Title: e.rec.Title(), Status: e.status, Since: e.at, Share: -1, Detail: domain.FirstLine(text)}
	row.Glyph, row.Tone = x.snap.Style("prompt")
	if group := cmp.Or(e.rec.StringProp("group"), e.rec.StringProp("category")); group != "" {
		row.Pills = []board.Pill{{Text: group, Tone: "violet"}}
	}
	row.Body = body("Prompt", "violet", text)
	return row
}

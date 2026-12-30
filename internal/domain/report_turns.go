package domain

import (
	"cmp"
	"iter"
)

// ReportTurns finds, for each report, the newest turn that it is about. It goes through the turns
// once for each version of them, and not for each report.
type ReportTurns struct {
	version int64
	byID    map[string]placedTurn
	byPane  map[string]Record // the newest of each pane
}

// placedTurn is a turn with its place in the list, which decides between two of the same time.
type placedTurn struct {
	turn Record
	at   int
}

// Newest is the newest turn that a report is about: one of its turnIds, the turn it names
// as its source, or the newest turn of its pane. False for a report about no turn. turns
// is read only when version is another than the last time.
func (c *ReportTurns) Newest(version int64, report Record, turns iter.Seq[Record]) (Record, bool) {
	if c.byID == nil || c.version != version {
		c.read(version, turns)
	}
	ids := RecordStringSlice(report.Props["turnIds"])
	if kind := cmp.Or(report.StringProp("sourceKind"), report.StringProp("scope")); len(ids) == 0 && kind == "turn" {
		ids = []string{report.StringProp("sourceId")}
	}
	if len(ids) == 0 {
		turn, ok := c.byPane[report.StringProp("paneId")]
		return turn, ok
	}
	var newest placedTurn
	found := false
	for _, id := range ids {
		if one, ok := c.byID[id]; ok && (!found || one.before(newest)) {
			newest, found = one, true
		}
	}
	return newest.record(), found
}

func (p placedTurn) record() Record { return p.turn }

// before says that p is the newer one, or of the same time and listed first.
func (p placedTurn) before(o placedTurn) bool {
	return cmp.Or(o.turn.CreatedAt.Compare(p.turn.CreatedAt), cmp.Compare(p.at, o.at)) < 0
}

func (c *ReportTurns) read(version int64, turns iter.Seq[Record]) {
	c.version, c.byID, c.byPane = version, map[string]placedTurn{}, map[string]Record{}
	n := 0
	for turn := range turns {
		if _, ok := c.byID[turn.ID]; !ok {
			c.byID[turn.ID] = placedTurn{turn, n}
		}
		n++
		pane := turn.StringProp("paneId")
		if pane == "" {
			continue
		}
		if had, ok := c.byPane[pane]; !ok || turn.CreatedAt.After(had.CreatedAt) {
			c.byPane[pane] = turn
		}
	}
}

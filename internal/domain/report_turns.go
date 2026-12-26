package domain

import (
	"cmp"
	"iter"
)

// ReportTurns remembers, for each report, the newest turn that it is about, so that a list
// of reports does not look the turns through for every row in every frame. It forgets all
// when the data changes.
type ReportTurns struct {
	epoch int64
	found map[string]Record
}

// Newest is the newest turn that a report is about: one of its turnIds, the turn it names
// as its source, or the newest turn of its pane. False for a report about no turn. turns
// is read only the first time a report is asked for since the data changed.
func (c *ReportTurns) Newest(epoch int64, report Record, turns iter.Seq[Record]) (Record, bool) {
	if c.found == nil || c.epoch != epoch {
		c.epoch, c.found = epoch, map[string]Record{}
	}
	if turn, ok := c.found[report.ID]; ok {
		return turn, turn.ID != ""
	}
	ids := RecordStringSlice(report.Props["turnIds"])
	if kind := cmp.Or(report.StringProp("sourceKind"), report.StringProp("scope")); len(ids) == 0 && kind == "turn" {
		ids = []string{report.StringProp("sourceId")}
	}
	pane := report.StringProp("paneId")
	var newest Record
	for turn := range turns {
		about := false
		if len(ids) > 0 {
			for _, id := range ids {
				about = about || id == turn.ID
			}
		} else {
			about = pane != "" && turn.StringProp("paneId") == pane
		}
		if about && (newest.ID == "" || turn.CreatedAt.After(newest.CreatedAt)) {
			newest = turn
		}
	}
	c.found[report.ID] = newest
	return newest, newest.ID != ""
}

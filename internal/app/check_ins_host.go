package app

import "ofam.dev/mabuchii/internal/domain"

// recentCheckIns is how far back a run on the screen can look.
const recentCheckIns = 500

// CheckIns is the page.CheckIns capability.
func (d pageSnapshot) CheckIns(runID string) []domain.Record {
	var out []domain.Record
	for _, rec := range d.Latest("check_in", recentCheckIns) {
		if rec.StringProp("runId") == runID {
			out = append(out, rec)
		}
	}
	return out
}

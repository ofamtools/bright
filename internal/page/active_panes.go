package page

import (
	"cmp"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// ActivePanes answers for one frame which panes a list shows while the owner wants to see only
// the active ones. The zero value shows all.
type ActivePanes struct {
	only   bool
	since  time.Time
	latest func(paneID string) time.Time
}

// NewActivePanes reads the settings.
func NewActivePanes(s Snapshot) ActivePanes {
	if s == nil || !s.Flag(domain.ActivePanesOnlySetting, false) {
		return ActivePanes{}
	}
	return ActivePanes{only: true, since: domain.ActiveSince(ActivePanesWindow(s), s.Now().Local()), latest: func(id string) time.Time { return PaneLatestTurn(s, id) }}
}

// ActivePanesWindow is how long a pane stays active, as the setting says it.
func ActivePanesWindow(s Snapshot) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.ActivePanesWindowSetting})
	return cmp.Or(strings.TrimSpace(rec.StringProp("value")), domain.DefaultActivePanesWindow)
}

// Only reports whether panes that are not active are left out.
func (a ActivePanes) Only() bool { return a.only }

// Shows reports whether a list has this pane.
func (a ActivePanes) Shows(pane domain.Record) bool {
	return !a.only || domain.PaneActive(pane, a.latest(pane.ID), a.since)
}

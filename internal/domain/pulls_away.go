package domain

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// How the Pull requests page groups and sorts its rows. Both are settings.
const (
	PullsGroupSetting = "prs.group" // account, repo or none
	PullsSortSetting  = "prs.sort"  // a column of PullSorts; a leading - turns it round

	PullsByAccount = "account"
	PullsByRepo    = "repo"
	PullsByNone    = "none"

	PullArchived = "archived"
	PullSnoozed  = "snoozed"
)

// PullGroupings and PullSorts are the values that the two settings take, in the order of the keys
// that step through them.
func PullGroupings() []string { return []string{PullsByAccount, PullsByRepo, PullsByNone} }
func PullSorts() []string {
	return []string{"need", "repo", "number", "title", "age", "size", "account"}
}

// PullAway says whether the owner put a pull request away, in Mabuchii only: archived, or snoozed
// until a time that has not come. Until is that time.
func PullAway(rec Record, now time.Time) (how string, until time.Time) {
	if rec.BoolProp("archived") {
		return PullArchived, time.Time{}
	}
	if until = PullTime(rec, "snoozedUntil"); until.After(now) {
		return PullSnoozed, until
	}
	return "", time.Time{}
}

// PullNewsAway is true when something happened on an archived pull request after it was archived.
func PullNewsAway(rec Record) bool {
	at := PullTime(rec, "archivedAt")
	return rec.BoolProp("archived") && !at.IsZero() && PullTime(rec, "changedAt").After(at)
}

// SnoozeUntil is the morning that is days days after now, in the owner's own time.
func SnoozeUntil(now time.Time, days int) time.Time {
	day := now.Local().AddDate(0, 0, max(1, days))
	return time.Date(day.Year(), day.Month(), day.Day(), 8, 0, 0, 0, day.Location())
}

// PullGroupOf is the group of a pull request under a grouping, "" without groups.
func PullGroupOf(rec Record, grouping string) string {
	switch grouping {
	case PullsByNone:
		return ""
	case PullsByRepo:
		return OthersText(rec.StringProp("repo"))
	}
	return rec.StringProp("account")
}

// PullLess compares two pull requests by a sort of PullSorts; a leading - turns it round. Equal
// ones stand as need puts them: what needs the owner first, the new before the old.
func PullLess(sort string, a, b Record, na, nb PullNeed) int {
	col, back := strings.CutPrefix(strings.TrimSpace(sort), "-")
	rank := func(n PullNeed) int {
		return slices.IndexFunc(PullGroups(true), func(g [2]string) bool { return g[0] == n.Group })
	}
	need := cmp.Or(cmp.Compare(rank(na), rank(nb)), cmp.Compare(boolRank(nb.New), boolRank(na.New)), na.Waits.Compare(nb.Waits), cmp.Compare(a.ID, b.ID))
	var by int
	switch col {
	case "repo":
		by = cmp.Or(cmp.Compare(a.StringProp("repo"), b.StringProp("repo")), cmp.Compare(a.IntProp("number"), b.IntProp("number")))
	case "number":
		by = cmp.Compare(a.IntProp("number"), b.IntProp("number"))
	case "title":
		by = cmp.Compare(strings.ToLower(a.Title()), strings.ToLower(b.Title()))
	case "age":
		by = nb.Waits.Compare(na.Waits) // the youngest first
	case "size":
		by = cmp.Compare(a.IntProp("added")+a.IntProp("removed"), b.IntProp("added")+b.IntProp("removed"))
	case "account":
		by = cmp.Compare(a.StringProp("account"), b.StringProp("account"))
	default:
		by, need = need, 0
	}
	if back {
		by = -by
	}
	return cmp.Or(by, need)
}

package queue

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// RepairAlertSetting says from which attempt on the owner hears of a repair.
const RepairAlertSetting = "queue.repair_alert_threshold"

// repairAlertFallback counts only where the setting was never saved.
const repairAlertFallback = 3

var (
	repairsAnywhere = regexp.MustCompile(`(?i)\brepairs:?\s+(v\d+\.\d+\.\d+)\b`)
	repairsLine     = regexp.MustCompile(`(?im)^[ \t]*(?:[-*>#]+[ \t]*)?\**repairs:?\**:?[ \t]+(v\d+\.\d+\.\d+)\b`)
)

// RepairsIn is the release that a hand-in says it repairs, as "Repairs v1.2.3". In a title that can
// stand anywhere. In a longer text it has to begin a line, so that a sentence about it does not count.
func RepairsIn(title string, texts ...string) string {
	if m := repairsAnywhere.FindStringSubmatch(title); m != nil {
		return m[1]
	}
	for _, text := range texts {
		if m := repairsLine.FindStringSubmatch(text); m != nil {
			return m[1]
		}
	}
	return ""
}

// RepairAlertThreshold is the attempt from which on the owner hears of a repair. 0: never.
func RepairAlertThreshold(ctx context.Context, st *store.Store) int {
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: RepairAlertSetting})
	if err != nil {
		return repairAlertFallback
	}
	value, ok := rec.Prop("value")
	if !ok || value == nil {
		return repairAlertFallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(domain.FormatValue(value)))
	if err != nil {
		return repairAlertFallback
	}
	return max(0, n)
}

// linked is the entry with its place in the chain of repairs. all are the entries of the queue, and
// earlier the one of the same branch before this one: when that never went out, it was the same repair.
// The attempt is never lower than what went out for the same root release already, whatever was said.
func (e Entry) linked(all []domain.Record, earlier domain.Record) Entry {
	e.RepairOf = cmp.Or(strings.TrimSpace(e.RepairOf), RepairsIn(e.Title, e.Text, e.Handoff))
	if e.RepairOf == "" && earlier.StringProp("state") != domain.EntryDone {
		e.RepairOf = earlier.StringProp("repairOf")
		e.RepairRoot = cmp.Or(e.RepairRoot, earlier.StringProp("repairRoot"))
		e.RepairAttempt = max(e.RepairAttempt, earlier.IntProp("repairAttempt"))
	}
	if e.RepairOf == "" {
		return e
	}
	if e.RepairRoot = strings.TrimSpace(e.RepairRoot); e.RepairRoot == "" {
		e.RepairRoot = e.RepairOf
		for _, r := range all {
			if r.StringProp(domain.EntryOutIn) == e.RepairOf && r.StringProp("repairRoot") != "" {
				e.RepairRoot = r.StringProp("repairRoot")
			}
		}
	}
	e.RepairAttempt = max(1, e.RepairAttempt)
	for _, r := range wentOutFor(all, e.RepairRoot) {
		e.RepairAttempt = max(e.RepairAttempt, r.IntProp("repairAttempt")+1)
	}
	return e
}

// repairProps is the place in the chain as properties, or nothing for what repairs no release.
func (e Entry) repairProps() map[string]any {
	if e.RepairOf == "" {
		return nil
	}
	return map[string]any{"repairOf": e.RepairOf, "repairRoot": e.RepairRoot, "repairAttempt": e.RepairAttempt}
}

// wentOutFor are the repairs of a root release that went out, the oldest first.
func wentOutFor(all []domain.Record, root string) []domain.Record {
	return slices.DeleteFunc(slices.Clone(all), func(r domain.Record) bool {
		return root == "" || r.StringProp("repairRoot") != root || r.StringProp("state") != domain.EntryDone
	})
}

// RepairsBefore are the repairs that went out for the same root release as this entry, the oldest first.
func RepairsBefore(ctx context.Context, st *store.Store, e domain.Record) ([]domain.Record, error) {
	all, err := entriesOf(ctx, st, e.StringProp("queueId"), true)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(wentOutFor(all, e.StringProp("repairRoot")), func(r domain.Record) bool { return r.ID == e.ID }), nil
}

package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Settings of the rule that removes old steps from the history.
const (
	HistoryStepsSetting    = "history.remove_steps"
	HistoryStepDaysSetting = "history.step_days"
)

// HistoryStepsRow is the row of the System page about old steps in the history.
const HistoryStepsRow = SystemMabuchii + ":history-steps"

// HistorySteps says which steps in the history a rule takes. A step is an entry of a value that
// was still being written: another one took its place soon after.
type HistorySteps struct {
	Rule     string                `json:"rule"`
	Days     int                   `json:"days"`
	Off      string                `json:"off,omitempty"` // why the rule takes nothing
	Entries  int                   `json:"entries"`
	Bytes    uint64                `json:"bytes"`
	Kept     int                   `json:"kept"` // entries of the same records and age that stay
	Records  int                   `json:"records"`
	First    time.Time             `json:"first,omitzero"`
	Last     time.Time             `json:"last,omitzero"`
	Nouns    []HistoryStepsOf      `json:"nouns,omitempty"`
	Examples []HistoryStepsExample `json:"examples,omitempty"`
}

// HistoryStepsOf is the share of one noun.
type HistoryStepsOf struct {
	Noun    string `json:"noun"`
	Records int    `json:"records"`
	Entries int    `json:"entries"`
	Bytes   uint64 `json:"bytes"`
	Kept    int    `json:"kept"`
}

// HistoryStepsExample is one record, with what goes and what stays.
type HistoryStepsExample struct {
	Ref     Ref       `json:"ref"`
	Title   string    `json:"title"`
	Entries int       `json:"entries"`
	Bytes   uint64    `json:"bytes"`
	Kept    int       `json:"kept"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
}

// examplesShown is how many records are named.
const examplesShown = 3

// Add counts what goes and stays of one record.
func (h *HistorySteps) Add(one HistoryStepsExample) {
	i := slices.IndexFunc(h.Nouns, func(n HistoryStepsOf) bool { return n.Noun == one.Ref.Kind })
	if i < 0 {
		i, h.Nouns = len(h.Nouns), append(h.Nouns, HistoryStepsOf{Noun: one.Ref.Kind})
	}
	n := &h.Nouns[i]
	n.Kept, h.Kept = n.Kept+one.Kept, h.Kept+one.Kept
	if one.Entries == 0 {
		return
	}
	n.Records, n.Entries, n.Bytes = n.Records+1, n.Entries+one.Entries, n.Bytes+one.Bytes
	h.Records, h.Entries, h.Bytes = h.Records+1, h.Entries+one.Entries, h.Bytes+one.Bytes
	if h.First.IsZero() || one.First.Before(h.First) {
		h.First = one.First
	}
	if one.Last.After(h.Last) {
		h.Last = one.Last
	}
	h.Examples = append(h.Examples, one)
	slices.SortStableFunc(h.Examples, func(a, b HistoryStepsExample) int { return b.Entries - a.Entries })
	h.Examples = h.Examples[:min(examplesShown, len(h.Examples))]
}

// Table shows it as text, for the question and the command line.
func (h HistorySteps) Table() string {
	if h.Off != "" {
		return h.Off
	}
	if h.Entries == 0 {
		return fmt.Sprintf("Nothing to remove: no steps are older than %d days", h.Days)
	}
	at := func(t time.Time) string { return t.Local().Format("2 Jan 15:04") }
	records := "one record"
	if h.Records != 1 {
		records = fmt.Sprintf("%d records", h.Records)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d entries, %s, in the history of %s, from %s to %s\n", h.Entries, SystemSize(h.Bytes), records, at(h.First), at(h.Last))
	for _, n := range h.Nouns {
		fmt.Fprintf(&b, "%s: %d entries go, %d of the same age stay\n", n.Noun, n.Entries, n.Kept)
	}
	b.WriteString("Examples:\n")
	for _, e := range h.Examples {
		fmt.Fprintf(&b, "- %s: %d go, %d stay, %s to %s\n", oneLine(e.Title, 40), e.Entries, e.Kept, at(e.First), at(e.Last))
	}
	return strings.TrimRight(b.String(), "\n")
}

func oneLine(text string, most int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return string(r)
}

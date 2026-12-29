package dispatch

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

type topicRow struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	OtherNames  string    `json:"otherNames,omitempty"`
	Description string    `json:"description,omitempty"`
	PartOf      string    `json:"partOf,omitempty"`
	Exchanges   int       `json:"exchanges"`
	Last        time.Time `json:"last,omitzero"`
}

type topicRows []topicRow

// Table is the text the CLI prints.
func (rows topicRows) Table() string {
	var b strings.Builder
	line := func(cells ...any) {
		fmt.Fprintf(&b, "%-15.15s  %-30.30s  %9v  %-4s  %-24.24s  %s\n", cells...)
	}
	line("ID", "TOPIC", "EXCHANGES", "AGE", "PART OF", "OTHER NAMES")
	for _, r := range rows {
		age := "-"
		if !r.Last.IsZero() {
			age = domain.AgeSince(r.Last, time.Now())
		}
		line(r.ID, r.Title, r.Exchanges, age, cmp.Or(r.PartOf, "-"), cmp.Or(r.OtherNames, "-"))
	}
	return b.String()
}

type saidRow struct {
	TurnID string    `json:"turnId"`
	PaneID string    `json:"paneId,omitempty"`
	At     time.Time `json:"at"`
	Topic  string    `json:"topic"`
	Said   []string  `json:"said"`
	Answer []string  `json:"answer,omitempty"`
	By     string    `json:"linkedBy"`
}

type saidRows []saidRow

// Table is what was said, with the exchange and its age above each text.
func (rows saidRows) Table() string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%-15.15s  %-4s  %s\n", r.TurnID, domain.AgeSince(r.At, time.Now()), r.Topic)
		for _, text := range r.Said {
			b.WriteString("  > " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n  > ") + "\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

package queues

import "ofam.dev/mabuchii/internal/domain"

// Found is what the shell read for the page, in the background. Stamp changes when something in
// it did, so the page reads nothing again while it is the same.
type Found struct {
	Stamp   int64
	Queues  []domain.Record
	Entries []domain.Record
	Runs    []domain.Record
	Answers []domain.Record
	Made    []domain.Record // the records of the nouns that queues name in their page
	Told    []domain.Record // messages to the pane of the entry that is open
	Problem string
}

// Reader is an optional Snapshot capability: those records, or false when they were not read yet.
type Reader interface {
	QueueRecords() (Found, bool)
}

package page

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Write is a change of the owner that is not saved yet, or that could not be.
type Write struct {
	ID          string
	Ref         domain.Ref
	What        string // what it is about, in words
	Icon, Color string // of the noun
	Failed      bool
	Since       time.Time
	Why         string // it could not be saved
	Drop        string // what giving it up is called
	Values      []WriteValue
	More        int // other records that change with it
}

// WriteValue is a property and what it is to be.
type WriteValue struct{ Label, Value string }

// WritesSource is an optional Snapshot capability: the writes that are open or failed, the oldest
// first.
type WritesSource interface{ Writes() []Write }

// WritesOf returns them when s has them.
func WritesOf(s Snapshot) []Write {
	if src, ok := s.(WritesSource); ok {
		return src.Writes()
	}
	return nil
}

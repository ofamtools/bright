package page

import "bright/internal/domain"

// ShowReads hands over the last times that Bright read a source by itself, the newest first,
// or why the list could not be read.
type ShowReads struct {
	Reads    []domain.SourceRead
	Err      error
	Archived []domain.Record // what the owner archived of that source: the lists leave it out
}

func (ShowReads) intent() {}

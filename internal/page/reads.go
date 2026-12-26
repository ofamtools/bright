package page

import (
	"time"

	"bright/internal/domain"
)

// ShowReads hands over the last times that Bright read a source by itself, the newest first,
// or why the list could not be read.
type ShowReads struct {
	Reads    []domain.SourceRead
	Err      error
	Archived []domain.Record // what the owner archived of that source: the lists leave it out
}

func (ShowReads) intent() {}

// ShowPull hands over what Bright read of one pull request, or of one of its commits (Key then
// ends with #<hash>). Diffs are the changes of its files, by path. Known is false when nothing
// was read yet; Asked says that a read is under way.
type ShowPull struct {
	Key          string
	Detail       domain.PullDetail
	Diffs        map[string]domain.FileDiff
	At           time.Time
	Error        string
	Asked, Known bool
}

func (ShowPull) intent() {}

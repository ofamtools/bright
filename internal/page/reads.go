package page

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// ShowReads hands over the last times that Mabuchii read a source by itself, the newest first,
// or why the list could not be read.
type ShowReads struct {
	Reads    []domain.SourceRead
	Err      error
	Archived []domain.Record // what the owner archived of that source: the lists leave it out
}

func (ShowReads) intent() {}

// ShowPull hands over what Mabuchii read of one pull request, or of one of its commits (Key then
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

// OutIn is in which release the work for a record went out, or why it is not out yet. It is empty
// when nothing was handed in for the record.
type OutIn struct {
	Short string      `json:"short"` // for a list: the version, or a few words
	Out   bool        `json:"out"`   // all of it is out
	Parts []OutInPart `json:"parts"`
}

// Text is the answer in one line.
func (o OutIn) Text() string {
	if len(o.Parts) == 0 || len(o.Parts[0].Rows) == 0 {
		return ""
	}
	main := o.Parts[0].Rows[0]
	return main.Name + ": " + main.Says
}

// OutInPart is some lines of it with a title.
type OutInPart struct {
	Title string     `json:"title"`
	Rows  []OutInRow `json:"rows"`
}

// OutInRow is one line, and the record that it leads to, if any. Tone is the name of a colour.
type OutInRow struct {
	Main bool       `json:"-"` // the answer itself
	Sign string     `json:"-"`
	Tone string     `json:"-"`
	Name string     `json:"name"`
	Says string     `json:"says"`
	When string     `json:"when,omitempty"`
	Open domain.Ref `json:"opens"`
}

// Releases is an optional Snapshot capability: what the records of releases say about any other
// record. Short is only OutIn.Short, for each row of a list.
type Releases interface {
	OutIn(ref domain.Ref) OutIn
	OutInShort(ref domain.Ref) string
}

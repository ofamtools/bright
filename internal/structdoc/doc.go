// Package structdoc finds the structure in the text of a JSON, JSON Lines, CSV, TSV or Markdown
// file, and says how the text has to change to change that structure. It never writes a file
// anew: a change is a list of Splices, so all that was not touched stays as it was typed, with
// its order, its spaces and its numbers. It imports only the standard library.
package structdoc

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Span is a part of the text, in bytes, up to but without End.
type Span struct{ Start, End int }

// Of is that part of the text.
func (s Span) Of(text string) string { return text[s.Start:s.End] }

// Splice puts Text in place of the bytes from Start up to End.
type Splice struct {
	Start, End int
	Text       string
}

// SyntaxError says where a text stops making sense.
type SyntaxError struct {
	Offset int
	What   string
}

func (e *SyntaxError) Error() string { return e.What }

func broken(offset int, format string, args ...any) *SyntaxError {
	return &SyntaxError{Offset: offset, What: fmt.Sprintf(format, args...)}
}

// Apply gives the text with the splices in it. They count from the text as it is and do not
// overlap.
func Apply(text string, splices []Splice) string {
	all := slices.Clone(splices)
	slices.SortStableFunc(all, func(a, b Splice) int { return a.Start - b.Start })
	var out strings.Builder
	at := 0
	for _, s := range all {
		out.WriteString(text[at:s.Start])
		out.WriteString(s.Text)
		at = s.End
	}
	out.WriteString(text[at:])
	return out.String()
}

// HasLines is whether a file of that name holds a JSON value on each line.
func HasLines(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jsonl", ".ndjson":
		return true
	}
	return false
}

// Package filelist is the list of changed files that every page uses: moving in it, copying
// paths, going to the agent or the worktree, and opening the diff of a file. Where the files come
// from makes no difference to it (domain.FileList).
package filelist

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
)

// OpenDiff is the action that enter on a file runs, on every page.
const OpenDiff = "ui.files.diff"

// The commands that a page with files passes on to Act or List.Do.
const (
	CopyPath     = "files.copy_path"
	CopyPaths    = "files.copy_paths"
	GoToAgent    = "files.agent"
	GoToWorktree = "files.worktree"
)

// Row is one line: a file, or something that the page draws itself between the files.
type Row struct {
	id   string
	from domain.FileSource
	file *domain.ChangedFile
	own  any
	lead int
}

// Files makes a row of each file.
func Files(l domain.FileList) []Row {
	out := make([]Row, len(l.Files))
	for i := range l.Files {
		out[i] = Row{id: l.Source.Name() + "\x00" + l.Files[i].Path, from: l.Source, file: &l.Files[i]}
	}
	return out
}

// Own is a line of the page itself. id must stay the same from one read to the next.
func Own(id string, line any) Row { return Row{id: id, own: line} }

// Below is the row with lines of the page above it, such as a heading.
func (r Row) Below(lines int) Row {
	r.lead = lines
	return r
}

// Lead is how many lines there are.
func (r Row) Lead() int { return r.lead }

// File is the file of the row, if it is one.
func (r Row) File() (domain.ChangedFile, bool) {
	if r.file == nil {
		return domain.ChangedFile{}, false
	}
	return *r.file, true
}

// Line is what the page gave to Own.
func (r Row) Line() any { return r.own }

// Source is the list that the file is in.
func (r Row) Source() domain.FileSource { return r.from }

func (r Row) lines(first bool) int {
	if first && r.lead > 1 {
		return r.lead // no blank line at the top
	}
	return r.lead + 1
}

func (r Row) name() string { return r.id }
func (r Row) isFile() bool { return r.file != nil }

// Act carries out one of the commands on a file. all are the files that are listed with it.
func Act(command string, from domain.FileSource, file domain.ChangedFile, all []string) []page.Effect {
	switch command {
	case CopyPath:
		path := filepath.Join(from.Dir, file.Path)
		return []page.Effect{page.Copy{Text: path, What: "the path of " + filepath.Base(path)}}
	case CopyPaths:
		return []page.Effect{page.Copy{Text: strings.Join(all, "\n"), What: fmt.Sprintf("%d paths", len(all))}}
	case GoToWorktree:
		if from.Kind == domain.FilesDirty {
			return []page.Effect{page.Open{Ref: domain.Ref{Kind: "worktree", ID: from.ID}}}
		}
		return no("This list is not from a worktree")
	case GoToAgent:
		if one, ok := file.By.Pane(); ok {
			return GoTo(one)
		} else if len(file.By.Panes) > 1 {
			return no("It is not known which one changed it: " + file.By.Text())
		}
		return no("It is not known who changed it")
	}
	return nil
}

// GoTo goes to an agent, or to the record of one that has ended.
func GoTo(pane domain.WorkPane) []page.Effect {
	switch pane.Status {
	case "", "exited", "archived":
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: "pane", ID: pane.ID}}}
	}
	return []page.Effect{page.Attach{Pane: pane.ID, OnAgents: true}}
}

func no(text string) []page.Effect { return []page.Effect{page.Status{Text: text, IsErr: true}} }

// Diff is the effect that opens the diff of a file.
func Diff(from domain.FileSource, path string) page.Effect {
	return page.Run{Action: OpenDiff, Args: map[string]any{"source": from.Name(), "file": path}}
}

// Paths are the full paths of the files among the rows.
func Paths(rows []Row) []string {
	var out []string
	for _, r := range rows {
		if f, ok := r.File(); ok {
			out = append(out, filepath.Join(r.Source().Dir, f.Path))
		}
	}
	return out
}

// OnDisk is where a file is on the disk: the file, or the worktree of one that was deleted.
func OnDisk(from domain.FileSource, f domain.ChangedFile) string {
	if f.Letter == domain.LetterDeleted {
		return from.Dir
	}
	return filepath.Join(from.Dir, f.Path)
}

// Record builds an inspectable `file` domain.Record for a changed-file row, preserving any
// stored `file` record metadata from s and enriching it with canonical path parts and git
// status metadata without touching the filesystem.
func Record(s page.Snapshot, from domain.FileSource, f domain.ChangedFile) (domain.Record, bool) {
	rawPath := strings.TrimSpace(f.Path)
	if rawPath == "" {
		return domain.Record{}, false
	}
	fullPath := rawPath
	if dir := strings.TrimSpace(from.Dir); dir != "" && !filepath.IsAbs(rawPath) {
		fullPath = filepath.Join(dir, rawPath)
	}
	var existing *domain.Record
	if s != nil {
		if id := domain.FileRecordID(fullPath); id != "" {
			if stored, ok := s.Record(domain.Ref{Kind: "file", ID: id}); ok {
				existing = &stored
			}
		}
	}
	rec := domain.BuildFSRecord(fullPath, false, nil, existing)
	if rec.Props == nil {
		rec.Props = map[string]any{}
	}
	rec.Props["relativePath"] = rawPath
	if f.Letter != "" {
		rec.Props["gitStatus"] = f.Letter
	}
	if w := f.Word(); w != "" {
		rec.Props["changeKind"] = w
	}
	if f.Staged != "" {
		rec.Props["staged"] = f.Staged
	}
	if f.Added > 0 {
		rec.Props["added"] = f.Added
	}
	if f.Removed > 0 {
		rec.Props["removed"] = f.Removed
	}
	if f.OldPath != "" {
		rec.Props["oldPath"] = f.OldPath
	}
	if f.Size > 0 {
		rec.Props["sizeBytes"] = f.Size
		rec.Props["size"] = domain.FormatFileSize(f.Size)
	}
	if !f.ChangedAt.IsZero() {
		rec.Props["modifiedAt"] = f.ChangedAt.UTC().Format(time.RFC3339)
	}
	if from.Kind != "" && from.ID != "" {
		rec.Props["source"] = from.Name()
	}
	return rec, true
}

// List is the place of the cursor. The page keeps the rows and passes them in.
type List struct {
	cursor list.List
	height int
	on     string // the row with the cursor at the last Settle
}

// Do moves in the list, or acts on the row with the cursor. done is false for what the page has
// to do itself: all that is about a line of its own.
func (l *List) Do(in page.Intent, rows []Row) (out []page.Effect, done bool) {
	switch in := in.(type) {
	case page.Select:
		l.cursor.Select(in.Index, len(rows))
		return nil, true
	case page.Wheel:
		l.cursor.ScrollPast(in.Delta, len(rows))
		return nil, true
	case page.JumpRoot:
		l.cursor.Select(list.JumpRootIndex(l.cursor.At(len(rows)), len(rows), in.Delta, func(i int) bool {
			return i == 0 || !rows[i].isFile()
		}), len(rows))
		return nil, true
	case page.Click:
		if in.Kind != "row" {
			return nil, false
		}
		l.cursor.Select(in.Index, len(rows))
		if !in.Double {
			return nil, true
		}
		return l.act("open", rows)
	case page.Command:
		return l.act(in.Name, rows)
	}
	return nil, false
}

func (l *List) act(command string, rows []Row) ([]page.Effect, bool) {
	r, ok := l.Current(rows)
	if !ok {
		return nil, false
	}
	if command == CopyPaths {
		return Act(command, r.Source(), domain.ChangedFile{}, Paths(rows)), true
	}
	f, ok := r.File()
	if !ok {
		return nil, false
	}
	if command == "open" {
		return []page.Effect{Diff(r.Source(), f.Path)}, true
	}
	out := Act(command, r.Source(), f, nil)
	return out, out != nil
}

// Current is the row with the cursor.
func (l *List) Current(rows []Row) (Row, bool) {
	if len(rows) == 0 {
		return Row{}, false
	}
	return rows[l.cursor.At(len(rows))], true
}

// Reset goes to the first row.
func (l *List) Reset() { l.cursor.Reset() }

// Find puts the cursor on a file.
func (l *List) Find(rows []Row, from domain.FileSource, path string) bool {
	return l.goTo(rows, from.Name()+"\x00"+path)
}

func (l *List) goTo(rows []Row, id string) bool {
	for i, r := range rows {
		if r.name() == id {
			l.cursor.Select(i, len(rows))
			return true
		}
	}
	return false
}

// StayOn keeps the cursor on its row when the rows are new.
func (l *List) StayOn(old, rows []Row) {
	if was, ok := l.Current(old); ok {
		l.goTo(rows, was.name())
	}
}

// Return puts the cursor back on the row that it was on at the last Settle, for a search that
// changed which rows there are.
func (l *List) Return(rows []Row) { l.goTo(rows, l.on) }

// SetScrollPastEnd lets the list scroll on past its last row.
func (l *List) SetScrollPastEnd(on bool) { l.cursor.SetScrollPastEnd(on) }

// Settle fits the list into lines, with the cursor in sight.
func (l *List) Settle(rows []Row, lines, scrolloff int) {
	l.height, l.on = lines, ""
	if r, ok := l.Current(rows); ok {
		l.on = r.name()
	}
	l.cursor.SettleHeightsWithScrolloff(len(rows), lines, scrolloff, func(i int, first bool) int {
		if i < 0 || i >= len(rows) {
			return 1
		}
		return rows[i].lines(first)
	})
}

// Cursor is the place of the cursor as the page tells it to the shell.
func (l *List) Cursor(rows []Row, chrome int) page.Cursor {
	top, bottom := l.cursor.ViewRange(len(rows))
	return page.Cursor{
		At: l.cursor.At(len(rows)), Size: len(rows), Chrome: chrome, RowHeight: 1,
		ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true,
	}
}

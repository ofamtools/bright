package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Where a list of changed files comes from. A new source needs a name here and a
// reader in gittrack; everything that shows or takes a list works then.
const (
	FilesUnsaved = "unsaved" // of a worktree, since its last commit
	FilesCommit  = "commit"  // of one commit
	// FilesCompare is what the second point changed since it parted from the first, as in
	// git diff from...to. The second point can also be the path of a worktree: then what is not
	// saved there counts too.
	FilesCompare = "compare"
)

// FileSource says which list it is, so that somebody else can ask for the same one.
type FileSource struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`            // the worktree, the commit, or the first point
	To   string `json:"to,omitempty"`  // the second point
	Dir  string `json:"dir,omitempty"` // the folder in which the paths start
}

// Name is the source in one word, as actions take it: unsaved:<worktree>, commit:<hash> or
// compare:<from>..<to>.
func (s FileSource) Name() string {
	if s.To != "" {
		return s.Kind + ":" + s.ID + ".." + s.To
	}
	return s.Kind + ":" + s.ID
}

// ParseFileSource reads such a name.
func ParseFileSource(name string) (FileSource, error) {
	kind, id, ok := strings.Cut(strings.TrimSpace(name), ":")
	if !ok || id == "" || !slices.Contains([]string{FilesUnsaved, FilesCommit, FilesCompare}, kind) {
		return FileSource{}, fmt.Errorf("%q is no list of files: write unsaved:<worktree ID>", name)
	}
	s := FileSource{Kind: kind, ID: id}
	if kind == FilesCompare {
		s.ID, s.To, _ = strings.Cut(id, "..")
	}
	return s, nil
}

// git's letters for what happened to a file.
const (
	LetterNew      = "??" // git has never had it
	LetterAdded    = "A"
	LetterModified = "M"
	LetterDeleted  = "D"
	LetterRenamed  = "R"
	LetterConflict = "U"
)

// How much of a file is chosen for the next commit.
const (
	AllStaged  = "staged"
	PartStaged = "partly"
)

// SamePath is another worktree in which the same file of the repo is not saved either.
type SamePath struct {
	WorktreeID string    `json:"worktreeId"`
	Branch     string    `json:"branch"`
	By         ChangedBy `json:"changedBy"`
}

// ChangedFile is one file of a list. What its source cannot say stays empty.
type ChangedFile struct {
	Path      string     `json:"path"` // from the top folder of the repo
	OldPath   string     `json:"oldPath,omitempty"`
	Letter    string     `json:"letter"`
	Staged    string     `json:"staged,omitempty"`
	Added     int        `json:"added"`
	Removed   int        `json:"removed"`
	Uncounted string     `json:"uncounted,omitempty"` // why the lines are not counted
	Size      int64      `json:"size,omitempty"`
	ChangedAt time.Time  `json:"changedAt,omitzero"` // of the file on disk; a deleted one has none
	By        ChangedBy  `json:"changedBy,omitzero"`
	Also      []SamePath `json:"alsoUnsavedIn,omitempty"`
}

// IsNew reports whether the older side has no version of the file.
func (f ChangedFile) IsNew() bool { return f.Letter == LetterNew || f.Letter == LetterAdded }

// Word is the letter as people read it.
func (f ChangedFile) Word() string {
	switch f.Letter {
	case LetterNew, LetterAdded:
		return "new"
	case LetterDeleted:
		return "deleted"
	case LetterRenamed:
		return "renamed"
	case LetterConflict:
		return "conflict"
	}
	return "changed"
}

// Sign is the one character for the kind of change.
func (f ChangedFile) Sign() string {
	switch f.Letter {
	case LetterNew, LetterAdded:
		return "+"
	case LetterDeleted:
		return "−"
	case LetterRenamed:
		return "→"
	case LetterConflict:
		return "!"
	}
	return "~"
}

// OnlyHere is what is gone when a file that is not saved goes.
func (f ChangedFile) OnlyHere() string {
	switch n := f.Added + f.Removed; {
	case f.Letter == LetterDeleted:
		return "nothing"
	case f.IsNew():
		return "whole file"
	case f.Uncounted != "":
		return "this version"
	case n == 1:
		return "1 line"
	case n == 0:
		return "no lines" // only its mode, or what is staged
	default:
		return fmt.Sprintf("%d lines", n)
	}
}

// FileList is a list of changed files, whatever it comes from. Every page, the command line and
// MCP use this one form.
type FileList struct {
	Source  FileSource    `json:"source"`
	Files   []ChangedFile `json:"files,omitempty"`
	Count   int           `json:"count"` // also those that are left out
	Added   int           `json:"added"`
	Removed int           `json:"removed"`
	LeftOut []string      `json:"leftOut,omitempty"` // what is missing here, in words
}

// NewFileList adds the lines up. count is how many files there are, if some are left out.
func NewFileList(from FileSource, files []ChangedFile, count int, leftOut []string) FileList {
	l := FileList{Source: from, Files: files, Count: max(count, len(files)), LeftOut: leftOut}
	for _, f := range files {
		l.Added, l.Removed = l.Added+f.Added, l.Removed+f.Removed
	}
	return l
}

// Only is the list with some of its files.
func (l FileList) Only(keep func(ChangedFile) bool) FileList {
	files := make([]ChangedFile, 0, len(l.Files))
	for _, f := range l.Files {
		if keep(f) {
			files = append(files, f)
		}
	}
	if len(files) == len(l.Files) {
		return l
	}
	return NewFileList(l.Source, files, len(files), l.LeftOut)
}

// OldestFirst sorts the files by when they changed.
func (l FileList) OldestFirst() {
	slices.SortStableFunc(l.Files, func(x, y ChangedFile) int {
		return cmp.Or(oldFirst(x.ChangedAt, y.ChangedAt), strings.Compare(x.Path, y.Path))
	})
}

// LinesText is the sum of the lines, such as "+403 −98".
func (l FileList) LinesText() string { return LinesText(l.Added, l.Removed) }

// LinesText writes lines that came and went, and leaves out what is 0.
func LinesText(added, removed int) string {
	var out []string
	if added > 0 {
		out = append(out, fmt.Sprintf("+%d", added))
	}
	if removed > 0 {
		out = append(out, fmt.Sprintf("−%d", removed))
	}
	return strings.Join(out, " ")
}

// FileDiff is what is different in one file of a list.
type FileDiff struct {
	Source   FileSource `json:"source"`
	Path     string     `json:"path"`
	Letter   string     `json:"letter"`
	Added    int        `json:"added"`
	Removed  int        `json:"removed"`
	Parts    []DiffPart `json:"parts,omitempty"`
	Note     string     `json:"note,omitempty"` // what is not shown, and why
	CommitAt time.Time  `json:"lastCommitAt,omitzero"`
}

// Table is the diff as text.
func (d FileDiff) Table() string {
	var b strings.Builder
	for _, p := range d.Parts {
		b.WriteString("@@ " + p.Title + "\n")
		for _, l := range p.Lines {
			b.WriteString(cmp.Or(l.Kind, " ") + l.Text + "\n")
		}
	}
	return b.String()
}

// DiffPart is one place in the file.
type DiffPart struct {
	Title string     `json:"title"`
	Lines []DiffLine `json:"lines"`
}

// DiffLine is a line with its number before and now, 0 where it has none.
type DiffLine struct {
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Kind string `json:"kind,omitempty"` // + or -, nothing for a line that stays
	Text string `json:"text"`
}

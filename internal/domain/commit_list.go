package domain

import "time"

// Commit is one commit as every list shows it. What its source cannot say stays empty.
type Commit struct {
	Hash     string    `json:"hash"`
	Subject  string    `json:"subject"`
	Author   string    `json:"author,omitempty"`
	At       time.Time `json:"at"`
	Merge    bool      `json:"merge,omitempty"`    // it brings another branch in
	OnlyHere bool      `json:"onlyHere,omitempty"` // no remote has it
	New      bool      `json:"new,omitempty"`      // since the reader last looked
	Names    []string  `json:"names,omitempty"`    // branches and tags that stand on it
}

// Short is the hash as people read it.
func (c Commit) Short() string { return c.Hash[:min(7, len(c.Hash))] }

// CommitList is a list of commits, whatever it comes from. Pages, the command line and MCP use
// this one form. Source has the same name as the list of files that belongs to it.
type CommitList struct {
	Source  string   `json:"source"` // such as compare:<from>..<to>
	Commits []Commit `json:"commits,omitempty"`
	Count   int      `json:"count"`             // also those that are left out
	LeftOut []string `json:"leftOut,omitempty"` // what is missing here, in words
}

// NewCommitList makes a list, the newest first. count is how many there are, if some are left out.
func NewCommitList(source string, commits []Commit, count int, leftOut []string) CommitList {
	return CommitList{Source: source, Commits: commits, Count: max(count, len(commits)), LeftOut: leftOut}
}

// Only is the list with some of its commits.
func (l CommitList) Only(keep func(Commit) bool) CommitList {
	commits := make([]Commit, 0, len(l.Commits))
	for _, c := range l.Commits {
		if keep(c) {
			commits = append(commits, c)
		}
	}
	if len(commits) == len(l.Commits) {
		return l
	}
	return NewCommitList(l.Source, commits, len(commits), l.LeftOut)
}

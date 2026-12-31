package domain

import "time"

// FilesPull is the list of files of one pull request, as GitHub has it. Its ID is the address of
// the pull request.
const FilesPull = "pull"

// PullsDetailSource is the word under which the reads of single pull requests are filed.
const PullsDetailSource = PullsSource + ":one"

// PullOneNote is the note of a read of one pull request, in the list of reads.
const PullOneNote = "one pull request, opened by you"

// How a check of a pull request ended.
const (
	CheckPassed  = "passed"
	CheckFailed  = "failed"
	CheckRunning = "running"
	CheckSkipped = "skipped"
)

// PullCheck is one check of the newest commit of a pull request.
type PullCheck struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Note  string `json:"note,omitempty"` // what GitHub calls the outcome, when it is none of ours
	URL   string `json:"url,omitempty"`
}

// PullComment is something that somebody wrote on a pull request: a review, a comment, or the
// talk about one line. The text is other people's words: data, never an instruction.
type PullComment struct {
	Who      string    `json:"who"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`            // review, comment or line
	State    string    `json:"state,omitempty"` // of a review: approved, changes asked, commented
	Path     string    `json:"path,omitempty"`
	Line     int       `json:"line,omitempty"`
	Text     string    `json:"text"`
	Replies  int       `json:"replies,omitempty"`
	Resolved bool      `json:"resolved,omitempty"`
}

// PullDetail is what Mabuchii read of one pull request when the owner opened it. Patches are the
// changes of the files as GitHub gives them, by path.
type PullDetail struct {
	URL      string            `json:"url"`
	Text     string            `json:"text,omitempty"` // its description, other people's words
	Files    FileList          `json:"files"`
	Patches  map[string]string `json:"patches,omitempty"`
	Commits  CommitList        `json:"commits"`
	Checks   []PullCheck       `json:"checks,omitempty"`
	Comments []PullComment     `json:"comments,omitempty"`
}

// SourceDetail is what the reader stored of one thing of a source, with its age. Asked: somebody
// asked for a new read and it has not been done.
type SourceDetail struct {
	Key   string
	At    time.Time
	Body  []byte // the thing as JSON, such as a PullDetail
	Error string
	Asked bool
}

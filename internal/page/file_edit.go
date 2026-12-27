package page

// The intents and effects of a page that edits a file.

// Press is a key in normal mode, sent to a page whose Facts say TakesKeys. The page returns the
// keys that it has no use for with a Pass.
type Press struct {
	Name string
	Rune rune
}

func (Press) intent() {}

// Pass hands keys back to the shell, which does with them what it does on any page.
type Pass struct{ Keys []Press }

func (Pass) effect() {}

// Insert is a text to put in at once, such as a paste.
type Insert struct{ Text string }

func (Insert) intent() {}

// Leave is the last thing that a page hears before the window closes.
type Leave struct{}

func (Leave) intent() {}

// ReadFile asks for the text of a file. The page receives FileRead.
type ReadFile struct{ Path string }

func (ReadFile) effect() {}

// FileRead is a file as it is on the disk. Stamp names the text, "" for a file that is not
// there. Draft is what was not saved the last time, and DraftOf the stamp of the text that it
// was made from.
type FileRead struct {
	Path, Text, Stamp string
	HasDraft          bool
	Draft, DraftOf    string
	Err               error
}

func (FileRead) intent() {}

// WriteFile saves a text. Without Force it is refused when the file is not the one with the
// stamp Of any more. The page receives FileWritten.
type WriteFile struct {
	Path, Text, Of string
	Force          bool
}

func (WriteFile) effect() {}

// FileWritten says how saving went. Changed means that somebody else changed the file.
type FileWritten struct {
	Path, Stamp string
	Changed     bool
	Err         error
}

func (FileWritten) intent() {}

// KeepDraft keeps a text that is not saved, so that it is there after a restart. Forget throws
// away what was kept.
type KeepDraft struct {
	Path, Text, Of string
	Forget         bool
}

func (KeepDraft) effect() {}

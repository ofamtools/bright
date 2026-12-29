package editor

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-edit/modal"
	"ofam.dev/o-edit/structdoc"
)

// form is what is in a file.
type form string

const (
	formText     form = "text"
	formJSON     form = "json"
	formTable    form = "table"
	formMarkdown form = "markdown"
)

func formOf(path string) form {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".jsonl", ".ndjson", ".geojson", ".webmanifest":
		return formJSON
	case ".csv", ".tsv":
		return formTable
	case ".md", ".markdown", ".mdx":
		return formMarkdown
	}
	return formText
}

// file is an open file. The text in ed is the only truth: every lens reads its structure from
// it and changes it there, so there is one undo and one thing to save.
type file struct {
	path   string
	is     form
	ed     *modal.Editor
	lenses []lens
	now    lens
	stamp  string // of the text on the disk that this one was made from
	saved  int    // the revision of ed that is on the disk
	kept   int    // the revision that is kept as a draft
	leave  bool   // :wq waits for the file to be saved

	read    int // the revision that the structure was read from
	json    *structdoc.JSON
	table   *structdoc.Table
	outline *structdoc.Outline
	bad     error
}

func openFile(in page.FileRead) *file {
	f := &file{path: in.Path, is: formOf(in.Path)}
	f.load(in)
	text := &textLens{file: f}
	switch f.is {
	case formJSON:
		f.lenses = []lens{newTreeLens(f), newSheetLens(f), text}
	case formTable:
		f.lenses = []lens{newSheetLens(f), text}
	case formMarkdown:
		f.lenses = []lens{text, &headLens{file: f}, &previewLens{file: f}}
	default:
		f.lenses = []lens{text}
	}
	f.now = text
	return f
}

// load takes the text from the disk, and a draft on top of it, which undo takes away again.
func (f *file) load(in page.FileRead) {
	opts := modal.Options{KeepIndent: true, KeepLists: f.is == formMarkdown, Bindings: vimKeys(false)}
	if f.is == formJSON {
		opts.Indent = "  "
	}
	f.ed = modal.New(in.Text, opts)
	f.saved, f.kept, f.stamp, f.read = f.ed.Revision(), f.ed.Revision(), in.Stamp, -1
	if in.HasDraft && in.Draft != in.Text {
		f.ed.Edit(modal.Edit{End: len(in.Text), Text: in.Draft})
		f.kept, f.stamp = f.ed.Revision(), in.DraftOf
	}
}

func (f *file) name() string          { return filepath.Base(f.path) }
func (f *file) folder() string        { return filepath.Dir(f.path) }
func (f *file) at() string            { return f.path }
func (f *file) form() form            { return f.is }
func (f *file) editor() *modal.Editor { return f.ed }
func (f *file) text() string          { return f.ed.Text() }
func (f *file) lens() lens            { return f.now }
func (f *file) onDisk() string        { return f.stamp }
func (f *file) dirty() bool           { return f.ed.Revision() != f.saved }
func (f *file) inText() bool          { return f.now.view() == viewText }
func (f *file) typing() bool          { return f.inText() && f.ed.Mode() == modal.Insert }

func (f *file) views() []view {
	out := make([]view, len(f.lenses))
	for i, l := range f.lenses {
		out[i] = l.view()
	}
	return out
}

// parse reads the structure again if the text has changed.
func (f *file) parse() {
	if f.read == f.ed.Revision() {
		return
	}
	f.read = f.ed.Revision()
	f.json, f.table, f.outline, f.bad = nil, nil, nil, nil
	text := f.text()
	switch f.is {
	case formJSON:
		if strings.TrimSpace(text) != "" {
			f.json, f.bad = structdoc.ParseJSON(text, structdoc.HasLines(f.path))
		}
	case formTable:
		f.table, f.bad = structdoc.ParseTable(text, structdoc.Separator(f.path, text))
	case formMarkdown:
		f.outline = structdoc.ParseOutline(text)
	}
}

// The structure of the text as it was parsed last, or nil.
func (f *file) jsonNow() *structdoc.JSON       { return f.json }
func (f *file) tableNow() *structdoc.Table     { return f.table }
func (f *file) outlineNow() *structdoc.Outline { return f.outline }
func (f *file) parsed() bool                   { return f.read == f.ed.Revision() }

// wrong says what is wrong with the text, or "".
func (f *file) wrong() string {
	if f.bad == nil {
		return ""
	}
	return fmt.Sprintf("Line %d: %s", f.wrongAt().Line+1, f.bad)
}

func (f *file) wrongAt() modal.Pos {
	var bad *structdoc.SyntaxError
	if errors.As(f.bad, &bad) {
		return f.ed.At(bad.Offset)
	}
	return modal.Pos{}
}

// change puts splices into the text as one step of undo.
func (f *file) change(all []structdoc.Splice) {
	edits := make([]modal.Edit, len(all))
	for i, s := range all {
		edits[i] = modal.Edit(s)
	}
	f.ed.Edit(edits...)
	f.parse()
}

// apply puts a change in, or says why there is none.
func (f *file) apply(splices []structdoc.Splice, err error) []page.Effect {
	if err != nil {
		return problem(err.Error())
	}
	f.change(splices)
	return nil
}

// next goes to the lens after this one, or before it.
func (f *file) next(step int) []page.Effect {
	n := len(f.lenses)
	return f.show(f.lenses[(slices.Index(f.lenses, f.now)+step+n)%n].view())
}

// show goes to another view, at the same place of the text.
func (f *file) show(to view) []page.Effect {
	f.parse()
	i := slices.Index(f.views(), to)
	if i < 0 || f.lenses[i] == f.now {
		return nil
	}
	l := f.lenses[i]
	at := f.now.place()
	if wrong := f.wrong(); wrong != "" && l.view() != viewText && l.view() != viewPreview {
		f.toText(f.wrongAt())
		return problem(fmt.Sprintf("%s. The %s is there when that is right", wrong, to))
	}
	if why := l.open(at); why != "" {
		f.toText(f.ed.At(at))
		return status("%s", why)
	}
	f.now = l
	return nil
}

func (f *file) toText(at modal.Pos) {
	for _, l := range f.lenses {
		if l.view() == viewText {
			f.now = l
		}
	}
	f.ed.Go(at)
}

func (f *file) settle(matcher domain.FilterMatcher) {
	const quick = 512 << 10 // up to here the structure is read again after each change
	if f.inText() {
		if f.ed.Mode() != modal.Insert && !f.parsed() && len(f.ed.Text()) <= quick {
			f.parse()
		}
		return
	}
	f.parse()
	if f.bad != nil && f.now.view() != viewPreview { // undo can bring back a text that is not right
		f.toText(f.wrongAt())
		return
	}
	f.now.settle(matcher)
}

// consent is what the user has agreed to: a text that is not right, or to lose what somebody
// else has saved. The one never stands for the other.
type consent struct{ broken, overwrite bool }

// save gives what to write, or says why not.
func (f *file) save(yes consent) []page.Effect {
	if !f.dirty() && f.stamp != "" && !yes.overwrite {
		return status("%s has no changes", f.name())
	}
	f.parse()
	if f.bad != nil && !yes.broken && f.is == formJSON {
		if f.ed.Mode() != modal.Insert {
			f.toText(f.wrongAt())
		}
		return []page.Effect{page.Pick{
			Title: f.name() + " is not right yet", Hint: f.wrong(), Arg: "which_one",
			Choices: []page.Choice{
				{ID: "keep", Label: "Go on editing", Detail: "The cursor is where it goes wrong", Color: "cyan"},
				{ID: "broken", Label: "Save it as it is", Detail: "Programs that read it will fail", Color: "orange"},
			},
		}}
	}
	return []page.Effect{page.WriteFile{Path: f.path, Text: f.text(), Of: f.stamp, Force: yes.overwrite}}
}

func (f *file) stay()         { f.leave = false }
func (f *file) leavesSaved()  { f.leave = true }
func (f *file) leaving() bool { return f.leave }

// waits is true when saving is not over yet: it is being written, or a question is open.
func waits(effects []page.Effect) bool {
	return slices.ContainsFunc(effects, func(e page.Effect) bool {
		switch e.(type) {
		case page.WriteFile, page.Pick:
			return true
		}
		return false
	})
}

func (f *file) wasSaved(stamp string) []page.Effect {
	f.stamp, f.saved, f.kept = stamp, f.ed.Revision(), f.ed.Revision()
	return append(status("Saved %s", f.path), page.KeepDraft{Path: f.path, Forget: true})
}

// readAgain takes what is on the disk now.
func (f *file) readAgain(in page.FileRead) []page.Effect {
	switch {
	case f.stamp == in.Stamp:
		return nil
	case f.dirty():
		return problem(f.name() + " was changed on the disk too. Saving asks which one you want")
	}
	at := f.ed.Cursor()
	f.load(in)
	f.ed.Go(at)
	return status("%s was changed on the disk and is loaded again", f.name())
}

// keepDraft keeps what is not saved. While letters are typed it does so after every few of them,
// or at once with now.
func (f *file) keepDraft(now bool) []page.Effect {
	const few = 20
	since := f.ed.Revision() - f.kept
	if since == 0 || !now && f.ed.Mode() == modal.Insert && max(since, -since) < few {
		return nil
	}
	f.kept = f.ed.Revision()
	return []page.Effect{page.KeepDraft{Path: f.path, Text: f.text(), Of: f.stamp, Forget: !f.dirty()}}
}

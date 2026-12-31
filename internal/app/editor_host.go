package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
)

const (
	pageEditor pageID = "editor"

	maxEditedFile = 8 << 20
)

// doForEditor carries out what a page that edits a file asks for.
func (a *App) doForEditor(p page.Page, effect page.Effect) {
	switch e := effect.(type) {
	case page.Pass:
		a.passKeys(e.Keys)
	case page.ReadFile:
		a.do(p, a.lib.readForEditor(e.Path))
	case page.WriteFile:
		a.do(p, a.guide.writeFromEditor(e))
	case page.KeepDraft:
		a.lib.keepFileDraft(e)
	}
}

func (a *App) openFileEditor(path string) {
	if path = domain.CleanFSPath(path); path == "" {
		return
	}
	read := a.lib.readForEditor(path)
	if read.Err != nil {
		a.ui.setStatus(read.Err.Error(), true)
		return
	}
	a.switchPage(pageEditor)
	a.tell(pageEditor, read)
}

func (l *library) readForEditor(path string) page.FileRead {
	out := page.FileRead{Path: path}
	text, err := readTextFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		out.Err = err
		return out
	default:
		out.Text, out.Stamp = string(text), domain.TextStamp(text)
	}
	if draft, ok := l.fileDraft(path); ok {
		out.HasDraft, out.Draft, out.DraftOf = true, draft.Text, draft.Of
	}
	return out
}

func readTextFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	switch {
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is no file that can be edited", name)
	case info.Size() > maxEditedFile:
		return nil, fmt.Errorf("%s has %d MB, and the editor takes up to %d", name, info.Size()>>20, maxEditedFile>>20)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(text, 0) >= 0 || !utf8.Valid(text) {
		return nil, fmt.Errorf("%s is no UTF-8 text, so saving it could break it", name)
	}
	return text, nil
}

func (g *actionGuide) writeFromEditor(e page.WriteFile) page.FileWritten {
	args := map[string]any{"path": e.Path, "text": e.Text}
	if !e.Force {
		if args["expect"] = e.Of; e.Of == "" {
			args["expect"] = "none"
		}
	}
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second) // others can hold the folder
	defer stop()
	_, err := g.dispatcher.Execute(ctx, "file.write", args)
	if err != nil {
		return page.FileWritten{Path: e.Path, Err: err, Changed: errors.Is(err, domain.ErrFileChanged)}
	}
	return page.FileWritten{Path: e.Path, Stamp: domain.TextStamp([]byte(e.Text))}
}

// fileDraft is a text that was not saved. It is a file of its own, which only the owner can
// read, and no record: what is in the files of the owner does not belong into the history.
type fileDraft struct {
	Path, Text, Of string
}

func (l *library) draftPath(path string) string {
	if l.store == nil || l.store.Path() == "" || strings.Contains(l.store.Path(), ":memory:") {
		return ""
	}
	return filepath.Join(filepath.Dir(l.store.Path()), "drafts", domain.TextStamp([]byte(path))+".json")
}

func (l *library) fileDraft(path string) (fileDraft, bool) {
	at := l.draftPath(path)
	if at == "" {
		return fileDraft{}, false
	}
	var d fileDraft
	raw, err := os.ReadFile(at)
	return d, err == nil && json.Unmarshal(raw, &d) == nil && d.Path == path
}

func (l *library) keepFileDraft(e page.KeepDraft) {
	at := l.draftPath(e.Path)
	if at == "" {
		return
	}
	if e.Forget {
		_ = os.Remove(at)
		return
	}
	if err := writeDraft(at, fileDraft{Path: e.Path, Text: e.Text, Of: e.Of}); err != nil {
		l.ui.setStatus("What you did not save yet is only in this window: "+err.Error(), true)
	}
}

// keepTypedText keeps what is still being typed in the editor when the window closes.
func (a *App) keepTypedText() { a.tell(pageEditor, page.Leave{}) }

func writeDraft(at string, d fileDraft) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(at), ".new-*") // for the owner only
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), at)
}

// pageKeys is about a page that takes all keys: a paste on its way to it, and whether keys are
// on their way back.
type pageKeys struct {
	pasted  strings.Builder
	passing bool
	passed  bool
}

func (p *pageKeys) add(r rune) { p.pasted.WriteRune(r) }

func (p *pageKeys) takePaste() string {
	text := p.pasted.String()
	p.pasted.Reset()
	return text
}

func (p *pageKeys) onTheWayBack() bool { return p.passing }
func (p *pageKeys) resetPassed()       { p.passed = false }
func (p *pageKeys) markPassed()        { p.passed = true }
func (p *pageKeys) wasPassed() bool    { return p.passed }

// pass runs send while the page gets no keys, so that they do not go to it again.
func (p *pageKeys) pass(send func()) {
	was := p.passing
	p.passing = true
	defer func() { p.passing = was }()
	send()
}

// takesKeys is whether the keys go to the page before the shell looks at them.
func (a *App) takesKeys() bool {
	if !a.ui.pageHasText() {
		return false
	}
	f, _ := a.hostedFacts()
	return f.TakesKeys
}

// pressPage gives a key in normal mode to a page that takes them all. What the page can not use
// comes back through passKeys.
func (a *App) pressPage(k keymap.Key) bool {
	if a.keysOf.onTheWayBack() || a.keymap.Pending() != "" || a.ui.isWinPrefixPending() || k.Name == "ctrl+w" || !a.takesKeys() {
		return false
	}
	beforeSeq, beforePage := a.recordedSeq, a.currentPageToken()
	a.keysOf.resetPassed()
	handled := a.tellShown(page.Press{Name: k.Name, Rune: k.Rune})
	if handled && !a.keysOf.wasPassed() && a.recordedSeq == beforeSeq {
		a.recordPagePress(beforePage, k.Name)
	}
	return handled
}

func (a *App) passKeys(keys []page.Press) {
	a.keysOf.markPassed()
	a.keysOf.pass(func() {
		for _, k := range keys {
			a.handleNormalKey(keymap.Key{Name: k.Name, Rune: k.Rune})
		}
	})
}

// collectPasted gathers a paste for a page that takes keys, where its letters would be commands.
func (a *App) collectPasted(k keymap.Key) bool {
	if !a.ui.isPasting() || !a.takesKeys() {
		return false
	}
	var ch rune
	switch {
	case k.NewLine(), k.Name == "enter":
		ch = '\n'
	case k.Name == "tab":
		ch = '\t'
	case k.Rune != 0:
		ch = k.Rune
	default:
		return true
	}
	if a.ui.isPasteManual() && !a.ui.isPasteBracketed() {
		a.tellShown(page.Insert{Text: string(ch)})
		return true
	}
	a.keysOf.add(ch)
	return true
}

func (a *App) insertPasted() {
	if text := a.keysOf.takePaste(); text != "" {
		if !a.editingSettingRecord() {
			text = a.stripPromptText(text)
		}
		if text != "" {
			a.tellShown(page.Insert{Text: text})
		}
	}
}

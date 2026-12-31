// Package editor adapts ofam.dev/o-tui/editor as a Mabuchii page: JSON as a tree or a table,
// CSV as a table, Markdown with an outline and Mabuchii's Markdown preview, and each format as
// Vim-modal text. All views share one buffer, undo history, and draft/save lifecycle.
package editor

import (
	"fmt"
	"os"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	markdown "ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	oeditor "ofam.dev/o-tui/editor"
	oreader "ofam.dev/o-tui/reader"
	oscreen "ofam.dev/o-tui/screen"
	osearch "ofam.dev/o-tui/searchbox"
)

// Page wraps an ofam.dev/o-tui/editor.Editor as a Mabuchii page.Page.
type Page struct {
	core     *oeditor.Editor
	style    markdown.MarkdownStyle
	scr      *render.Screen
	fileInfo map[string]os.FileInfo
}

type previewContent struct {
	lines  []markdown.MarkdownLine
	screen **render.Screen
}

func (pc previewContent) Format() string { return "markdown" }
func (pc previewContent) Len() int       { return len(pc.lines) }
func (pc previewContent) Draw(_ *oscreen.Screen, i, x, y, w int, _, bg vt.Color, pal oscreen.Palette) {
	if pc.screen != nil && *pc.screen != nil && i >= 0 && i < len(pc.lines) {
		pc.lines[i].Draw(*pc.screen, x, y, w, bg, pal)
	}
}

type liveFilterMatcher struct {
	core    *oeditor.Editor
	matcher domain.FilterMatcher
}

func (m liveFilterMatcher) IsEmpty() bool {
	if m.core.SearchText() == "" {
		return true
	}
	return m.matcher.IsEmpty()
}

func (m liveFilterMatcher) Fuzzy() bool { return m.matcher.Fuzzy() }

func (m liveFilterMatcher) MatchText(text string) (int, bool) {
	if m.core.SearchText() == "" {
		return 0, true
	}
	return m.matcher.MatchText(text)
}

func newPage() *Page {
	p := &Page{}
	p.core = oeditor.New(oeditor.Options{
		Settings: oeditor.DefaultSettings(),
		EmptyLines: []string{
			"No file is open.",
			"Open a file from Files to edit it here.",
			"From a shell: mabu file edit --path FILE",
		},
		Preview: func(text string, width int, pal oscreen.Palette) oreader.Content {
			return previewContent{
				lines:  markdown.Markdown(text, width, pal, pal.Text, p.style),
				screen: &p.scr,
			}
		},
	})
	return p
}

// Spec registers the editor page with Mabuchii's page host.
func Spec() page.Spec {
	defs := oeditor.DefaultKeys()
	keys := make([]page.Key, len(defs))
	for i, k := range defs {
		keys[i] = page.Key{
			Name:      k.Key,
			Mode:      k.Mode,
			When:      k.When,
			EndsCount: k.EndsCount,
			Intent:    page.Command{Name: k.Command},
		}
	}
	return page.Spec{
		New:  func() page.Page { return newPage() },
		Keys: keys,
	}
}

// Dirty returns the paths of all open files with unsaved modifications.
func (p *Page) Dirty() []string { return p.core.Dirty() }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	badge := page.Badge{Text: "EDITOR", Color: "amber"}
	f := p.core.Facts()
	if !f.Open {
		return page.Facts{Badge: badge, Extra: map[string]string{"open": "false"}}
	}
	extra := map[string]string{
		"open":    "true",
		"view":    string(f.View),
		"form":    string(f.Form),
		"changed": fmt.Sprint(f.Changed),
	}
	if f.Scope != "" {
		extra["scope"] = f.Scope
	}
	focused, hasFocused := p.focusedFileRecord(s, f)
	out := page.Facts{
		Focused:    focused,
		HasFocused: hasFocused,
		Badge:      badge,
		Search:     &page.SearchBox{Text: f.Search.Text, Caret: f.Search.Caret},
		Places:     []string{f.Path},
		TakesKeys:  f.TakesKeys,
		Editing:    f.Editing,
		Caret:      f.Caret,
		TextLen:    f.TextLen,
		EditText:   f.EditText,
		Cursor: page.Cursor{
			At:          f.Cursor.At,
			Size:        f.Cursor.Size,
			Columns:     f.Cursor.Columns,
			Chrome:      f.Cursor.Chrome,
			RowHeight:   f.Cursor.RowHeight,
			ViewTop:     f.Cursor.ViewTop,
			ViewBottom:  f.Cursor.ViewBottom,
			HasViewport: f.Cursor.HasViewport,
		},
		Extra: extra,
	}
	if f.View != oeditor.ViewText {
		out.ModeFor = "*"
	}
	if f.HasAcross {
		out.SetAcross(f.Across)
	}
	return out
}

func (p *Page) cacheFileInfo(rawPath string) {
	clean := domain.CleanFSPath(rawPath)
	if clean == "" {
		return
	}
	info, err := os.Stat(clean)
	if err != nil {
		return
	}
	if p.fileInfo == nil {
		p.fileInfo = map[string]os.FileInfo{}
	}
	p.fileInfo[clean] = info
}

func (p *Page) focusedFileRecord(s page.Snapshot, f oeditor.Facts) (domain.Record, bool) {
	clean := domain.CleanFSPath(f.Path)
	if clean == "" {
		return domain.Record{}, false
	}
	var existing *domain.Record
	if s != nil {
		if stored, found := s.Record(domain.Ref{Kind: "file", ID: domain.FileRecordID(clean)}); found {
			existing = &stored
		}
	}
	rec := domain.BuildFSRecord(clean, false, p.fileInfo[clean], existing)
	if lang := domain.CodeLanguage(clean, string(f.Form)); lang != "" {
		rec.Props["language"] = lang
	}
	if view := strings.TrimSpace(string(f.View)); view != "" {
		rec.Props["view"] = view
	}
	rec.Props["changed"] = f.Changed
	return rec, true
}

func (p *Page) applySettings(s page.Snapshot) {
	if s == nil {
		return
	}
	p.style = markdown.ReadingStyle(s, false)
	p.core.ApplySettings(oeditor.Settings{
		VimKeys:        s.Flag("editor.vim_keys", false),
		Wrap:           s.Flag("editor.wrap", true),
		LineNumbers:    s.Flag("editor.line_numbers", true),
		StructureFirst: s.Flag("editor.structure_first", true),
		ScrollPastEnd:  page.ScrollsPastEnd(s),
	})
}

func (p *Page) syncFilter(s page.Snapshot) {
	q := p.core.SearchText()
	if q == "" {
		p.core.SetFilter(oeditor.Filter{})
		return
	}
	mode := searchbox.Mode(s, "*")
	m := domain.CompileFilterMode(mode, q)
	p.core.SetFilter(oeditor.Filter{
		Key:     m.Spec().ID + "\x00" + m.Query(),
		Matcher: liveFilterMatcher{core: p.core, matcher: m},
	})
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.applySettings(s)
	var events []oeditor.Event
	switch in := in.(type) {
	case page.FileRead:
		p.cacheFileInfo(in.Path)
		events = p.core.OpenFile(oeditor.FileRead{
			Path:     in.Path,
			Text:     in.Text,
			Stamp:    in.Stamp,
			HasDraft: in.HasDraft,
			Draft:    in.Draft,
			DraftOf:  in.DraftOf,
			Err:      in.Err,
		})
	case page.FileWritten:
		p.cacheFileInfo(in.Path)
		events = p.core.FileWritten(oeditor.FileWritten{
			Path:    in.Path,
			Stamp:   in.Stamp,
			Changed: in.Changed,
			Err:     in.Err,
		})
	case page.Settle:
		p.core.Settle(in.W, in.H, in.Scrolloff)
	case page.Command:
		events = p.core.Command(in.Name, in.N, in.Arg)
	case page.Press:
		events = p.core.Press(in.Name, in.Rune)
	case page.Insert:
		events = p.core.InsertText(in.Text)
	case page.ReplaceText:
		events = p.core.ReplaceText(in.Back, in.Text)
	case page.Type:
		events = p.core.Type(in.Rune)
	case page.Edit:
		events = p.core.Edit(in.Op)
	case page.Search:
		events = p.core.Search(osearch.Input{Rune: in.Rune, Paste: in.Paste, Op: in.Op})
	case page.Select:
		events = p.core.Select(in.Index)
	case page.Column:
		events = p.core.Column(in.Step)
	case page.Click:
		events = p.core.Click(in.Kind, in.Index, in.Sub)
	case page.Wheel:
		events = p.core.Wheel(in.Delta)
	case page.Leave:
		events = p.core.Leave()
	}
	if p.core.HasFile() {
		p.syncFilter(s)
	}
	return toEffects(events)
}

func (p *Page) Draw(c page.Canvas, _ page.Snapshot) {
	if c.Screen == nil {
		return
	}
	p.scr = c.Screen
	defer func() { p.scr = nil }()
	p.core.Draw(c.Screen.Core(), c.Area, c.Palette, c.Live)
}

func toEffects(events []oeditor.Event) []page.Effect {
	if len(events) == 0 {
		return nil
	}
	out := make([]page.Effect, 0, len(events))
	for _, ev := range events {
		switch e := ev.(type) {
		case oeditor.Status:
			out = append(out, page.Status{Text: e.Text, IsErr: e.IsErr})
		case oeditor.Copy:
			out = append(out, page.Copy{Text: e.Text, What: e.What})
		case oeditor.Prompt:
			out = append(out, page.Prompt{Title: e.Title, Body: e.Body, Hint: e.Hint, Initial: e.Initial, Arg: e.Arg})
		case oeditor.Pick:
			choices := make([]page.Choice, len(e.Choices))
			for i, c := range e.Choices {
				choices[i] = page.Choice{ID: c.ID, Label: c.Label, Detail: c.Detail, Badge: c.Badge, Color: c.Color}
			}
			out = append(out, page.Pick{Title: e.Title, Hint: e.Hint, Arg: e.Arg, Choices: choices})
		case oeditor.WriteFile:
			out = append(out, page.WriteFile{Path: e.Path, Text: e.Text, Of: e.Of, Force: e.Force})
		case oeditor.ReadFile:
			out = append(out, page.ReadFile{Path: e.Path})
		case oeditor.KeepDraft:
			out = append(out, page.KeepDraft{Path: e.Path, Text: e.Text, Of: e.Of, Forget: e.Forget})
		case oeditor.Mode:
			out = append(out, page.Mode{Insert: e.Insert})
		case oeditor.Pass:
			keys := make([]page.Press, len(e.Keys))
			for i, k := range e.Keys {
				keys[i] = page.Press{Name: k.Name, Rune: k.Rune}
			}
			out = append(out, page.Pass{Keys: keys})
		case oeditor.Back:
			out = append(out, page.Back{})
		}
	}
	return out
}

// Package editor is the page that edits a file: JSON as a tree or a table, CSV as a table,
// Markdown with an outline and a preview, and each of them as text with Vim keys. All views
// change the same text, so that undo, saving and what was not saved are the same in all of them.
package editor

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
	markdown "ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-edit/modal"
	"ofam.dev/o-edit/structdoc"
)

// Page holds the open files. It only leaves a file, and never drops what is not saved.
type Page struct {
	files  []*file
	cur    *file
	search *searchbox.Box
	vim    bool // : ; and , are Vim's
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New:  func() page.Page { return &Page{search: searchbox.New()} },
		Keys: keys(),
	}
}

func keys() []page.Key {
	var out []page.Key
	add := func(when string, rows ...[2]string) {
		for _, r := range rows {
			for name := range strings.FieldsSeq(r[0]) {
				out = append(out, page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: page.Command{Name: r[1]}})
			}
		}
	}
	add("open==true", [][2]string{{"tab", "next_view"}, {"backtab", "prev_view"}, {"ctrl+s", "save"}, {"alt+n", "next_file"}}...)
	add("open==true && view!=text", [][2]string{{"u", "undo"}, {"ctrl+r", "redo"}}...)
	add("view==tree", [][2]string{
		{"enter", "open"}, {"space", "fold"}, {"E", "fold_all"}, {"O ctrl+e", "edit"}, {"C", "edit_raw"}, {"R", "rename"},
		{"o", "add"}, {"a", "add_inside"}, {"x", "remove"}, {"p", "put"}, {"D", "duplicate"}, {"K", "up"}, {"J", "down"}, {"~", "sort"},
		{"y", "copy"}, {"Y", "copy_path"}, {"f", "find_path"}, {"=", "indent"}, {"-", "compact"},
	}...)
	add("view==table", [][2]string{
		{"enter O ctrl+e", "edit"}, {"m", "scope"}, {"E", "wide"}, {"+", "wider"}, {"-", "narrower"}, {"=", "plain_width"}, {"~", "sort"},
		{"o", "add"}, {"a", "add_above"}, {"x", "remove"}, {"p", "put"}, {"D", "duplicate"}, {"K", "up"}, {"J", "down"},
		{"A", "add_column"}, {"R", "rename"}, {"<", "left"}, {">", "right"}, {"y", "copy"}, {"Y", "copy_row"},
	}...)
	add("view==outline", [][2]string{
		{"enter O ctrl+e", "open"}, {"K", "up"}, {"J", "down"}, {">", "deeper"}, {"<", "higher"}, {"y", "copy"}, {"Y", "copy_path"},
	}...)
	add("view==text && form==markdown", [2]string{"ctrl+t", "toggle_box"})
	for _, r := range [][2]string{{"esc", "normal"}, {"enter", "newline"}, {"tab", "indent_here"}, {"ctrl+s", "save"}} {
		out = append(out, page.Key{Name: r[0], Mode: "insert", Intent: page.Command{Name: r[1]}})
	}
	return out
}

// vimKeys takes the keys away from the text that stay with Bright. They can be given to Vim.
func vimKeys(all bool) []modal.Binding {
	if all {
		return nil
	}
	return []modal.Binding{{Mode: "motion", Keys: ";"}, {Mode: "motion", Keys: ","}}
}

// Dirty are the files with changes that are not saved.
func (p *Page) Dirty() []string {
	var out []string
	for _, f := range p.files {
		if f.dirty() {
			out = append(out, f.at())
		}
	}
	return out
}

func (p *Page) Facts(page.Snapshot) page.Facts {
	badge, f := page.Badge{Text: "EDITOR", Color: "amber"}, p.cur
	if f == nil {
		return page.Facts{Badge: badge, Extra: map[string]string{"open": "false"}}
	}
	out := page.Facts{
		Badge: badge, Search: p.search.Facts(), Places: []string{f.at()},
		Extra: map[string]string{"open": "true", "view": string(f.lens().view()), "form": string(f.form()), "changed": fmt.Sprint(f.dirty())},
	}
	if !f.inText() {
		out.ModeFor = "*"
	}
	f.lens().facts(&out)
	return out
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	was := p.cur
	out := p.do(in, s)
	if p.cur == nil {
		return out
	}
	p.cur.settle(p.search.Matcher(s, "*"))
	if p.cur != was && s != nil {
		p.look(s)
	}
	_, leaving := in.(page.Leave)
	return append(out, p.cur.keepDraft(leaving)...)
}

// look takes the settings that the text needs.
func (p *Page) look(s page.Snapshot) {
	p.vim = s.Flag("editor.vim_keys", false)
	p.cur.editor().Bind(vimKeys(p.vim))
	switch lens := p.cur.lens().(type) {
	case *textLens:
		lens.look(s.Flag("editor.wrap", true), s.Flag("editor.line_numbers", true))
	case *previewLens:
		lens.look(markdown.ReadingStyle(s, false))
	}
}

func (p *Page) do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.FileRead:
		return p.fileRead(in, s == nil || s.Flag("editor.structure_first", true))
	case page.FileWritten:
		return p.fileWritten(in)
	}
	f := p.cur
	if f == nil {
		return nil
	}
	switch in := in.(type) {
	case page.Settle:
		if s != nil {
			p.look(s)
		}
		f.lens().size(in.W, max(1, in.H-chrome), in.Scrolloff, page.ScrollsPastEnd(s))
	case page.Command:
		return p.command(in)
	case page.Press:
		return p.heard(f.editor().Press(modal.Key{Name: in.Name, Rune: in.Rune}))
	case page.Insert:
		if f.inText() {
			return p.heard(f.editor().Type(strings.ReplaceAll(in.Text, "\r", "")))
		}
	case page.ReplaceText:
		if f.inText() {
			return p.heard(f.editor().Replace(in.Back, strings.ReplaceAll(in.Text, "\r", "")))
		}
	case page.Type:
		return p.heard(f.editor().Press(modal.Key{Name: string(in.Rune), Rune: in.Rune}))
	case page.Edit:
		return p.heard(f.editor().Readline(in.Op))
	case page.Search:
		p.search.Do(in)
		if in.Op != searchbox.OpModeChanged {
			p.searchText()
		}
	case page.Select:
		f.lens().choose(in.Index)
	case page.Column:
		f.lens().column(in.Step)
	case page.Click:
		f.lens().click(in)
	case page.Wheel:
		f.lens().wheel(in.Delta)
	}
	return nil
}

// searchText looks for the text while it is typed. The tree, the table and the outline show
// only what matches; the text goes there.
func (p *Page) searchText() {
	ed, text := p.cur.editor(), p.search.Text()
	if !p.cur.inText() {
		return
	}
	ed.Search(text)
	if text != "" {
		ed.SearchFrom(ed.Cursor())
	}
}

// heard does what the text editor asks for.
func (p *Page) heard(out modal.Outcome) []page.Effect {
	f := p.cur
	var effects []page.Effect
	for _, e := range out.Events {
		switch e.Kind {
		case modal.Yanked:
			effects = append(effects, page.Copy{Text: e.Text, What: counted(e.Text)})
		case modal.Message:
			effects = append(effects, page.Status{Text: e.Text, IsErr: e.Failed})
		case modal.Write:
			if e.Text != "" {
				return append(effects, problem("The editor saves a file under its own name")...)
			}
			f.stay()
			effects = append(effects, f.save(consent{broken: e.Force, overwrite: e.Force})...)
		case modal.Quit:
			if waits(effects) { // it leaves once the file is saved
				f.leavesSaved()
				continue
			}
			effects = append(effects, page.Back{})
		case modal.Reload:
			effects = append(effects, p.reload(e.Force)...)
		case modal.Unknown:
			effects = append(effects, problem("Mabuchii's editor has no command "+e.Text)...)
		}
	}
	if len(out.Unused) == 1 && out.Unused[0].Name == ":" && p.vim {
		return append(effects, page.Prompt{Title: "Vim command", Hint: "12 · %s/old/new/g · 3,8d · w · wq · e!", Arg: "command_line"})
	}
	effects = append(effects, page.Mode{Insert: f.typing()})
	if len(out.Unused) > 0 {
		pass := page.Pass{}
		for _, k := range out.Unused {
			pass.Keys = append(pass.Keys, page.Press{Name: k.Name, Rune: k.Rune})
		}
		effects = append(effects, pass)
	}
	return effects
}

func counted(text string) string {
	switch n := strings.Count(text, "\n"); {
	case n > 1:
		return fmt.Sprintf("%d lines", n)
	case n == 1:
		return "1 line"
	}
	return fmt.Sprintf("%d characters", utf8.RuneCountInString(text))
}

func (p *Page) command(c page.Command) []page.Effect {
	f := p.cur
	switch c.Name {
	case "save":
		f.stay()
		return f.save(consent{})
	case "which_one":
		switch c.Arg {
		case "broken":
			return f.save(consent{broken: true})
		case "mine":
			return f.save(consent{broken: true, overwrite: true})
		case "disk":
			return p.reload(true)
		}
		f.stay()
		return nil
	case "next_view":
		return p.turn(f.next(1))
	case "prev_view":
		return p.turn(f.next(-1))
	case "next_file":
		if len(p.files) < 2 {
			return status("This is the only open file")
		}
		p.cur = p.files[(slices.Index(p.files, f)+1)%len(p.files)]
		return p.turn(status("%s", p.cur.at()))
	case "undo":
		if !f.editor().Undo() {
			return status("Nothing to undo")
		}
		if f.lens().view() == viewOutline {
			f.parse()
			f.lens().open(f.editor().Offset(f.editor().Cursor()))
		}
		return nil
	case "redo":
		if !f.editor().Redo() {
			return status("Nothing to redo")
		}
		if f.lens().view() == viewOutline {
			f.parse()
			f.lens().open(f.editor().Offset(f.editor().Cursor()))
		}
		return nil
	case "command_line":
		return p.heard(f.editor().Execute(c.Arg))
	case "normal":
		return p.heard(f.editor().Press(modal.Key{Name: "esc"}))
	case "newline":
		return p.heard(f.editor().Readline("newline"))
	case "indent_here":
		return p.heard(f.editor().Readline("tab"))
	case "toggle_box":
		splices := structdoc.ToggleBox(f.text(), f.editor().Cursor().Line)
		if splices == nil {
			return status("This line has no box, as in - [ ] milk")
		}
		f.change(splices)
		return nil
	}
	if name, ok := strings.CutPrefix(c.Name, answerPrefix); ok {
		return f.lens().answer(name, c.Arg)
	}
	was := f.lens()
	out := f.lens().command(c)
	if f.lens() != was {
		return p.turn(out)
	}
	return out
}

// turn is after the view or the file has changed: the search belonged to the one before.
func (p *Page) turn(out []page.Effect) []page.Effect {
	p.search.Do(page.Search{Op: "clear"})
	p.cur.editor().Search("")
	return append(out, page.Mode{Insert: p.cur.typing()})
}

// fileRead shows a file that was read from the disk.
func (p *Page) fileRead(in page.FileRead, structureFirst bool) []page.Effect {
	if in.Err != nil {
		return problem(in.Err.Error())
	}
	if i := slices.IndexFunc(p.files, func(f *file) bool { return f.at() == in.Path }); i >= 0 {
		p.cur = p.files[i]
		return p.turn(p.cur.readAgain(in))
	}
	f := openFile(in)
	p.files, p.cur = append(p.files, f), f
	var out []page.Effect
	if structureFirst && strings.TrimSpace(f.text()) != "" {
		out = f.show(f.views()[0])
	}
	switch {
	case f.dirty():
		out = append(out, status("What you did not save in %s is back. Undo takes it away", f.name())...)
	case in.Stamp == "":
		out = append(out, status("%s is new. It is made when you save", f.name())...)
	}
	return p.turn(out)
}

func (p *Page) fileWritten(in page.FileWritten) []page.Effect {
	i := slices.IndexFunc(p.files, func(f *file) bool { return f.at() == in.Path })
	switch {
	case i < 0:
		return nil
	case in.Changed:
		return []page.Effect{page.Pick{
			Title: p.files[i].name() + " was changed on the disk since you opened it", Hint: "Nothing is saved yet", Arg: "which_one",
			Choices: []page.Choice{
				{ID: "keep", Label: "Go on editing", Detail: "Save nothing now", Color: "cyan"},
				{ID: "mine", Label: "Save my text over it", Detail: "What is on the disk now is lost", Color: "orange"},
				{ID: "disk", Label: "Load the one from the disk", Detail: "My changes are lost", Color: "orange"},
			},
		}}
	case in.Err != nil:
		p.files[i].stay()
		return problem("Not saved: " + in.Err.Error())
	}
	f := p.files[i]
	out := f.wasSaved(in.Stamp)
	if f.leaving() && f == p.cur {
		out = append(out, page.Back{})
	}
	f.stay()
	return out
}

// reload takes the text from the disk again.
func (p *Page) reload(force bool) []page.Effect {
	f := p.cur
	if f.dirty() && !force {
		return problem(f.name() + " has changes that are not saved. e! drops them")
	}
	p.files = slices.DeleteFunc(p.files, func(o *file) bool { return o == f })
	return []page.Effect{page.KeepDraft{Path: f.at(), Forget: true}, page.ReadFile{Path: f.at()}}
}

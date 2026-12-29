// Package questions is the Questions page: batches of questions on the left, and a sheet
// on the right where a batch is answered inline and submitted together.
package questions

import (
	_ "embed"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/presenter"
)

//go:embed view.json
var viewRaw []byte

const answerAction = "question.answer_batch"

// Page holds the state. The sheet's rows are the group's questions, then a submit row.
type Page struct {
	host        *declarative.Host
	groupsData  []group
	items       list.List
	lastW       int
	lastH       int
	groupsFocus bool
	filter      string // open, all, answered, off_screen
	drafts      map[string]string
	editing     bool
	editID      string
	editor      *textedit.Buffer
	submitted   []string // question IDs in the running submit

	// Scrolling inside a card that is taller than the sheet; see scroll.go.
	sheetW, space int    // the sheet's width, and its lines for cards, at the last Settle
	scrollID      string // the question that scroll belongs to
	scroll        int    // its lines above the sheet
	picked        string // the question whose choices the next Settle must show
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New:  func() page.Page { return newPage() },
		Keys: keys(),
	}
}

func newPage() *Page {
	p := &Page{filter: "open", drafts: map[string]string{}, editor: textedit.New("")}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 30, MinH: 10, Chrome: 6, Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"group_hit":     p.paintGroupHit,
			"groups_scroll": p.paintGroupsScroll,
			"cards":         p.paintCards,
		},
	})
	return p
}

// keys lists the page's own keys. They are not catalog bindings because several are only
// valid for one question's state, and the catalog's rows also show in the help and the
// bottom bar.
func keys() []page.Key {
	rows := []page.Key{
		{Name: "f", Mode: "normal", Intent: page.Command{Name: "filter"}},
		{Name: "B", Mode: "normal", When: "batched", Intent: page.Command{Name: "open_batch"}},
		{Name: "S", Mode: "normal", Intent: page.Command{Name: "submit"}},
		{Name: "ctrl+s", Mode: "normal", Intent: page.Command{Name: "submit"}},
		{Name: "tab", Mode: "normal", Intent: page.Command{Name: "next"}},
		{Name: "backtab", Mode: "normal", When: "focus!=groups", Intent: page.Command{Name: "previous"}},
		{Name: "enter", Mode: "normal", When: "focus==groups", Intent: page.Command{Name: "sheet"}},
		{Name: "l", Mode: "normal", When: "focus==groups", Intent: page.Command{Name: "sheet"}},
		{Name: "right", Mode: "normal", When: "focus==groups", Intent: page.Command{Name: "sheet"}},
		{Name: "enter", Mode: "normal", When: "focus==submit", Intent: page.Command{Name: "submit"}},
		{Name: "space", Mode: "normal", When: "focus==submit", Intent: page.Command{Name: "submit"}},
		{Name: "enter", Mode: "normal", When: "focus==question", Intent: page.Command{Name: "edit"}},
		{Name: "i", Mode: "normal", When: "focus==question", Intent: page.Command{Name: "edit"}},
		{Name: "a", Mode: "normal", When: "focus==question", Intent: page.Command{Name: "edit"}},
		{Name: "A", Mode: "normal", When: "focus==question", Intent: page.Command{Name: "edit"}},
		{Name: "space", Mode: "normal", When: "focus==question && !choice1", Intent: page.Command{Name: "edit"}},
		{Name: "space", Mode: "normal", When: "focus==question && choice1", Intent: page.Column{Step: 1}},
		{Name: "c", Mode: "normal", When: "focus==question && drafted", Intent: page.Command{Name: "clear"}},

		{Name: "esc", Mode: "insert", Intent: page.Command{Name: "leave"}},
		{Name: "enter", Mode: "insert", When: "!pasting", Intent: page.Command{Name: "save"}},
		{Name: "enter", Mode: "insert", When: "pasting", Intent: page.Command{Name: "newline"}},
		{Name: "tab", Mode: "insert", Intent: page.Command{Name: "next"}},
		{Name: "backtab", Mode: "insert", Intent: page.Command{Name: "previous"}},
		{Name: "ctrl+s", Mode: "insert", Intent: page.Command{Name: "submit"}},
	}
	for n := 1; n <= 9; n++ {
		d := strconv.Itoa(n)
		rows = append(rows, page.Key{Name: d, Mode: "normal", When: "!counting && choice" + d, Intent: page.Command{Name: "choose", N: n}})
	}
	return append(rows, scrollKeys()...)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	hf := p.host.Facts(s)
	groups := p.groupsData
	f := page.Facts{ModeFor: "*", Editing: p.editing, Caret: p.editor.Cursor(), TextLen: p.editor.Len(), EditText: p.editor.String(), Extra: map[string]string{}}
	grp, ok := p.active(groups)
	at := p.items.At(len(grp.questions) + 1)
	if ok {
		f.Focused, f.HasFocused = grp.questions[min(at, len(grp.questions)-1)], true
		if grp.batchID != "" {
			f.Extra["batched"] = "true"
			f.Extra["batchId"] = grp.batchID
		}
		vt, vb := p.items.ViewRange(len(grp.questions) + 1)
		f.Cursor = page.Cursor{
			At: at, Size: len(grp.questions) + 1, Chrome: 6, RowHeight: 5,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
	}
	switch {
	case p.groupsFocus:
		f.Cursor = page.Cursor{
			At: hf.Cursor.At, Size: len(groups), Chrome: 6, RowHeight: 1,
			ViewTop: hf.Cursor.ViewTop, ViewBottom: hf.Cursor.ViewBottom, HasViewport: true,
		}
		f.Extra["focus"] = "groups"
	case ok && at == len(grp.questions):
		f.Extra["focus"] = "submit"
	case ok:
		f.Extra["focus"] = "question"
		for i := range choices(f.Focused) {
			f.Extra["choice"+strconv.Itoa(i+1)] = "true"
		}
		if draft, has := p.drafts[f.Focused.ID]; has {
			f.Extra["drafted"] = "true"
			f.SetAcross(slices.Index(choices(f.Focused), draft))
		}
	}
	if ok && !p.groupsFocus {
		p.scrollFacts(f.Extra, grp, at)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s), true
	case page.Select:
		if p.groupsFocus {
			p.selectGroup(in.Index, s)
			p.items.Reset()
		} else if grp, ok := p.active(p.groupsData); ok {
			p.items.Select(in.Index, len(grp.questions)+1)
			p.scroll = 0
		}
		if p.lastW > 0 && p.lastH > 0 {
			p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
		}
	case page.Column:
		return p.column(in.Step, s), true
	case page.Window:
		if !in.Vertical && (in.Step < 0) != p.groupsFocus {
			return p.focusGroups(in.Step < 0), true
		}
	case page.Click:
		return p.click(in, s), true
	case page.Wheel:
		p.wheel(in, s)
	case page.Show:
		p.show(in.Record, s)
	case page.Reveal:
		p.show(in.Record, s)
	case page.Type:
		p.editor.TypeRune(in.Rune)
	case page.Edit:
		p.editor.ApplyReadline(in.Op)
	case page.ReplaceText:
		p.editor.ReplaceBeforeCaret(in.Back, in.Text)
	case page.Settle:
		p.settle(in, s)
		return nil, false
	case page.Finished:
		p.finish(in)
	}
	return nil, true
}

func (p *Page) selectGroup(idx int, s page.Snapshot) {
	p.host.Refresh(s)
	if len(p.groupsData) == 0 {
		return
	}
	idx = max(0, min(idx, len(p.groupsData)-1))
	p.host.Focus(p.groupsData[idx].id)
}

func (p *Page) groupAt(n int) int {
	if n == 0 {
		return 0
	}
	if i, ok := p.host.Current(); ok && i < n {
		return i
	}
	return 0
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	var out []page.Effect
	if p.editing {
		out = p.saveDraft()
	}
	switch in.Kind {
	case "region":
		switch in.ID {
		case "groups":
			p.groupsFocus = true
		case "sheet":
			p.groupsFocus = false
		}
	case "group":
		groups := p.groupsData
		p.groupsFocus = true
		if len(groups) > 0 {
			prev := p.groupAt(len(groups))
			p.selectGroup(in.Index, s)
			if p.groupAt(len(groups)) != prev {
				p.items.Reset()
			}
			p.scroll = 0
			p.scrollID = ""
		}
	case "item":
		p.groupsFocus = false
		if grp, ok := p.active(p.groupsData); ok {
			p.items.Select(in.Index, len(grp.questions)+1)
			p.scroll = 0
			p.scrollID = ""
		}
	}
	if p.lastW > 0 && p.lastH > 0 {
		p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
	}
	return out
}

func (p *Page) wheel(in page.Wheel, s page.Snapshot) {
	if in.Delta == 0 {
		return
	}
	step := 1
	if in.Delta < 0 {
		step = -1
	}
	groups := p.groupsData
	if len(groups) == 0 {
		return
	}
	overGroups := in.Kind == "group" || (in.Kind == "region" && in.ID == "groups")
	overSheet := in.Kind == "item" || (in.Kind == "region" && in.ID == "sheet")
	if overGroups || (!overSheet && p.groupsFocus) {
		p.groupsFocus = true
		prev := p.groupAt(len(groups))
		p.selectGroup(prev+step, s)
		if p.groupAt(len(groups)) != prev {
			p.items.Reset()
			p.scroll = 0
			p.scrollID = ""
		}
	} else {
		p.groupsFocus = false
		if grp, ok := p.active(groups); ok {
			total := len(grp.questions) + 1
			at := p.items.At(total)
			if step > 0 {
				if p.offset(grp, at) < p.hidden(grp, at) {
					p.scrollCard(1, s)
				} else {
					p.items.Move(1, total)
					p.scroll = 0
					p.scrollID = ""
				}
			} else {
				if p.offset(grp, at) > 0 || (at > 0 && p.hidden(grp, at-1) > 0) {
					p.scrollCard(-1, s)
				} else {
					p.items.Move(-1, total)
					p.scroll = 0
					p.scrollID = ""
				}
			}
		}
	}
	if p.lastW > 0 && p.lastH > 0 {
		p.settle(page.Settle{W: p.lastW, H: p.lastH}, s)
	}
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "filter":
		p.filter = map[string]string{"open": "all", "all": "answered", "answered": filterOffScreen}[p.filter]
		if p.filter == "" {
			p.filter = "open"
		}
		p.host.Reset()
		p.items.Reset()
		return status("Questions filter -> " + filterLabel(p.filter))
	case "scroll":
		p.scrollCard(c.N, s)
		return nil
	case "sheet":
		p.groupsFocus = false
	case "newline":
		p.editor.InsertText("\n")
	case "leave":
		return append(p.saveDraft(), status("Draft saved · j/k move · S or ctrl+s submit all")...)
	case "save":
		return append(p.saveDraft(), status("Draft saved · Tab next Q · S or ctrl+s submit all")...)
	case "next", "previous":
		if !p.editing && p.groupsFocus {
			p.groupsFocus = false
			return nil
		}
		return p.advance(map[string]int{"next": 1, "previous": -1}[c.Name], s)
	case "open_batch":
		return p.openBatchForm(s)
	case "submit":
		return append(p.saveDraft(), p.submit(s)...)
	}

	q, ok := p.focused(s)
	if !ok {
		return nil
	}
	switch c.Name {
	case "edit":
		return p.edit(q)
	case "choose":
		if opts := choices(q); c.N >= 1 && c.N <= len(opts) {
			return p.choose(q, opts[c.N-1])
		}
	case "clear":
		delete(p.drafts, q.ID)
		return status("Cleared draft on " + render.Truncate(q.Title(), 32))
	}
	return nil
}

// active is the group under the cursor. A group always has a question.
func (p *Page) active(groups []group) (group, bool) {
	if len(groups) == 0 {
		return group{}, false
	}
	return groups[p.groupAt(len(groups))], true
}

// focused is the question under the cursor, but not on the submit row.
func (p *Page) focused(s page.Snapshot) (domain.Record, bool) {
	grp, ok := p.active(groupQuestions(p.filter, s))
	at := p.items.At(len(grp.questions) + 1)
	if !ok || at == len(grp.questions) {
		return domain.Record{}, false
	}
	return grp.questions[at], true
}

func (p *Page) focusGroups(on bool) []page.Effect {
	p.groupsFocus = on
	if on {
		return status("Focus -> Question Groups")
	}
	return status("Focus -> Question Group Sheet")
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	p.groupsFocus = false
	if p.selectRecord(rec.ID, groupQuestions(p.filter, s), s) {
		return
	}
	if want := showAllOf(rec); p.filter != want {
		p.filter = want
		p.selectRecord(rec.ID, groupQuestions(p.filter, s), s)
	}
}

func (p *Page) selectRecord(id string, groups []group, s page.Snapshot) bool {
	for gi, grp := range groups {
		for qi, q := range grp.questions {
			if q.ID == id {
				p.selectGroup(gi, s)
				p.items.Reset()
				p.items.Select(qi, len(grp.questions))
				return true
			}
		}
	}
	return false
}

func (p *Page) edit(q domain.Record) []page.Effect {
	initial := p.drafts[q.ID]
	if initial == "" {
		initial = q.StringProp("answer")
	}
	p.editing, p.editID = true, q.ID
	p.editor.Set(initial)
	return append([]page.Effect{page.Mode{Insert: true}}, status("Answering "+render.Truncate(q.Title(), 40)+" · Tab next Q · ctrl+s submit all")...)
}

// saveDraft ends inline editing and keeps the text. Blank text removes the draft.
func (p *Page) saveDraft() []page.Effect {
	if !p.editing {
		return nil
	}
	if val := p.editor.String(); strings.TrimSpace(val) == "" {
		delete(p.drafts, p.editID)
	} else {
		p.drafts[p.editID] = val
	}
	p.editing, p.editID = false, ""
	return []page.Effect{page.Mode{}}
}

// advance moves to another row. While editing, it saves and goes on to edit the next
// question, unless that one has choices to pick from.
func (p *Page) advance(delta int, s page.Snapshot) []page.Effect {
	wasEditing := p.editing
	out := p.saveDraft()
	grp, ok := p.active(groupQuestions(p.filter, s))
	if !ok {
		return out
	}
	p.items.Move(delta, len(grp.questions)+1)
	if q, ok := p.focused(s); ok && wasEditing && len(choices(q)) == 0 {
		out = append(out, p.edit(q)...)
	}
	return out
}

func (p *Page) choose(q domain.Record, choice string) []page.Effect {
	p.drafts[q.ID] = choice
	p.picked = q.ID
	return status(fmt.Sprintf("Drafted %q · Tab next Q · S or ctrl+s submit all", render.Truncate(choice, 36)))
}

// column cycles a question's choices, or else moves between the groups and the sheet.
func (p *Page) column(step int, s page.Snapshot) []page.Effect {
	if p.groupsFocus {
		if step > 0 {
			return p.focusGroups(false)
		}
		return nil
	}
	if q, ok := p.focused(s); ok {
		if opts := choices(q); len(opts) > 0 {
			cur := p.drafts[q.ID]
			if cur == "" {
				cur = q.StringProp("answer")
			}
			next := 0
			if step < 0 {
				next = len(opts) - 1
			}
			for i, c := range opts {
				if c == cur {
					next = ((i+step)%len(opts) + len(opts)) % len(opts)
					break
				}
			}
			return p.choose(q, opts[next])
		}
	}
	if step < 0 {
		return p.focusGroups(true)
	}
	return nil
}

func (p *Page) submit(s page.Snapshot) []page.Effect {
	grp, ok := p.active(groupQuestions(p.filter, s))
	if !ok {
		return []page.Effect{page.Status{Text: "No question group selected", IsErr: true}}
	}
	var answers []any
	p.submitted = nil
	for _, q := range grp.questions {
		if ans := strings.TrimSpace(p.drafts[q.ID]); ans != "" {
			answers = append(answers, map[string]any{"id": q.ID, "answer": ans})
			p.submitted = append(p.submitted, q.ID)
		}
	}
	if len(answers) == 0 {
		return []page.Effect{page.Status{Text: "No drafted answers in this group yet — press i/enter or 1-9 to answer", IsErr: true}}
	}
	if grp.batchID != "" {
		return []page.Effect{page.Run{
			Action: submitBatchAction,
			Args: map[string]any{
				"batchId": grp.batchID,
				"answers": answers,
			},
		}}
	}
	return []page.Effect{page.Run{Action: answerAction, Args: map[string]any{"answers": answers}}}
}

// finish drops the submitted drafts. A failed submit keeps them for another try.
func (p *Page) finish(f page.Finished) {
	if f.Action != answerAction && f.Action != submitBatchAction {
		return
	}
	if f.Err == nil {
		for _, id := range p.submitted {
			delete(p.drafts, id)
		}
		p.items.Reset()
	}
	p.submitted = nil
}

func (p *Page) draftCount(grp group) int {
	n := 0
	for _, q := range grp.questions {
		if strings.TrimSpace(p.drafts[q.ID]) != "" {
			n++
		}
	}
	return n
}

func choices(q domain.Record) []string { return domain.Strings(q.Props["choices"]) }

func status(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }

// showAllOf is the filter that has rec whatever its status is.
func showAllOf(rec domain.Record) string {
	if Classify(rec) == KindOffScreen {
		return filterOffScreen
	}
	return "all"
}

func filterLabel(filter string) string {
	if filter == filterOffScreen {
		return "read off the screen"
	}
	return filter
}

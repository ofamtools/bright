// Package palette is the overlay of the set: a command palette read from the
// key list, and three dialogs whose friction matches what they can destroy.
package palette

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/keys"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

// The dialogs. Only one is open at a time: opening one replaces the other.
const (
	none = iota
	commands
	archiveAsk
	deleteAsk
	renameAsk
)

const (
	sortListed = iota
	sortTitle
	sortAge
	sortCount
)

// doc is a row of the list. The id stays when the title changes, and two docs
// may have the same title.
type doc struct {
	id  int
	rec sample.Doc
}

// placed is an archived doc and the row it came from.
type placed struct {
	at  int
	doc doc
}

type view struct {
	docs   []doc
	cur    kit.Cursor
	sort   int
	dialog int
	query  kit.Input
	pick   kit.Cursor
	entry  kit.Input
	wrong  string
	undo   []placed
	toast  kit.Toast
	board  *keys.Board
}

// New returns the overlay with fresh state.
func New() proto.Component {
	return kit.New(proto.KindOverlay, "Command palette",
		"Press : and type: every command of the list is there with its key. D shows the heaviest dialog.",
		44, 12, newView())
}

func newView() *view {
	v := &view{query: kit.NewInput(""), entry: kit.NewInput("")}
	for i, d := range sample.Docs() {
		v.docs = append(v.docs, doc{i, d})
	}
	root := func() bool { return v.dialog == none }
	v.board = keys.New(v.dialogKeys(), keys.Move("Move", "move", root, v.move), v.docKeys(root))
	v.board.HelpWhen(root)
	return v
}

func (v *view) docKeys(root func() bool) []keys.Bind {
	rows := func() bool { return root() && len(v.docs) > 0 }
	return []keys.Bind{
		{Keys: ":/ctrl+p", Hint: ":", Label: "commands", Desc: "Command palette", Group: "Palette", When: root, Do: func() { v.open(commands, "") }},
		{Keys: "e", Label: "rename", Desc: "Rename", Group: "Doc", When: rows, Do: func() { v.open(renameAsk, v.doc().rec.Title) }},
		{Keys: "a", Label: "archive", Desc: "Archive (asks first)", Group: "Doc", When: rows, Do: func() { v.open(archiveAsk, "") }},
		{Keys: "D", Label: "delete", Desc: "Delete for good (asks for the name)", Group: "Doc", When: rows, Do: func() { v.open(deleteAsk, "") }},
		{Keys: "u", Label: "undo", Desc: "Undo the last archive", Group: "Doc", When: func() bool { return root() && len(v.undo) > 0 }, Do: v.restore},
		{Keys: "s", Label: "sort", Desc: "Sort: as listed, title, age", Group: "List", When: rows, Do: v.resort},
	}
}

func (v *view) dialogKeys() []keys.Bind {
	in := func(d int) func() bool { return func() bool { return v.dialog == d } }
	typed := func() bool { return v.dialog == deleteAsk || v.dialog == renameAsk }
	shut := func() { v.dialog = none }
	return []keys.Bind{
		{Keys: "type", Label: "find", Group: "Palette", When: in(commands), Text: func(k keymap.Key) { v.query.Key(k); v.pick.Set(0) }},
		{Keys: "enter", Label: "run", Desc: "Run the command", Group: "Palette", When: func() bool { return v.dialog == commands && len(v.found()) > 0 }, Do: v.run},
		{Keys: "esc", Label: "close", Desc: "Close the palette", Group: "Palette", When: in(commands), Do: shut},
		{Keys: "down/ctrl+n", Hint: "up/down", Label: "move", Desc: "Next command", Group: "Palette", When: in(commands), Do: func() { v.step(1) }},
		{Keys: "up/ctrl+p", Desc: "Previous command", Group: "Palette", Quiet: true, When: in(commands), Do: func() { v.step(-1) }},

		{Keys: "y", Label: "archive", Desc: "Archive it", Group: "Dialog", When: in(archiveAsk), Do: v.archive},
		{Keys: "n/enter/esc", Label: "keep", Desc: "Keep it", Group: "Dialog", When: in(archiveAsk), Do: shut},

		{Keys: "type", Label: "its name", Group: "Dialog", When: in(deleteAsk), Text: v.typeEntry},
		{Keys: "enter", Label: "delete", Desc: "Delete for good", Group: "Dialog", When: in(deleteAsk), Do: v.remove},
		{Keys: "type", Label: "title", Group: "Dialog", When: in(renameAsk), Text: v.typeEntry},
		{Keys: "enter", Label: "save", Desc: "Save the new title", Group: "Dialog", When: in(renameAsk), Do: v.rename},
		{Keys: "esc", Label: "cancel", Group: "Dialog", When: typed, Do: shut},
	}
}

func (v *view) Hints() []proto.Hint      { return v.board.Hints() }
func (v *view) Handle(k keymap.Key) bool { return v.board.Handle(k) }
func (v *view) Tick(now time.Time) bool  { return v.toast.Tick(now) }

func (v *view) open(dialog int, text string) {
	v.dialog, v.wrong = dialog, ""
	v.query.Clear()
	v.entry.Set(text)
	v.pick.Set(0)
}

// ordered returns the docs in the chosen sort.
func (v *view) ordered() []doc {
	out := slices.Clone(v.docs)
	switch v.sort {
	case sortTitle:
		slices.SortStableFunc(out, func(a, b doc) int { return strings.Compare(a.rec.Title, b.rec.Title) })
	case sortAge:
		slices.SortStableFunc(out, func(a, b doc) int { return a.rec.Mins - b.rec.Mins })
	}
	return out
}

func (v *view) doc() doc {
	docs := v.ordered()
	return docs[v.cur.At(len(docs))]
}

// index is the place of the selected doc in the unsorted list.
func (v *view) index() int {
	id := v.doc().id
	return slices.IndexFunc(v.docs, func(d doc) bool { return d.id == id })
}

// choose puts the selection on the doc with this id, wherever the sort has it.
func (v *view) choose(id int) {
	v.cur.Set(slices.IndexFunc(v.ordered(), func(d doc) bool { return d.id == id }))
}

func (v *view) move(d int) {
	v.cur.Set(kit.Clamp(v.cur.At(len(v.docs))+d, 0, len(v.docs)-1))
}

func (v *view) resort() {
	id := v.doc().id
	v.sort = (v.sort + 1) % sortCount
	v.choose(id)
	v.toast.OK("sorted " + [sortCount]string{"as listed", "by title", "by age, newest first"}[v.sort])
}

// all is the commands that work on the list behind the palette. They are the
// list's own key bindings, so each one shows its key.
func (v *view) all() []keys.Bind {
	was := v.dialog
	v.dialog = none
	defer func() { v.dialog = was }()
	return v.board.Working("Doc", "List")
}

// found is the commands that match the query.
func (v *view) found() []keys.Bind {
	var out []keys.Bind
	for _, b := range v.all() {
		if _, _, ok := sheet.Match(v.query.Text(), keys.Name(b)); ok {
			out = append(out, b)
		}
	}
	return out
}

func (v *view) step(d int) {
	n := len(v.found())
	v.pick.Set(kit.Clamp(v.pick.At(n)+d, 0, n-1))
}

func (v *view) run() {
	cmds := v.found()
	cmd := cmds[v.pick.At(len(cmds))]
	v.dialog = none
	cmd.Do()
}

// slug is the short name to type before a doc is deleted for good. It is never
// empty: enter alone must not delete.
func slug(d sample.Doc) string {
	word, _, _ := strings.Cut(strings.ToLower(d.Title), " ")
	if name := strings.Trim(word, ":"); name != "" {
		return name
	}
	return word
}

const noTitle = "a doc needs a title"

func notNamed(d sample.Doc) string {
	return "that is not \"" + slug(d) + "\"; nothing was deleted"
}

// typeEntry types into the dialog's field. An error that is shown goes away
// with the next key; it comes back only on enter.
func (v *view) typeEntry(k keymap.Key) {
	v.entry.Key(k)
	v.wrong = ""
}

func (v *view) archive() {
	i := v.index()
	d := v.docs[i]
	v.undo = append(v.undo, placed{i, d})
	v.docs = slices.Delete(v.docs, i, i+1)
	v.dialog = none
	v.toast.OK("archived \"" + d.rec.Title + "\"; u brings it back")
}

func (v *view) restore() {
	last := v.undo[len(v.undo)-1]
	v.undo = v.undo[:len(v.undo)-1]
	v.docs = slices.Insert(v.docs, min(last.at, len(v.docs)), last.doc)
	v.choose(last.doc.id)
	v.toast.OK("restored \"" + last.doc.rec.Title + "\"")
}

func (v *view) remove() {
	i := v.index()
	d := v.docs[i]
	if v.entry.Text() != slug(d.rec) {
		v.wrong = notNamed(d.rec)
		return
	}
	v.docs = slices.Delete(v.docs, i, i+1)
	v.dialog = none
	v.toast.Warn("deleted \"" + d.rec.Title + "\" for good")
}

func (v *view) rename() {
	title := strings.TrimSpace(v.entry.Text())
	if title == "" {
		v.wrong = noTitle
		return
	}
	i := v.index()
	v.docs[i].rec.Title = title
	v.choose(v.docs[i].id)
	v.dialog = none
	v.toast.OK("renamed to \"" + title + "\"")
}

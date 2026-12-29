package editor

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/o-edit/structdoc"
)

// treeLens shows JSON as a tree, one value on each row.
type treeLens struct {
	file    *file
	rows    list.List
	closed  map[string]bool // by path
	shown   []*structdoc.Node
	depth   map[*structdoc.Node]int
	clipKey string // the entry that was copied or taken out
	clipRaw string
	goal    string // the path that the cursor goes to when the rows are known

	// what the rows were made from, so that they are not made again for each picture
	made   *structdoc.JSON
	search string
	folds  int
	folded int

	// what the open question is about
	askPath  string
	askIndex int
	askKey   string
}

func newTreeLens(f *file) *treeLens { return &treeLens{file: f, closed: map[string]bool{}} }

func (t *treeLens) view() view { return viewTree }

func (t *treeLens) json() *structdoc.JSON { return t.file.jsonNow() }

func (t *treeLens) open(at int) string {
	if t.json() == nil {
		return "There is nothing yet that could be a tree"
	}
	t.goTo(t.json().At(at).Path())
	return ""
}

func (t *treeLens) place() int {
	if n := t.node(); n != nil {
		return n.Span().Start
	}
	return 0
}

// settle finds the rows of the tree: all values that are not in a closed one, or with a search
// those that match and what they are in.
func (t *treeLens) settle(matcher domain.FilterMatcher) {
	key := matcher.Spec().ID + "\x00" + matcher.Query()
	if t.json() != t.made || key != t.search || t.folds != t.folded {
		t.made, t.search, t.folded = t.json(), key, t.folds
		t.list(matcher)
	}
	if t.goal == "" || t.json() == nil {
		return
	}
	found, _ := t.json().Query(t.goal)
	t.goal = ""
	if len(found) > 0 {
		if i := slices.Index(t.shown, found[0]); i >= 0 {
			t.choose(i)
		}
	}
}

func (t *treeLens) list(matcher domain.FilterMatcher) {
	t.shown, t.depth = nil, map[*structdoc.Node]int{}
	if t.json() == nil {
		return
	}
	hits := map[*structdoc.Node]bool{}
	active := !matcher.IsEmpty()
	if active {
		t.markHits(t.json().Root(), matcher, hits)
	}
	var walk func(n *structdoc.Node, depth int)
	walk = func(n *structdoc.Node, depth int) {
		if active && !hits[n] {
			return
		}
		t.shown = append(t.shown, n)
		t.depth[n] = depth
		if active || !t.isClosed(n) {
			for _, c := range n.Children() {
				walk(c, depth+1)
			}
		}
	}
	walk(t.json().Root(), 0)
}

func (t *treeLens) isClosed(n *structdoc.Node) bool {
	return len(t.closed) > 0 && n.Holds() && t.closed[n.Path()]
}

func (t *treeLens) size(_, h, scrolloff int, pastEnd bool) {
	t.rows.SetScrollPastEnd(pastEnd)
	t.rows.SettleWithScrolloff(len(t.shown), h, scrolloff)
}
func (t *treeLens) choose(row int) { t.rows.Select(row, len(t.shown)) }
func (t *treeLens) wheel(delta int) {
	t.rows.ScrollPast(delta, len(t.shown))
	t.choose(t.rows.At(len(t.shown)) + delta)
}
func (t *treeLens) click(in page.Click) { t.choose(in.Index) }

func (t *treeLens) facts(out *page.Facts) {
	top, bottom := t.rows.ViewRange(len(t.shown))
	out.Cursor = cursorOf(t.rows.At(len(t.shown)), len(t.shown), top, bottom, chrome)
}

func (t *treeLens) markHits(n *structdoc.Node, matcher domain.FilterMatcher, hits map[*structdoc.Node]bool) bool {
	_, hit := matcher.MatchText(n.Key())
	if !hit && !n.Holds() {
		_, hit = matcher.MatchText(t.json().Value(n))
	}
	for _, c := range n.Children() {
		if t.markHits(c, matcher, hits) {
			hit = true
		}
	}
	hits[n] = hit
	return hit
}

func (t *treeLens) node() *structdoc.Node {
	if len(t.shown) == 0 {
		return nil
	}
	return t.shown[t.rows.At(len(t.shown))]
}

// goTo puts the cursor on the value at a path, and opens what it is in.
func (t *treeLens) goTo(path string) {
	if t.json() == nil {
		return
	}
	found, _ := t.json().Query(path)
	if len(found) == 0 {
		return
	}
	for up := found[0].Parent(); up != nil; up = up.Parent() {
		t.setClosed(up, false)
	}
	t.goal = found[0].Path()
}

func (t *treeLens) setClosed(n *structdoc.Node, closed bool) {
	if closed {
		t.closed[n.Path()] = true
	} else {
		delete(t.closed, n.Path())
	}
	t.folds++
}

// child is the path of the value with that index in n, once it is there.
func childPath(n *structdoc.Node, index int, key string) string {
	base := n.Path()
	if n.Kind() == structdoc.Object {
		return base + "[" + structdoc.Quote(key) + "]"
	}
	return fmt.Sprintf("%s[%d]", base, index)
}

func (t *treeLens) command(c page.Command) []page.Effect {
	n := t.node()
	if n == nil {
		return problem("There is nothing yet. Press tab for the text")
	}
	t.askPath = n.Path()
	parent, last := n.Parent(), n
	if c.N > 1 && parent != nil {
		all := parent.Children()
		last = all[min(n.Index()+c.N, len(all))-1]
	}
	switch c.Name {
	case "open":
		if n.Holds() {
			t.fold(n, !t.isClosed(n))
			return nil
		}
		return t.edit(n, false)
	case "fold":
		if !n.Holds() && parent != nil {
			n = parent
		}
		t.fold(n, !t.isClosed(n))
		t.goal = n.Path()
	case "fold_all":
		open := len(t.closed) == 0
		t.closed = map[string]bool{}
		if open {
			for _, top := range t.json().Root().Children() {
				if top.Holds() {
					t.closed[top.Path()] = true
				}
			}
			for n.Parent() != nil && n.Parent().Parent() != nil {
				n = n.Parent()
			}
		}
		t.folds++
		t.goal = n.Path()
	case "go_path":
		t.goTo(c.Arg)
	case "edit":
		return t.edit(n, false)
	case "edit_raw":
		return t.edit(n, true)
	case "rename":
		if !n.Keyed() {
			return problem("Only what is in an object has a key")
		}
		return ask(t.file, "rename", "Key of "+n.Path(), n.Key())
	case "add":
		if parent == nil {
			return t.add(n, len(n.Children()))
		}
		return t.add(parent, n.Index()+1)
	case "add_inside":
		if !n.Holds() {
			return problem("Only an object or an array can hold more values")
		}
		return t.add(n, len(n.Children()))
	case "remove":
		t.clipKey, t.clipRaw = n.Key(), t.json().Raw(n)
		path := n.Path()
		out := t.file.apply(t.json().Remove(n, last))
		return done(out, "Took out %s · p puts it back in, u undoes it", path)
	case "put":
		if t.clipRaw == "" {
			return problem("Nothing was copied or taken out")
		}
		if parent == nil || n.Holds() && !t.isClosed(n) && len(n.Children()) == 0 {
			return t.insert(n, len(n.Children()), t.clipKey, t.clipRaw)
		}
		return t.insert(parent, n.Index()+1, t.clipKey, t.clipRaw)
	case "duplicate":
		if parent == nil {
			return problem("The whole file can not be doubled")
		}
		return t.insert(parent, n.Index()+1, n.Key(), t.json().Raw(n))
	case "up", "down":
		if parent == nil {
			return nil
		}
		step := max(1, c.N)
		if c.Name == "up" {
			step = -step
		}
		splices, to := t.json().Move(n, step)
		path := childPath(parent, to, n.Key())
		t.file.change(splices)
		t.goTo(path)
	case "sort":
		if !n.Holds() && parent != nil {
			n = parent
		}
		path := n.Path()
		t.file.change(t.json().Sort(n, "", false))
		t.goTo(path)
		return status("Sorted %s · u undoes it", path)
	case "copy":
		t.clipKey, t.clipRaw = n.Key(), t.json().Raw(n)
		return []page.Effect{page.Copy{Text: t.json().Value(n), What: "the value of " + n.Path()}}
	case "copy_path":
		return []page.Effect{page.Copy{Text: n.Path(), What: "the path " + n.Path()}}
	case "find_path":
		return ask(t.file, "find_path", "Go to a path, such as orders[0].id, ..id or orders[state=open]", "")
	case "indent", "compact":
		path, indent := n.Path(), "  "
		if c.Name == "compact" {
			indent = ""
		}
		t.file.change(t.json().Reformat(indent))
		t.goTo(path)
		return status("Wrote the file %s · u undoes it", map[string]string{"indent": "with an indent", "compact": "without spaces"}[c.Name])
	}
	return nil
}

func (t *treeLens) fold(n *structdoc.Node, closed bool) {
	t.setClosed(n, closed && len(n.Children()) > 0)
}

// column goes into a value with l, and out of it with h.
func (t *treeLens) column(step int) {
	right := step > 0
	n := t.node()
	switch {
	case n == nil:
	case right && n.Holds() && t.isClosed(n):
		t.fold(n, false)
	case right && len(n.Children()) > 0:
		t.goal = n.Children()[0].Path()
	case !right && n.Holds() && len(n.Children()) > 0 && !t.isClosed(n) && n.Parent() != nil:
		t.fold(n, true)
	case !right && n.Parent() != nil:
		t.goal = n.Parent().Path()
	}
}

func (t *treeLens) insert(parent *structdoc.Node, index int, key, raw string) []page.Effect {
	if parent.Kind() == structdoc.Object {
		key = freeKey(parent, key)
	}
	path := childPath(parent, index, key)
	out := t.file.apply(t.json().Insert(parent, index, key, raw))
	t.goTo(path)
	return out
}

// freeKey is the key, or with a number behind it if the object has it already.
func freeKey(n *structdoc.Node, key string) string {
	if key == "" {
		key = "key"
	}
	free := key
	for i := 2; n.Child(free) != nil; i++ {
		free = fmt.Sprintf("%s_%d", key, i)
	}
	return free
}

func (t *treeLens) edit(n *structdoc.Node, raw bool) []page.Effect {
	t.askPath = n.Path()
	switch {
	case raw || n.Holds():
		return ask(t.file, "set_raw", "JSON of "+n.Path(), t.json().Raw(n))
	case n.Kind() == structdoc.Bool:
		return t.file.apply(t.json().Set(n, map[string]string{"true": "false", "false": "true"}[t.json().Raw(n)]))
	}
	return ask(t.file, "set", string(n.Kind())+" at "+n.Path(), t.json().Value(n))
}

func (t *treeLens) add(parent *structdoc.Node, index int) []page.Effect {
	t.askPath, t.askIndex, t.askKey = parent.Path(), index, ""
	if parent.Kind() == structdoc.Object {
		return ask(t.file, "add_key", "New key in "+parent.Path(), "")
	}
	return ask(t.file, "add_value", "New value in "+parent.Path()+": JSON or plain text", "")
}

// answer is what was typed for the question before.
func (t *treeLens) answer(name, text string) []page.Effect {
	if name == "find_path" {
		found, err := t.json().Query(text)
		if err != nil {
			return problem(err.Error())
		}
		if len(found) == 0 {
			return problem("Nothing is at " + text)
		}
		t.goTo(found[0].Path())
		if len(found) > 1 {
			return t.pick(found)
		}
		return nil
	}
	at, _ := t.json().Query(t.askPath)
	if len(at) != 1 {
		return problem("The text has changed, and " + t.askPath + " is not there any more")
	}
	n := at[0]
	switch name {
	case "set":
		raw := structdoc.Literal(text)
		if n.Kind() == structdoc.String {
			raw = structdoc.Quote(text)
		}
		return t.file.apply(t.json().Set(n, raw))
	case "set_raw":
		return t.file.apply(t.json().Set(n, strings.TrimSpace(text)))
	case "rename":
		parent := n.Parent()
		out := t.file.apply(t.json().Rename(n, text))
		if out == nil {
			t.goTo(childPath(parent, 0, text))
		}
		return out
	case "add_key":
		if n.Child(text) != nil {
			return problem(fmt.Sprintf("There is a key %q already", text))
		}
		t.askKey = text
		return ask(t.file, "add_value", "Value of "+text+": JSON or plain text", "")
	case "add_value":
		return t.insert(n, t.askIndex, t.askKey, structdoc.Literal(text))
	}
	return nil
}

func (t *treeLens) pick(found []*structdoc.Node) []page.Effect {
	const most = 500
	pick := page.Pick{Title: fmt.Sprintf("%d values", len(found)), Hint: "Go to one of them", Arg: "go_path"}
	for _, n := range found[:min(len(found), most)] {
		pick.Choices = append(pick.Choices, page.Choice{ID: n.Path(), Label: n.Path(), Detail: short(t.json().Value(n)), Badge: string(n.Kind())})
	}
	return []page.Effect{pick}
}

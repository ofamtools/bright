package branches

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// farBehind is from how many commits on the branch main here and origin/main count as far apart.
const farBehind = 10

// Name is a short word for a commit: a large dot, a branch or a tag, or its hash.
func (w *Walker) Name(node int) string {
	if node < 0 {
		return "the beginning"
	}
	weak := "" // these two say little when the commit has another name too
	for _, p := range w.points {
		switch {
		case p.Node != node:
		case p.Name == domain.PointFork || p.Letter == "h":
			weak = cmp.Or(weak, p.Name)
		case p.Letter == "m" && w.MainNote() != "":
			return w.graph.Main()
		default:
			return p.Name
		}
	}
	if weak != "" {
		return weak
	}
	if f, ok := w.graph.Unsaved(node); ok {
		return cmp.Or(f.Branch, domain.ShortCwd(f.Path)) + " with what is not saved"
	}
	c := w.graph.Commit(node)
	if len(c.Names) > 0 {
		return c.Names[0]
	}
	return c.Short()
}

// EndName is Name for an end of a range: there a branch says more than HEAD.
func (w *Walker) EndName(node int) string {
	name := w.Name(node)
	if node >= 0 && name == "HEAD" {
		if names := w.graph.Commit(node).Names; len(names) > 0 {
			return names[0]
		}
	}
	return name
}

// RangeCommitSubject returns the first-line commit subject for the active commit when walking
// a LIVE/LOCKED range (preferring the commit under the cursor, or an unnamed SHA endpoint).
func (w *Walker) RangeCommitSubject(r domain.CommitRange) string {
	subjectOf := func(node int) string {
		if node < 0 {
			return ""
		}
		if _, unsaved := w.graph.Unsaved(node); unsaved {
			return ""
		}
		return domain.FirstLine(domain.OthersText(w.graph.Commit(node).Subject))
	}
	if w.cursor >= 0 && (w.cursor == r.From || w.cursor == r.To) {
		if s := subjectOf(w.cursor); s != "" {
			return s
		}
	}
	for _, node := range []int{r.From, r.To} {
		if node >= 0 && w.EndName(node) == w.graph.Commit(node).Short() {
			if s := subjectOf(node); s != "" {
				return s
			}
		}
	}
	return ""
}

// Title is the name before a line. The first one is just the default branch, unless the one here
// has work of its own and so a line of its own.
func (w *Walker) Title(line int) string {
	main := w.graph.Main()
	if line > 0 || slices.ContainsFunc(w.lines.Shown[1:], func(l Line) bool { return l.Name == main }) {
		return w.lines.Shown[line].Name
	}
	return main
}

// MainNote says that the default branch here is far from the one on origin: then a comparison with
// it has numbers that only look alarming. It is empty when they are close.
func (w *Walker) MainNote() string {
	here, there := w.graph.Tip(w.graph.Main()), w.graph.Tip("origin/"+w.graph.Main())
	if here < 0 || there < 0 {
		return ""
	}
	origin := "origin/" + w.graph.Main()
	switch ahead, behind := w.graph.AheadBehind(here, there); {
	case ahead+behind < farBehind:
		return ""
	case ahead == 0:
		return fmt.Sprintf("%s is %d behind %s", w.graph.Main(), behind, origin)
	case behind == 0:
		return fmt.Sprintf("%s is %d ahead of %s", w.graph.Main(), ahead, origin)
	default:
		return fmt.Sprintf("%s is %d ahead of and %d behind %s", w.graph.Main(), ahead, behind, origin)
	}
}

// about is what a range says of the default branch here, if that is one of its two ends.
func (w *Walker) about(r domain.CommitRange) string {
	if here := w.graph.Tip(w.graph.Main()); here >= 0 && (r.From == here || r.To == here) {
		return w.MainNote()
	}
	return ""
}

// ChosenText is the comparison on the screen in words, such as "2 of 5, more than main".
func (w *Walker) ChosenText() string {
	i := w.Chosen()
	if i < 0 {
		return ""
	}
	c := w.options.Comparisons[i]
	text := "more than " + c.Point
	switch {
	case c.Point == domain.PointFork:
		text = "since the fork point"
	case c.Other:
		text = c.Point + " has more"
	}
	return fmt.Sprintf("%d of %d, %s", i+1, len(w.options.Comparisons), text)
}

// saved is a commit, or the one that unsaved work stands on.
func (w *Walker) saved(node int) int {
	if _, ok := w.graph.Unsaved(node); ok {
		return w.graph.Parents(node)[0]
	}
	return node
}

// Source names the files of what is selected, as changed_file.list takes it.
func (w *Walker) Source() string {
	sel := w.Selected()
	if sel.One && sel.Fold == 0 {
		return w.SourceOf(sel.Range.To)
	}
	r := sel.Range
	r.From = w.saved(r.From)
	return w.graph.SourceOf(r)
}

// SourceOf names the files of one commit, or of one worktree with unsaved work.
func (w *Walker) SourceOf(node int) string {
	if _, ok := w.graph.Unsaved(node); ok {
		return w.graph.SourceOf(domain.CommitRange{From: w.saved(node), To: node})
	}
	return domain.FilesCommit + ":" + w.graph.Commit(node).Hash
}

// Near are the sources one and two steps from here, so that they can be read before you get there.
func (w *Walker) Near() []string {
	at, ok := w.layout.Of(w.cursor)
	if !ok || w.Locked() {
		return nil
	}
	stops, cursor := w.layout.Line(at.Line), w.cursor
	defer func() { w.cursor = cursor }()
	k := slices.Index(stops, at)
	var out []string
	for _, d := range []int{-1, 1, -2, 2} {
		if k+d >= 0 && k+d < len(stops) {
			w.cursor = stops[k+d].Node
			out = append(out, w.Source())
		}
	}
	return out
}

// Command is what is selected as a git command.
func (w *Walker) Command() string {
	sel := w.Selected()
	r := sel.Range
	f, unsaved := w.graph.Unsaved(r.To)
	if sel.One && sel.Fold == 0 {
		c := w.graph.Commit(r.To)
		switch {
		case unsaved:
			return "git -C " + domain.ShortCwd(f.Path) + " status -s"
		case c.Merge:
			return "git diff --name-status " + c.Short() + "^1 " + c.Short()
		}
		return "git show --name-status " + c.Short()
	}
	from := w.gitName(w.saved(r.From))
	if unsaved {
		return "git -C " + domain.ShortCwd(f.Path) + " diff --name-status --merge-base " + from
	}
	if r.From < 0 {
		return "git diff --name-status " + from + " " + w.gitName(r.To)
	}
	return "git diff --name-status " + from + "..." + w.gitName(r.To)
}

// gitName is a name that git knows too.
func (w *Walker) gitName(node int) string {
	if node < 0 {
		return "4b825dc642cb6eb9a060e54bf8d69288fbee4904" // git's name for an empty folder
	}
	if node == w.graph.Tip(w.graph.Main()) {
		return w.graph.Main()
	}
	c := w.graph.Commit(node)
	if len(c.Names) > 0 {
		return c.Names[0]
	}
	return c.Short()
}

// Folder is where the newer end of what is selected is on the disk, if it is a worktree. folders
// are those of the branches.
func (w *Walker) Folder(folders map[string]string) string {
	to := w.Selected().Range.To
	if f, ok := w.graph.Unsaved(to); ok {
		return f.Path
	}
	line := max(0, w.lineOf(to))
	return folders[cmp.Or(w.lines.Shown[line].Branch.Name, w.graph.Main())]
}

// Package pull is the page of one pull request: one column that scrolls as a whole, with the
// head and its links, the files, the commits, the checks, the comments, and at the bottom the
// changes of the file or commit that the owner opened. Files and commits are the lists that
// every page shares. The page only reads; texts are other people's words and are drawn as data.
package pull

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/filelist"
	"bright/internal/render"
)

// OpenLink is the action that opens a web address in the browser.
const OpenLink = "prs.open_link"

func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{New: func() page.Page { return &Page{back: -1, whole: -1} }, KeysFirst: true, Keys: []page.Key{
		key("enter", page.Command{Name: "open"}),
		{Name: "esc", Mode: "normal", When: "!counting && !searching", Intent: page.Command{Name: "back"}},
		key("backspace", page.Command{Name: "back"}),
		key("R", page.Command{Name: "read"}),
		key("N", page.Command{Name: "new"}),
	}}
}

// shown is what was read of a pull request or of one commit.
type shown struct {
	key   string
	in    page.ShowPull
	views map[string]*filelist.DiffView
}

// Key is what it is of: the address of the pull request, with #<hash> for one commit.
func (s *shown) Key() string { return s.key }

// In is what was handed over last.
func (s *shown) In() page.ShowPull { return s.in }

// View is the diff of one of its files, nil when there is none.
func (s *shown) View(path string) *filelist.DiffView { return s.views[path] }

// of names the thing before anything was read of it.
func (s *shown) of(key string) { s.key = key }

func (s *shown) take(in page.ShowPull) {
	s.key, s.in, s.views = in.Key, in, map[string]*filelist.DiffView{}
	for path, d := range in.Diffs {
		v := &filelist.DiffView{}
		v.Show(d, nil)
		s.views[path] = v
	}
}

// Page keeps which pull request it shows, where the owner is, and what the part at the bottom
// shows.
type Page struct {
	ref     domain.Ref
	seen    time.Time // when the owner looked last, before this time
	at, top int
	height  int
	width   int
	whole   int // the comment whose whole text is shown, -1 when none is
	one     shown
	commit  shown  // the commit whose files are at the bottom
	want    string // the hash of the commit that was asked for
	file    string // the file that is at the bottom, when it is no commit
	back    int    // the row that esc returns to, -1 when there is none
	jump    bool   // go to the changes as soon as they are there
	onlyNew bool
	fresh   int
	held    *kept // where it was before an update, until everything is read
}

// row is one line of the page. A line with pick is one that the cursor stands on.
type row struct {
	kind    string // head, title, cols, file, commit, check, comment, text, diffhead, diff, blank
	pick    bool
	text    string
	tone    string
	bold    bool
	file    domain.ChangedFile
	commit  domain.Commit
	check   domain.PullCheck
	comment domain.PullComment
	view    *filelist.DiffView
	line    int
	of      string // of a title: which columns stand below it
}

func (p *Page) record(s page.Snapshot) (domain.Record, bool) { return s.Record(p.ref) }

// commits are the commits with the sign for new: those that came after the owner looked last.
func (p *Page) commits() (list domain.CommitList, fresh int) {
	list = p.one.In().Detail.Commits
	out := make([]domain.Commit, len(list.Commits))
	for i, c := range list.Commits {
		c.New = !p.seen.IsZero() && c.At.After(p.seen)
		if out[i] = c; c.New {
			fresh++
		}
	}
	list.Commits = out
	if p.onlyNew && fresh > 0 {
		list = list.Only(func(c domain.Commit) bool { return c.New })
	}
	return list, fresh
}

// bottom is what the last part shows: the files of a commit, or one file.
func (p *Page) bottom() (title string, files []domain.ChangedFile, from *shown) {
	switch {
	case p.want != "" && p.commit.Key() == p.one.Key()+"#"+p.want:
		return "commit " + p.want[:min(7, len(p.want))], p.commit.In().Detail.Files.Files, &p.commit
	case p.want != "":
		return "commit " + p.want[:min(7, len(p.want))], nil, nil
	case p.file != "":
		for _, f := range p.one.In().Detail.Files.Files {
			if f.Path == p.file {
				return "", []domain.ChangedFile{f}, &p.one
			}
		}
	}
	return "", nil, nil
}

func (p *Page) rows(s page.Snapshot) []row {
	rec, ok := p.record(s)
	if !ok {
		return []row{{kind: "text", text: "This pull request is not in Bright any more.", tone: "muted"}}
	}
	d := p.one.In().Detail
	out := p.head(s, rec)
	title := func(text, of string) {
		out = append(out, row{kind: "blank"}, row{kind: "title", text: text, of: of})
		if of == "commits" { // the list of files has no names of columns when it is narrow
			out = append(out, row{kind: "cols", of: of})
		}
	}
	if !p.one.In().Known {
		return append(out, row{kind: "blank"}, row{kind: "text", text: "Files, commits, checks and comments are being read…", tone: "muted"})
	}
	files := "FILES  " + strconv.Itoa(d.Files.Count) + "  " + d.Files.LinesText()
	if len(d.Files.LeftOut) > 0 {
		files += "   shown: " + strings.Join(d.Files.LeftOut, " · ")
	}
	title(files, "files")
	for _, f := range d.Files.Files {
		out = append(out, row{kind: "file", pick: true, file: f})
	}
	commits, fresh := p.commits()
	head := "COMMITS  " + strconv.Itoa(commits.Count)
	switch {
	case p.onlyNew && fresh > 0:
		head = fmt.Sprintf("COMMITS  %d new since you looked   N shows all %d", fresh, d.Commits.Count)
	case fresh > 0:
		head += fmt.Sprintf("   ● %d new since you looked   N shows only those", fresh)
	}
	if len(commits.LeftOut) > 0 {
		head += "   shown: " + strings.Join(commits.LeftOut, " · ")
	}
	title(head, "commits")
	for _, c := range commits.Commits {
		out = append(out, row{kind: "commit", pick: true, commit: c})
	}
	failed, running := 0, 0
	for _, c := range d.Checks {
		switch c.State {
		case domain.CheckFailed:
			failed++
		case domain.CheckRunning:
			running++
		}
	}
	head = "CHECKS  " + strconv.Itoa(len(d.Checks))
	if failed > 0 {
		head += fmt.Sprintf("   %d failed", failed)
	}
	if running > 0 {
		head += fmt.Sprintf("   %d still run", running)
	}
	title(head, "")
	for _, c := range d.Checks { // what failed first
		if c.State == domain.CheckFailed {
			out = append(out, row{kind: "check", pick: true, check: c})
		}
	}
	for _, c := range d.Checks {
		if c.State != domain.CheckFailed {
			out = append(out, row{kind: "check", pick: true, check: c})
		}
	}
	open := 0
	for _, c := range d.Comments {
		if c.Kind == "line" && !c.Resolved {
			open++
		}
	}
	head = "COMMENTS  " + strconv.Itoa(len(d.Comments))
	if open > 0 {
		head += fmt.Sprintf("   %d on lines are open", open)
	}
	title(head, "")
	for i, c := range d.Comments {
		out = append(out, row{kind: "comment", pick: true, comment: c, line: i})
		if i == p.whole {
			for _, line := range wholeText(c.Text, p.width-10) {
				out = append(out, row{kind: "text", text: "      " + line})
			}
		} else if text := domain.OthersText(c.Text); text != "" {
			out = append(out, row{kind: "text", text: "      " + text, tone: "dim"})
		}
	}
	what, changed, from := p.bottom()
	switch {
	case what != "" && from == nil:
		title("DIFF  "+what+"   its files are being read…", "")
	case from == nil:
		title("DIFF   enter on a file or a commit shows its changes here", "")
	default:
		if what == "" {
			what = "one file"
		}
		title("DIFF  "+what+"   esc goes back to the row", "")
		for _, f := range changed {
			out = append(out, row{kind: "diffhead", pick: true, file: f})
			v := from.View(f.Path)
			if v == nil || v.Lines() == 0 {
				note := "GitHub gives no lines for this file"
				if v != nil && v.Note() != "" {
					note = v.Note()
				}
				out = append(out, row{kind: "text", text: "    " + note, tone: "muted"})
				continue
			}
			for i := range v.Lines() {
				out = append(out, row{kind: "diff", pick: true, view: v, line: i})
			}
			if note := v.Note(); note != "" {
				out = append(out, row{kind: "text", text: "    " + note, tone: "muted"})
			}
		}
	}
	return out
}

// head is the top of the page: what it is, where it stands, its links, and what was read.
func (p *Page) head(s page.Snapshot, rec domain.Record) []row {
	size, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsSizesSetting})
	need := domain.PullNeedOf(rec, domain.PullSizes(size.StringProp("value")))
	out := []row{{kind: "head", bold: true, text: domain.OthersText(rec.StringProp("repo")) + " #" + rec.StringProp("number") + "  " + domain.OthersText(rec.Title())}}
	stands := []string{}
	if need.Why != "" {
		stands = append(stands, need.Why)
	} else {
		stands = append(stands, rec.StringProp("status"))
	}
	if need.Detail != "" {
		stands = append(stands, domain.OthersText(need.Detail))
	}
	if !need.Mine {
		stands = append(stands, "by "+domain.OthersText(rec.StringProp("author")))
	}
	stands = append(stands, domain.OthersText(rec.StringProp("branch"))+" → "+domain.OthersText(rec.StringProp("base")), need.SizeTag+" "+need.Size, "as "+rec.StringProp("account"))
	out = append(out, row{kind: "head", text: strings.Join(stands, " · "), tone: need.Tone})
	links := []string{"o opens " + domain.OthersText(rec.StringProp("url"))}
	if task := s.TaskTitle(rec.StringProp("taskId")); task != "" {
		links = append(links, "task: "+task)
	}
	if tree := rec.StringProp("worktreeId"); tree != "" {
		links = append(links, "worktree: "+tree)
	}
	out = append(out, row{kind: "head", text: strings.Join(links, "   "), tone: "cyan"})
	in, now := p.one.In(), s.Now()
	read := row{kind: "head", tone: "muted"}
	switch {
	case in.Error != "" && in.Known:
		read.text, read.tone = "Could not read it again: "+in.Error+". Showing what was read "+domain.Since(in.At, now)+" ago.   R reads again", "crimson"
	case in.Error != "":
		read.text, read.tone = "Could not read it: "+in.Error+".   R reads again", "crimson"
	case in.Asked:
		read.text = "Reading it from GitHub…"
	case in.Known:
		read.text = "Read " + domain.Since(in.At, now) + " ago · only read, nothing is sent · R reads again · a approve asks first"
		if strings.HasPrefix(read.text, "Read now ago") {
			read.text = strings.Replace(read.text, "Read now ago", "Read just now", 1)
		}
	}
	out = append(out, read)
	if text := domain.OthersText(p.one.In().Detail.Text); text != "" {
		out = append(out, row{kind: "blank"}, row{kind: "text", text: "  " + text, tone: "dim"})
	}
	return out
}

func picks(rows []row) (out []int) {
	for i, r := range rows {
		if r.pick {
			out = append(out, i)
		}
	}
	return out
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rows := p.rows(s)
	f := page.Facts{
		Cursor: page.Cursor{At: p.at, Size: len(picks(rows)), Chrome: 0, RowHeight: 1},
		Badge:  page.Badge{Text: "⑂ Pull request", Color: "pink"},
		Extra:  map[string]string{"pull": p.one.Key(), "fresh": strconv.Itoa(p.fresh)},
	}
	if p.want != "" {
		f.Extra["commit"] = p.one.Key() + "#" + p.want
	}
	if rec, ok := p.record(s); ok {
		f.Focused, f.HasFocused = rec, true
		f.Extra["pull"] = rec.StringProp("url")
	}
	if at := picks(rows); len(at) > 0 {
		if r := rows[at[min(p.at, len(at)-1)]]; r.kind == "file" || r.kind == "diffhead" {
			f.Extra["file"] = r.file.Path
		}
	}
	return f
}

// WakeAt keeps the ages true, and takes in a read that ended meanwhile.
func (p *Page) WakeAt() time.Time { return time.Now().Add(2 * time.Second) }

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.OpenRecord:
		if in.Restore || in.Ref == p.ref {
			return nil
		}
		*p = Page{ref: in.Ref, back: -1, whole: -1, width: p.width}
		if rec, ok := p.record(s); ok {
			p.seen = domain.PullTime(rec, "seenAt")
			p.one.of(rec.StringProp("url"))
			return []page.Effect{page.Patch{Ref: p.ref, Props: map[string]any{"seenAt": s.Now().UTC().Format(time.RFC3339)}}}
		}
	case page.ShowPull:
		if strings.Contains(in.Key, "#") {
			p.commit.take(in)
			p.toDiff(s)
			p.goBack(s)
			return nil
		}
		p.one.take(in)
		p.goBack(s)
	case page.Settle:
		p.height, p.width = in.H, in.W
		p.at = max(0, min(p.at, len(picks(p.rows(s)))-1))
	case page.Select:
		p.held = nil
		p.at = max(0, min(in.Index, len(picks(p.rows(s)))-1))
	case page.Command:
		p.held = nil
		return p.command(in, s)
	}
	return nil
}

// toDiff moves to the first line of the part at the bottom, once it is there.
func (p *Page) toDiff(s page.Snapshot) {
	if !p.jump {
		return
	}
	rows := p.rows(s)
	for n, i := range picks(rows) {
		if rows[i].kind == "diffhead" {
			p.at, p.jump = n, false
			p.top = max(0, i-1) // its title at the top of the page
			return
		}
	}
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	rows := p.rows(s)
	at := picks(rows)
	switch in.Name {
	case "read":
		p.fresh++
		return []page.Effect{page.Status{Text: "Asked the reader to read this pull request again"}}
	case "new":
		if _, fresh := p.commits(); fresh == 0 {
			return []page.Effect{page.Status{Text: "No commit is new since you looked last"}}
		}
		p.onlyNew, p.at = !p.onlyNew, 0
		return nil
	case "back":
		if p.back >= 0 {
			p.at, p.back = p.back, -1
			return nil
		}
		return []page.Effect{page.Back{Else: p.ref}}
	}
	if in.Name != "open" || len(at) == 0 {
		return nil
	}
	switch r := rows[at[min(p.at, len(at)-1)]]; r.kind {
	case "file":
		p.file, p.want, p.back, p.jump = r.file.Path, "", p.at, true
		p.toDiff(s)
	case "commit":
		p.want, p.file, p.back, p.jump = r.commit.Hash, "", p.at, true
		p.toDiff(s)
		if p.jump {
			return []page.Effect{page.Status{Text: "Reading the files of commit " + r.commit.Short() + "…"}}
		}
	case "check":
		link := strings.TrimSpace(r.check.URL)
		if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://") {
			return []page.Effect{page.Status{Text: domain.OthersText(r.check.Name) + ": " + r.check.State + " · GitHub gives no page for this check"}}
		}
		return []page.Effect{page.Run{Action: OpenLink, Args: map[string]any{"url": link}}}
	case "comment":
		if p.whole == r.line {
			p.whole = -1
		} else if p.whole = r.line; strings.TrimSpace(r.comment.Text) == "" {
			return []page.Effect{page.Status{Text: "This one has no text"}}
		}
	}
	return nil
}

// wholeText is the text of a comment with its own lines, each made safe to draw and broken to
// the width of the page.
func wholeText(text string, width int) (out []string) {
	blank := false
	for _, line := range strings.Split(text, "\n") {
		if line = domain.OthersText(line); line == "" {
			blank = len(out) > 0
			continue
		}
		if blank {
			out, blank = append(out, ""), false
		}
		out = append(out, render.Wrap(line, max(20, width))...)
	}
	return out
}

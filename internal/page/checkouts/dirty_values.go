package checkouts

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/o-tui/value"
)

func (p *Dirty) readAll(s page.Snapshot) declarative.Reading {
	rows := p.allRows(s, p.view)
	out := declarative.Reading{Values: func() []value.Field { return p.allValues(s, rows) }}
	for _, dr := range rows {
		dr := dr
		out.Lines = append(out.Lines, declarative.Line{
			Key: dr.key, Section: dr.section, Heading: true,
			Values: func() []value.Field { return p.allRowValues(s, dr, rows) },
		})
	}
	return out
}

func (p *Dirty) allValues(s page.Snapshot, rows []dirtyRow) []value.Field {
	w, _ := p.host.Size()
	var headWords []declarative.Word
	if !p.tabbed {
		headWords = append(headWords, declarative.Word{Text: "Dirty   ", Tone: "text", Bold: true})
	}
	if p.trouble() == "" {
		n := p.board.Counts()
		if text := n.NobodyText(); text != "" {
			headWords = append(headWords, declarative.Word{Text: text, Tone: "orange", Bold: true})
			if n.RestText() != "" {
				headWords = append(headWords, declarative.Word{Text: " · ", Tone: "muted"})
			}
		}
		if rest := n.RestText(); rest != "" {
			headWords = append(headWords, declarative.Word{Text: rest, Tone: "dim"})
		}
	}
	labels := make([]string, len(dirtyViews))
	for i, v := range dirtyViews {
		labels[i] = fmt.Sprintf("%s %d", v.label, p.count(s, i))
	}
	fields := []value.Field{
		declarative.Words("head", headWords...),
		declarative.Text("emptyText", emptyMsg(s, p.trouble(), p.nothing())),
	}
	fields = append(fields, chipFields(max(0, w-6), 0, labels, p.view)...)
	if i, ok := p.host.Current(); ok && i < len(rows) {
		fields = append(fields, p.dirtyDetail(s, rows[i])...)
	}
	return fields
}

func (p *Dirty) groupHeading(s page.Snapshot, g group, rows []dirtyRow) value.Field {
	n := p.board.Counts()
	name, col, number, more := "NOBODY IS WORKING ON IT", "orange", n.Nobody, ""
	switch g {
	case workedOn:
		name, col, number = "BEING WORKED ON", "cyan", n.Worked
	case notPushed:
		name, col, number, more = "NOT PUSHED", "yellow", 0, "only on this Mac"
		for _, dr := range rows {
			if dr.line != nil && dr.line.group == g {
				number++
			}
		}
	}
	words := []declarative.Word{{Text: name, Tone: col, Bold: true}}
	if p.view == 0 && strings.TrimSpace(s.Search()) == "" {
		words = append(words, declarative.Word{Text: fmt.Sprintf("  %d", number), Tone: "muted"})
	}
	if more != "" {
		words = append(words, declarative.Word{Text: "  " + more, Tone: "muted"})
	}
	return declarative.Words("groupHead", words...)
}

func (p *Dirty) allRowValues(s page.Snapshot, dr dirtyRow, rows []dirtyRow) []value.Field {
	now := s.Now()
	g := nobodyOnIt
	if n, err := strconv.Atoi(dr.section); err == nil {
		g = group(n)
	}
	head := p.groupHeading(s, g, rows)
	if dr.line != nil {
		t := dr.line.tree
		rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: t.WorktreeID})
		left := []declarative.Word{{Text: t.Branch, Tone: "text", Bold: true}}
		if t.Repo != t.Branch {
			left = append(left, declarative.Word{Text: "  " + t.Repo, Tone: "muted"})
		}
		var mid []declarative.Word
		right := strings.TrimSpace(count(t.List.Count, "file") + " " + t.List.LinesText())
		switch {
		case dr.line.stash > 0:
			a := t.Stashes[dr.line.stash-1]
			right = domain.AgeSince(a.At, now)
			mid = append(mid, declarative.Word{Text: "1 stash · " + count(a.Files, "file"), Tone: "yellow"})
			if a.ByGit {
				mid = append(mid, declarative.Word{Text: "  made by a git pull or rebase", Tone: "muted"})
			}
		case dr.line.group == notPushed:
			right = domain.AgeSince(t.Commits[0].At, now)
			mid = append(mid, declarative.Word{Text: count(t.CommitsN, "commit"), Tone: "yellow"})
			if t.NoRemote {
				mid = append(mid, declarative.Word{Text: "  this repo has no other place", Tone: "muted"})
			}
			if !t.WorkedOn() {
				mid = append(mid, declarative.Word{Text: "  no agent", Tone: "muted"})
			}
		case t.Problem != "":
			right = ""
			mid = append(mid, declarative.Word{Text: "could not be read: " + t.Problem, Tone: "rose"})
		default:
			if t.Main {
				mid = append(mid, declarative.Word{Text: "main checkout · ", Tone: "dim"})
			}
			if len(t.AtWork) > 0 {
				mid = append(mid, declarative.Word{Text: "● " + t.AgentText(now), Tone: "cyan"})
			} else {
				mid = append(mid, declarative.Word{Text: t.AgentText(now), Tone: "dim"})
			}
			if t.Temporary {
				mid = append(mid, declarative.Word{Text: " · macOS may empty this folder", Tone: "orange"})
			}
		}
		return []value.Field{
			head, declarative.Flag("isTree", true),
			declarative.Flag("starred", rec.ID != "" && s.Starred(rec)),
			declarative.Toned("strip", "▎ ", stripToken(s.ProjectMark(rec), p.pal)),
			declarative.Words("treeLeft", left...),
			declarative.Words("treeMid", mid...),
			declarative.Text("treeRight", right),
		}
	}
	f, _ := dr.row.File()
	w, _ := p.host.Size()
	return append([]value.Field{head, declarative.Flag("isTree", false)}, fileRowFields(f, now, max(12, w-70), false)...)
}

func fileRowFields(f domain.ChangedFile, now time.Time, pathW int, narrow bool) []value.Field {
	tone := "amber"
	switch f.Letter {
	case domain.LetterNew, domain.LetterAdded:
		tone = "emerald"
	case domain.LetterDeleted, domain.LetterConflict:
		tone = "rose"
	}
	room := pathW
	if len(f.Also) > 0 {
		room -= 2
	}
	fileWords := []declarative.Word{{Text: filelist.EndOf(f.Path, max(6, room)), Tone: "text"}}
	if len(f.Also) > 0 {
		fileWords = append(fileWords, declarative.Word{Text: " ⚠", Tone: "orange", Cut: true})
	}
	added := declarative.Text("added", "")
	removed := ""
	if f.Uncounted != "" {
		why := f.Uncounted
		if len(why) > 6 {
			why = "?"
		}
		added = declarative.Toned("added", rightPad(why, 6), "muted")
	} else {
		if f.Added > 0 {
			added = declarative.Toned("added", rightPad("+"+strconv.Itoa(f.Added), 6), "emerald")
		}
		if f.Removed > 0 {
			removed = rightPad("−"+strconv.Itoa(f.Removed), 5)
		}
	}
	whoTone := "muted"
	switch f.By.Sureness {
	case domain.WhoSeveral:
		whoTone = "yellow"
	case domain.WhoLikely:
		whoTone = "dim"
	}
	hereTone := "dim"
	if f.IsNew() {
		hereTone = "orange"
	}
	staged := f.Staged
	if narrow && staged != "" && pathW < 40 {
		staged = "s"
	}
	return []value.Field{
		declarative.Toned("sign", f.Sign(), tone),
		declarative.Words("file", fileWords...),
		declarative.Toned("change", f.Word(), tone),
		added,
		declarative.Text("removed", removed),
		declarative.Text("staged", staged),
		declarative.Toned("who", f.By.Short(), whoTone),
		declarative.Toned("here", f.OnlyHere(), hereTone),
		declarative.Text("age", rightPad(domain.AgeSince(f.ChangedAt, now), 4)),
	}
}

func (p *Dirty) dirtyDetail(s page.Snapshot, dr dirtyRow) []value.Field {
	now := s.Now()
	t, ok := p.here(s)
	if !ok {
		return nil
	}
	rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: t.WorktreeID})
	strip := stripToken(s.ProjectMark(rec), p.pal)
	readText := "read " + domain.Ago(p.board.ReadAt, now)
	if f, isFile := dr.row.File(); isFile {
		badges := []badgeSpec{}
		if f.IsNew() {
			badges = append(badges, badgeSpec{text: "NEW FILE", tone: "emerald", on: true}, badgeSpec{text: "ONLY HERE", tone: "orange", on: true})
		} else {
			badges = append(badges, badgeSpec{text: strings.ToUpper(f.Word()), tone: "surfaceHi"})
		}
		if f.Staged != "" {
			badges = append(badges, badgeSpec{text: "STAGED", tone: "teal", on: true})
		}
		where := []string{t.Repo, t.Branch, domain.ShortCwd(t.Path)}
		if t.Main {
			where[1] += " (main checkout)"
		}
		if t.Temporary {
			where = append(where, "macOS may empty this folder")
		}
		lines := [][3]string{{"Where", strings.Join(where, " · "), "dim"}, {"Who", whoText(f, now), "dim"}}
		if len(f.Also) > 0 {
			lines = append(lines, [3]string{"Also", "⚠ dirty in " + alsoText(f), "orange"})
		}
		lines = append(lines, [3]string{"Lost if", lostText(f), "dim"})
		w, _ := p.host.Size()
		return detailFields(strip, filelist.EndOf(f.Path, max(10, w-42)), badges, nil, lines, dirtyHints(s, "diff", true, readText), 0)
	}
	var badges []badgeSpec
	if t.Main {
		badges = append(badges, badgeSpec{text: "MAIN CHECKOUT", tone: "surfaceHi"})
	}
	var lines [][3]string
	switch {
	case dr.line != nil && dr.line.stash > 0:
		a := t.Stashes[dr.line.stash-1]
		lines = append(lines, [3]string{"Stash", a.Title, "dim"}, [3]string{"Lost if", "someone drops it (git stash drop). All worktrees of the repo share it", "dim"})
	case dr.line != nil && dr.line.group == notPushed:
		for _, commit := range t.Commits[:min(3, len(t.Commits))] {
			lines = append(lines, [3]string{commit.Hash, commit.Subject, "dim"})
		}
	case t.Problem != "":
		lines = append(lines, [3]string{"Problem", t.Problem, "rose"})
	default:
		lines = append(lines, [3]string{"Agent", t.AgentText(now), "dim"}, [3]string{"Missing", strings.Join(append(t.List.LeftOut, "ignored files are not listed"), " · "), "dim"})
	}
	return detailFields(strip, t.Branch, badges, []string{t.Repo, domain.ShortCwd(t.Path), s.TaskTitle(t.TaskID)}, lines, dirtyHints(s, "files", false, readText), 0)
}

func dirtyHints(s page.Snapshot, openLabel string, withCopyPath bool, tail string) string {
	dk := func(cmd, fb string) string { return page.CommandKey(s, "dirty", cmd, 0, fb) }
	parts := []string{
		page.Hint(openLabel, dk("open", "enter")),
		page.Hint("agent", dk("agent", "a")),
		page.Hint("task", dk("task", "t k")),
		page.Hint("lane", dk("lane", "v")),
	}
	if withCopyPath {
		parts = append(parts, page.Hint("copy path", page.ActionKey(s, "ui.files.copy_path", "y p")))
	}
	parts = append(parts,
		page.Hint("view", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
		page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
		page.Hint("reread", dk("refresh", "r")),
		tail,
	)
	return page.JoinHints(parts...)
}

func (p *Dirty) readOne(s page.Snapshot) declarative.Reading {
	rows := p.oneRows(s)
	out := declarative.Reading{Values: func() []value.Field { return p.oneValues(s, rows) }}
	now := s.Now()
	w, _ := p.oneHost.Size()
	pathW := max(12, w*42/100-22)
	for _, r := range rows {
		f, _ := r.File()
		out.Lines = append(out.Lines, declarative.Line{
			Key:    r.Source().Name() + "\x00" + f.Path,
			Values: func() []value.Field { return fileRowFields(f, now, pathW, true) },
		})
	}
	return out
}

func (p *Dirty) oneValues(s page.Snapshot, rows []filelist.Row) []value.Field {
	now := s.Now()
	w, _ := p.oneHost.Size()
	t, known := p.tree()
	rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: p.one.ID})
	head := []declarative.Word{
		{Text: "▎ ", Tone: stripToken(s.ProjectMark(rec), p.pal), Cut: true},
		{Text: cmp.Or(t.Branch, rec.StringProp("branch")), Tone: "text", Bold: true},
	}
	if t.WorktreeID != "" {
		if len(t.AtWork) > 0 {
			head = append(head, declarative.Word{Text: "   ● " + t.AgentText(now), Tone: "cyan"})
		} else {
			head = append(head, declarative.Word{Text: "   " + t.AgentText(now), Tone: "dim"})
		}
	}
	if t.Temporary {
		head = append(head, declarative.Word{Text: "   macOS may empty this folder", Tone: "orange"})
	}
	if t.TaskID != "" {
		head = append(head, declarative.Word{Text: "   task " + s.TaskTitle(t.TaskID), Tone: "dim"})
	}
	if len(p.commits) > 0 {
		head = append(head, declarative.Word{Text: "   " + count(len(p.commits), "commit") + " not merged", Tone: "dim"})
	}
	empty, clean := "", false
	switch {
	case p.trouble() != "":
		empty = p.trouble()
	case t.Problem != "":
		empty = "Could not be read: " + t.Problem
	case !known || t.List.Count == 0:
		empty, clean = "Nothing in this worktree is dirty.", true
	case len(rows) == 0:
		empty = "Nothing matches the search. esc clears it."
	}
	fields := []value.Field{
		declarative.Words("head", head...),
		declarative.Text("emptyMsg", empty),
		declarative.Flag("clean", clean),
		declarative.Flag("wide", w-6 >= 88),
		declarative.Words("dirtyHead",
			declarative.Word{Text: "DIRTY", Tone: "orange", Bold: true, Cut: true},
			declarative.Word{Text: "  " + strings.Join(append([]string{count(t.List.Count, "file")}, t.List.LeftOut...), " · "), Tone: "muted"},
		),
	}
	if len(p.commits) > 0 {
		fields = append(fields, declarative.Flag("hasCommits", true),
			declarative.Words("commitsHead",
				declarative.Word{Text: "COMMITTED, NOT MERGED", Tone: "cyan", Bold: true, Cut: true},
				declarative.Word{Text: "  " + count(len(p.commits), "commit"), Tone: "muted"},
			))
		for i, c := range p.commits[:min(5, len(p.commits))] {
			fields = append(fields, declarative.Words("cm"+strconv.Itoa(i),
				declarative.Word{Text: "  " + c.Hash + "  ", Tone: "muted", Cut: true},
				declarative.Word{Text: c.Subject + "  ", Tone: "dim"},
				declarative.Word{Text: domain.AgeSince(c.At, now), Tone: "muted", Cut: true},
			))
		}
	}
	if f, ok := p.currentFile(s); ok {
		changed, commit := "not known", "not read yet"
		if !f.ChangedAt.IsZero() {
			changed = domain.Ago(f.ChangedAt, now)
		}
		if d := p.diff.Diff(); d.Path == f.Path {
			if commit = "never"; !d.CommitAt.IsZero() {
				commit = "last one " + domain.Ago(d.CommitAt, now)
			}
		}
		fields = append(fields, declarative.Flag("hasFacts", true),
			declarative.Text("fBy", f.By.Text()), declarative.Text("fWhen", changed),
			declarative.Text("fCommit", commit), declarative.Text("fHere", f.OnlyHere()))
		if len(f.Also) > 0 {
			fields = append(fields, declarative.Flag("hasAlso", true))
			for i, a := range f.Also[:min(3, len(f.Also))] {
				fields = append(fields, declarative.Text("al"+strconv.Itoa(i), "  also "+a.Branch+", "+a.By.Text()))
			}
		}
	}
	return fields
}

func whoText(f domain.ChangedFile, now time.Time) string {
	text := cmp.Or(f.By.Text(), "not known")
	if f.By.Why != "" {
		text += ": " + f.By.Why
	}
	if !f.ChangedAt.IsZero() {
		text += ". Last change " + domain.Ago(f.ChangedAt, now)
	}
	return text
}

func alsoText(f domain.ChangedFile) string {
	out := make([]string, len(f.Also))
	for i, a := range f.Also {
		out[i] = a.Branch + " (" + a.By.Text() + ")"
	}
	return strings.Join(out, ", ")
}

func lostText(f domain.ChangedFile) string {
	switch {
	case f.Letter == domain.LetterDeleted:
		return "nothing is lost: git still has the file"
	case f.IsNew():
		return "the folder is removed, or someone throws the file away. git has no version of it"
	}
	return "the folder is removed, or someone throws the change away. git has the file without it"
}

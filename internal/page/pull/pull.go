// Package pull is the page of one pull request: one column that scrolls as a whole, with the
// head and its links, files, commits, checks, comments, and opened diff. How it looks is in view.json.
package pull

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/commitlist"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

// OpenLink is the action that opens a web address in the browser.
const OpenLink = "prs.open_link"

const nameX = 5

var text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag

func pick[T any](b bool, t, f T) T {
	if b {
		return t
	}
	return f
}

// Spec registers the page. Its keys are in minor.page.pull.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return newPage() }}
}

// Page keeps which pull request it shows, where the owner is, and what the bottom diff shows.
type Page struct {
	host                     *declarative.Host
	ref                      domain.Ref
	seen                     time.Time
	whole, fresh, width      int
	one, commit              page.ShowPull
	oneKey, want, file, back string
	oneDiffs, cmtDiffs       map[string]*filelist.DiffView
	jump, onlyNew            bool
	held                     json.RawMessage
	rows                     []row
	ruler                    *render.Screen
}

type row struct {
	key, kind string
	file      domain.ChangedFile
	commit    domain.Commit
	check     domain.PullCheck
	comment   domain.PullComment
	view      *filelist.DiffView
	line      int
}

func newPage() *Page {
	p := &Page{whole: -1, ruler: render.NewScreen(1, 1)}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, MinW: 30, MinH: 4, Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"headDots": func(at declarative.Place) {
				if rec, ok := at.Snapshot.Record(p.ref); ok {
					page.DrawRightDots(at.Canvas.Screen, at.Rect.X+20, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
				}
			},
			"commitCols": func(at declarative.Place) {
				commitlist.Heads(commitlist.Pen{Screen: at.Canvas.Screen, Palette: at.Canvas.Palette, BG: at.Back, Y: at.Rect.Y}, commitlist.Columns(at.Rect.X+nameX, at.Rect.W-nameX-2))
			},
			"file": func(at declarative.Place) {
				if at.Line >= 0 && at.Line < len(p.rows) {
					filelist.Draw(filelist.Pen{Screen: at.Canvas.Screen, Palette: at.Canvas.Palette, BG: at.Back, Y: at.Rect.Y, Selected: at.Focused}, filelist.Columns(at.Rect.X+nameX-1, at.Rect.W-nameX-1, true), p.rows[at.Line].file, at.Snapshot.Now())
				}
			},
			"commit": func(at declarative.Place) {
				if at.Line >= 0 && at.Line < len(p.rows) {
					commitlist.Draw(commitlist.Pen{Screen: at.Canvas.Screen, Palette: at.Canvas.Palette, BG: at.Back, Y: at.Rect.Y, Selected: at.Focused}, commitlist.Columns(at.Rect.X+nameX-1, at.Rect.W-nameX-1), p.rows[at.Line].commit, at.Snapshot.Now())
				}
			},
			"diff": func(at declarative.Place) {
				if at.Line >= 0 && at.Line < len(p.rows) {
					p.rows[at.Line].view.DrawLine(at.Canvas, render.Rect{X: at.Rect.X + 1, Y: at.Rect.Y, W: max(1, at.Rect.W-3), H: 1}, p.rows[at.Line].line, at.Rect.Y)
				}
			},
		},
	})
	return p
}

func (p *Page) WakeAt() time.Time                                { return time.Now().Add(2 * time.Second) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.width = c.Area.W; p.host.Draw(c, s) }
func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Cursor.InHistory = false // a Select on the way back would drop the place that is held until the detail is read
	f.Badge, f.ModeFor, f.NewKind, f.Extra = page.Badge{Text: "⑂ Pull request", Color: "pink"}, "*", "pr", map[string]string{"pull": p.oneKey, "fresh": strconv.Itoa(p.fresh), "nestedNav": "true"}
	if p.want != "" {
		f.Extra["commit"] = p.oneKey + "#" + p.want
	}
	if rec, ok := s.Record(p.ref); ok {
		f.Focused, f.HasFocused, f.Extra["pull"] = rec, true, rec.StringProp("url")
	}
	if i, ok := p.host.Current(); ok && i < len(p.rows) && (p.rows[i].kind == "file" || p.rows[i].kind == "diffhead") {
		f.Extra["file"] = p.rows[i].file.Path
		from := p.one.Detail.Files.Source
		if p.rows[i].kind == "diffhead" && p.want != "" && p.commit.Key == p.oneKey+"#"+p.want {
			from = p.commit.Detail.Files.Source
		}
		if from.Dir == "" && f.HasFocused {
			if repoID := f.Focused.StringProp("repoId"); repoID != "" {
				if repo, ok := s.Record(domain.Ref{Kind: "repo", ID: repoID}); ok {
					from.Dir = repo.StringProp("path")
				}
			}
		}
		if fRec, ok := filelist.Record(s, from, p.rows[i].file); ok {
			f.Focused, f.HasFocused = fRec, true
		}
	}
	return f
}
func (p *Page) Keep(s page.Snapshot) any {
	if p.ref.IsZero() {
		return nil
	}
	if p.held != nil { // it is not back there yet
		return p.held
	}
	return p.host.Keep(s, text("refKind", p.ref.Kind), text("refId", p.ref.ID), text("seen", p.seen.Format(time.RFC3339Nano)),
		value.Field{Name: "whole", Value: value.IntOf(p.whole)}, text("commit", p.want), text("file", p.file), text("back", p.back), flag("onlyNew", p.onlyNew))
}
func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	k := struct {
		RefKind, RefID, Seen, Commit, File, Back string
		Whole                                    int
		OnlyNew                                  bool
	}{Whole: -1}
	if !page.ReadKept(raw, &k) || k.RefID == "" {
		return
	}
	seen, _ := time.Parse(time.RFC3339Nano, k.Seen)
	p.ref, p.seen, p.whole, p.want, p.file, p.back, p.onlyNew, p.held = domain.Ref{Kind: k.RefKind, ID: k.RefID}, seen, k.Whole, k.Commit, k.File, k.Back, k.OnlyNew, slices.Clone(raw)
	if rec, ok := s.Record(p.ref); ok {
		p.oneKey = rec.StringProp("url")
	}
}
func buildDiffs(in map[string]domain.FileDiff) map[string]*filelist.DiffView {
	out := make(map[string]*filelist.DiffView, len(in))
	for path, d := range in {
		out[path] = &filelist.DiffView{}
		out[path].Show(d, nil)
	}
	return out
}
func (p *Page) focusDiff(s page.Snapshot) bool {
	p.host.Refresh(s)
	if p.jump && p.host.Focus("diffhead:0") {
		p.jump = false
		return true
	}
	return false
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.OpenRecord:
		if !in.Restore && in.Ref != p.ref {
			*p = Page{host: p.host, ruler: p.ruler, ref: in.Ref, whole: -1, width: p.width}
			p.host.Reset()
			if rec, ok := s.Record(p.ref); ok {
				p.seen, p.oneKey = domain.PullTime(rec, "seenAt"), rec.StringProp("url")
				return []page.Effect{page.Patch{Ref: p.ref, Props: map[string]any{"seenAt": s.Now().UTC().Format(time.RFC3339)}}}, true
			}
		}
		return nil, true
	case page.ShowPull:
		if strings.Contains(in.Key, "#") {
			p.commit, p.cmtDiffs = in, buildDiffs(in.Diffs)
		} else {
			p.one, p.oneKey, p.oneDiffs = in, in.Key, buildDiffs(in.Diffs)
		}
		p.focusDiff(s)
		if p.held != nil && p.one.Known && (p.want == "" || p.commit.Key == p.oneKey+"#"+p.want) {
			p.host.Resume(p.held, s)
			p.held = nil
		}
		return nil, true
	case page.Select:
		p.held = nil
	case page.Command:
		p.held = nil
		return p.command(in, s), true
	}
	return nil, false
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "read":
		p.fresh++
		return []page.Effect{page.Status{Text: "Asked the reader to read this pull request again"}}
	case "new":
		if _, fresh := p.commits(); fresh == 0 {
			return []page.Effect{page.Status{Text: "No commit is new since you looked last"}}
		}
		p.onlyNew = !p.onlyNew
		p.host.Reset()
		return nil
	case "back", "esc":
		if p.back != "" {
			k := p.back
			p.back = ""
			p.host.Focus(k)
			return nil
		}
		return []page.Effect{page.Back{Else: p.ref}}
	}
	i, ok := p.host.Current()
	if in.Name != "open" || !ok || i >= len(p.rows) {
		return nil
	}
	switch r := p.rows[i]; r.kind {
	case "file", "commit":
		p.file, p.want, p.back, p.jump = pick(r.kind == "file", r.file.Path, ""), pick(r.kind == "commit", r.commit.Hash, ""), r.key, true
		if !p.focusDiff(s) && r.kind == "commit" {
			return []page.Effect{page.Status{Text: "Reading the files of commit " + r.commit.Short() + "…"}}
		}
	case "check":
		if link := strings.TrimSpace(r.check.URL); strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "http://") {
			return []page.Effect{page.Run{Action: OpenLink, Args: map[string]any{"url": link}}}
		}
		return []page.Effect{page.Status{Text: domain.OthersText(r.check.Name) + ": " + r.check.State + " · GitHub gives no page for this check"}}
	case "comment":
		if p.whole == r.line {
			p.whole = -1
		} else if p.whole = r.line; strings.TrimSpace(r.comment.Text) == "" {
			return []page.Effect{page.Status{Text: "This one has no text"}}
		}
	}
	return nil
}
func (p *Page) commits() (list domain.CommitList, fresh int) {
	list = p.one.Detail.Commits
	list.Commits = slices.Clone(list.Commits)
	for i := range list.Commits {
		list.Commits[i].New = !p.seen.IsZero() && list.Commits[i].At.After(p.seen)
		fresh += pick(list.Commits[i].New, 1, 0)
	}
	if p.onlyNew && fresh > 0 {
		list = list.Only(func(c domain.Commit) bool { return c.New })
	}
	return list, fresh
}
func (p *Page) bottom() (string, []domain.ChangedFile, map[string]*filelist.DiffView) {
	if p.want != "" {
		ready := p.commit.Key == p.oneKey+"#"+p.want
		return "commit " + p.want[:min(7, len(p.want))], pick(ready, p.commit.Detail.Files.Files, nil), pick(ready, p.cmtDiffs, nil)
	}
	if i := slices.IndexFunc(p.one.Detail.Files.Files, func(f domain.ChangedFile) bool { return f.Path == p.file }); i >= 0 {
		return "", []domain.ChangedFile{p.one.Detail.Files.Files[i]}, p.oneDiffs
	}
	return "", nil, nil
}
func matchesPullRow(r row, match domain.FilterMatcher, query string) bool {
	switch r.kind {
	case "file", "diffhead":
		return searchbox.Matches(match, query, r.file.Path)
	case "commit":
		return searchbox.Matches(match, query, r.commit.Subject, r.commit.Short(), r.commit.Hash, r.commit.Author)
	case "check":
		return searchbox.Matches(match, query, r.check.Name, r.check.State, r.check.Note)
	case "comment":
		return searchbox.Matches(match, query, r.comment.Who, r.comment.Path, r.comment.State, r.comment.Kind, r.comment.Text)
	default:
		return true
	}
}

func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	var found []int
	for i, r := range p.rows {
		if matchesPullRow(r, match, query) {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	rec, ok := s.Record(p.ref)
	if !ok {
		p.rows = nil
		return declarative.Reading{Values: func() []value.Field { return []value.Field{flag("missing", true)} }}
	}
	d, now, diffHint := p.one.Detail, s.Now(), ""
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	match := domain.CompileFilterMode(searchbox.Mode(s, "*"), query)
	filtering := !match.IsEmpty()
	var rows []row
	var lines []declarative.Line
	if p.one.Known {
		add := func(r row, sec, head, note, nTone string, hasCols, expanded bool, h int, words []declarative.Word) {
			rows = append(rows, r)
			lines = append(lines, declarative.Line{Key: r.key, Section: sec, Heading: true, Height: h, Values: func() []value.Field {
				return []value.Field{text("kind", r.kind), flag("isDiff", r.kind == "diff"), flag("hasCols", hasCols), flag("expanded", expanded),
					sectionWords("sectionHead", head), declarative.Words("lineText", words...), toned("note", note, cmp.Or(nTone, "muted"))}
			}})
		}
		leftOut := func(xs []string) string { return pick(len(xs) > 0, "   shown: "+strings.Join(xs, " · "), "") }
		fHead := "FILES  " + strconv.Itoa(d.Files.Count) + "  " + d.Files.LinesText() + leftOut(d.Files.LeftOut)
		for i, f := range d.Files.Files {
			r := row{key: fmt.Sprintf("file:%d:%s", i, f.Path), kind: "file", file: f}
			if filtering && !matchesPullRow(r, match, query) {
				continue
			}
			add(r, "files", fHead, "", "", false, false, 1, nil)
		}
		commits, fresh := p.commits()
		cHead := pick(p.onlyNew && fresh > 0, fmt.Sprintf("COMMITS  %d new since you looked   N shows all %d", fresh, d.Commits.Count),
			"COMMITS  "+strconv.Itoa(commits.Count)+pick(fresh > 0, fmt.Sprintf("   ● %d new since you looked   N shows only those", fresh), "")) + leftOut(commits.LeftOut)
		shownCommits := 0
		for _, c := range commits.Commits {
			r := row{key: "commit:" + c.Hash, kind: "commit", commit: c}
			if filtering && !matchesPullRow(r, match, query) {
				continue
			}
			add(r, "commits", cHead, "", "", shownCommits == 0, false, pick(shownCommits == 0, 2, 1), nil)
			shownCommits++
		}
		failed, running := 0, 0
		for _, c := range d.Checks {
			failed += pick(c.State == domain.CheckFailed, 1, 0)
			running += pick(c.State == domain.CheckRunning, 1, 0)
		}
		kHead := "CHECKS  " + strconv.Itoa(len(d.Checks)) + pick(failed > 0, fmt.Sprintf("   %d failed", failed), "") + pick(running > 0, fmt.Sprintf("   %d still run", running), "")
		for _, wantFail := range []bool{true, false} {
			for i, c := range d.Checks {
				if (c.State == domain.CheckFailed) == wantFail {
					r := row{key: fmt.Sprintf("check:%d:%s", i, c.Name), kind: "check", check: c}
					if filtering && !matchesPullRow(r, match, query) {
						continue
					}
					add(r, "checks", kHead, "", "", false, false, 1, checkWords(c))
				}
			}
		}
		open := 0
		for _, c := range d.Comments {
			open += pick(c.Kind == "line" && !c.Resolved, 1, 0)
		}
		mHead := "COMMENTS  " + strconv.Itoa(len(d.Comments)) + pick(open > 0, fmt.Sprintf("   %d on lines are open", open), "")
		for i, c := range d.Comments {
			r := row{key: fmt.Sprintf("comment:%d", i), kind: "comment", comment: c, line: i}
			if filtering && !matchesPullRow(r, match, query) {
				continue
			}
			note, nTone, h := domain.OthersText(c.Text), "dim", pick(domain.OthersText(c.Text) != "", 2, 1)
			if i == p.whole {
				w, _ := p.host.Size()
				wrapped := wholeText(c.Text, cmp.Or(w, p.width)-10) // narrower than its box, which breaks no line again
				note, nTone, h = strings.Join(wrapped, "\n"), "text", 1+len(wrapped)
			}
			add(r, "comments", mHead, note, nTone, false, i == p.whole, h, commentWords(c, now))
		}
		what, changed, diffs := p.bottom()
		if diffs == nil {
			diffHint = pick(what != "", "DIFF  "+what+"   its files are being read…", "DIFF   enter on a file or a commit shows its changes here")
		} else {
			dHead := "DIFF  " + cmp.Or(what, "one file") + "   esc goes back to the row"
			for fi, f := range changed {
				v := diffs[f.Path]
				dhWords := []declarative.Word{{Text: filelist.EndOf(f.Path, max(10, p.width-24)), Tone: "text", Bold: true}, {Text: "  " + domain.LinesText(f.Added, f.Removed), Tone: "dim"}}
				emptyNote := ""
				if v == nil || v.Lines() == 0 {
					emptyNote = "GitHub gives no lines for this file"
					if v != nil {
						emptyNote = cmp.Or(v.Note(), emptyNote)
					}
				}
				add(row{key: fmt.Sprintf("diffhead:%d", fi), kind: "diffhead", file: f}, "diff", dHead, emptyNote, "muted", false, false, pick(emptyNote != "", 2, 1), dhWords)
				for li := 0; v != nil && li < v.Lines(); li++ {
					note := pick(li == v.Lines()-1, v.Note(), "")
					add(row{key: fmt.Sprintf("diff:%d:%d", fi, li), kind: "diff", view: v, line: li}, "diff", dHead, note, "muted", false, false, pick(note != "", 2, 1), nil)
				}
			}
		}
	}
	p.rows = rows
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.headValues(s, rec, diffHint) }}
}

func (p *Page) headValues(s page.Snapshot, rec domain.Record, diffHint string) []value.Field {
	size, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsSizesSetting})
	need := domain.PullNeedOf(rec, domain.PullSizes(size.StringProp("value")))
	nonEmpty := func(xs ...string) []string { return slices.DeleteFunc(xs, func(v string) bool { return v == "" }) }
	stands := nonEmpty(cmp.Or(need.Why, rec.StringProp("status")), domain.OthersText(need.Detail),
		pick(!need.Mine, "by "+domain.OthersText(rec.StringProp("author")), ""),
		domain.OthersText(rec.StringProp("branch"))+" → "+domain.OthersText(rec.StringProp("base")), need.SizeTag+" "+need.Size, "as "+rec.StringProp("account"))
	task := s.TaskTitle(rec.StringProp("taskId"))
	links := nonEmpty("o opens "+domain.OthersText(rec.StringProp("url")), pick(task != "", "task: "+task, ""), pick(rec.StringProp("worktreeId") != "", "worktree: "+rec.StringProp("worktreeId"), ""))
	in, now := p.one, s.Now()
	readText, readTone := "", "muted"
	switch {
	case in.Error != "":
		readText, readTone = "Could not read it"+pick(in.Known, " again: "+in.Error+". Showing what was read "+domain.Since(in.At, now)+" ago", ": "+in.Error)+".   R reads again", "crimson"
	case in.Asked:
		readText = "Reading it from GitHub…"
	case in.Known:
		readText = strings.Replace(page.JoinHints(
			"Read "+domain.Since(in.At, now)+" ago",
			"only read, nothing is sent",
			page.Hint("reads again", page.CommandKey(s, "pull", "read", 0, "R")),
			page.Hint("approve asks first", page.ActionKeyIn(s, "pr.approve", "minor.pr", "a")),
		), "Read now ago", "Read just now", 1)
	}
	end := page.DrawRightDots(p.ruler, 20, max(24, p.width-4), -1, rec, 0, render.Palette{}, s)
	return []value.Field{
		flag("missing", false), flag("known", in.Known),
		text("headTitle", domain.OthersText(rec.StringProp("repo"))+" #"+rec.StringProp("number")+"  "+domain.OthersText(rec.Title())),
		{Name: "dotsW", Value: value.IntOf(max(0, max(24, p.width-4)-end))},
		toned("headStands", strings.Join(stands, " · "), need.Tone), text("headLinks", strings.Join(links, "   ")),
		toned("headRead", readText, readTone), text("headBody", domain.OthersText(in.Detail.Text)), sectionWords("diffHint", diffHint),
	}
}

func sectionWords(field, raw string) value.Field {
	name, hint, _ := strings.Cut(raw, "   ")
	return pick(raw == "", text(field, ""), declarative.Words(field, declarative.Word{Text: name, Tone: "orange", Bold: true}, declarative.Word{Text: pick(hint != "", "   "+hint, ""), Tone: "muted"}))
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
func checkWords(c domain.PullCheck) []declarative.Word {
	sign := cmp.Or(map[string]string{domain.CheckFailed: "✗", domain.CheckRunning: "…", domain.CheckSkipped: "–"}[c.State], "✔")
	tone := cmp.Or(map[string]string{domain.CheckFailed: "crimson", domain.CheckRunning: "cyan", domain.CheckSkipped: "dim"}[c.State], "emerald")
	return []declarative.Word{{Text: sign + " ", Tone: tone, Bold: true}, {Text: domain.OthersText(c.Name), Tone: "text"}, {Text: "  " + c.State, Tone: tone}, {Text: pick(c.Note != "", " ("+c.Note+")", ""), Tone: "dim"}}
}
func commentWords(cm domain.PullComment, now time.Time) []declarative.Word {
	sign, tone := pick(cm.Resolved, "✔", "✎"), pick(cm.Resolved, "dim", "gold")
	out := []declarative.Word{{Text: sign + " ", Tone: tone, Bold: true}, {Text: domain.OthersText(cm.Who), Tone: "violet"}, {Text: "  " + domain.Since(cm.At, now), Tone: "dim"}}
	if cm.Kind == "line" {
		return append(out,
			declarative.Word{Text: "  " + domain.OthersText(cm.Path) + pick(cm.Line > 0, ":"+strconv.Itoa(cm.Line), ""), Tone: "cyan"},
			declarative.Word{Text: pick(cm.Replies > 0, "  "+strconv.Itoa(cm.Replies)+" more below it", ""), Tone: "dim"},
			declarative.Word{Text: pick(cm.Resolved, "  resolved", "  open"), Tone: tone})
	}
	return append(out, declarative.Word{Text: "  " + cmp.Or(cm.State, cm.Kind), Tone: pick(cm.State == "approved", "emerald", pick(cm.State != "", "orange", "dim"))})
}

package fable

import "strings"

// The rows of each show page, built from the links between the records.

func link(sec, glyph, gtone, text, note string, ref wref) lrow {
	return lrow{sec: sec, glyph: glyph, gtone: gtone, text: text, note: note, ref: ref}
}

// section names the first row of rows and returns them; an empty section says so.
func section(name string, side int, empty string, rows ...lrow) []lrow {
	if len(rows) == 0 {
		rows = []lrow{{text: empty}}
	}
	for i := range rows {
		rows[i].side = side
		rows[i].sec = ""
	}
	rows[0].sec = name
	return rows
}

func taskLink(w *world, title string) lrow {
	t := taskOf(w, title)
	if t == nil {
		return lrow{badge: "NO TASK", note: "nothing says what this is for"}
	}
	return link("", stateGlyph(t.status), t.status, t.title, strings.ReplaceAll(t.status, "_", " "), wref{"task", t.title})
}

func projectLink(w *world, name string) lrow {
	if name == "" {
		return lrow{badge: "NO PROJECT", note: "it gets one from its task"}
	}
	return link("", "◆", projectTone(w, name), name, "project", wref{"project", name})
}

func laneLink(l *wLane) lrow {
	return link("", stateGlyph(l.status), l.status, l.title, l.status, wref{"lane", l.title})
}

func paneLink(p *wPane) lrow {
	r := link("", stateGlyph(p.state), p.state, p.name, p.harness+" · "+p.doing, wref{"pane", p.name})
	r.right = ago(p.mins)
	return r
}

func treeLink(t *wTree) lrow {
	var marks []string
	if t.done {
		marks = append(marks, "✔ done")
	}
	if t.merged {
		marks = append(marks, "◆ "+mergedWhere(t))
	}
	if t.ahead > 0 {
		marks = append(marks, "↑"+itoa(t.ahead))
	}
	if len(t.files) > 0 {
		marks = append(marks, "~"+itoa(len(t.files)))
	}
	if !t.onDisk {
		marks = append(marks, "removed")
	}
	st := treeState(t)
	return link("", stateGlyph(st), st, t.branch, strings.Join(marks, " · "), wref{"tree", t.branch})
}

func reviewLink(r *wReview) lrow {
	return link("", reviewGlyph(r.state), reviewTone(r.state), r.title, reviewWord(r.state)+" · "+r.release, wref{"review", r.title})
}

func featureLink(path string) lrow {
	if path == "" {
		return lrow{text: "no feature tag", note: "add one on the Features page"}
	}
	return link("", "#", "violet", strings.ReplaceAll(path, "/", " › "), "feature", wref{"feature", path})
}

func reviewsWhere(w *world, keep func(*wReview) bool) []lrow {
	var out []lrow
	for _, r := range w.reviews {
		if keep(r) {
			out = append(out, reviewLink(r))
		}
	}
	return out
}

// treeRows is the worktree's page. full adds the rows a drawer has no room for.
func treeRows(w *world, t *wTree, full bool) []lrow {
	if t == nil {
		return nil
	}
	lanes := lanesOfTree(w, t.branch)
	purpose := []lrow{taskLink(w, t.task), projectLink(w, treeProject(w, t))}
	if len(lanes) > 0 {
		count := map[string]int{}
		var order, parts []string
		for _, l := range lanes {
			if count[l.status] == 0 {
				order = append(order, l.status)
			}
			count[l.status]++
		}
		for _, s := range order {
			parts = append(parts, itoa(count[s])+" "+s)
		}
		purpose = append(purpose, lrow{bars: laneStates(w, t.branch), note: plural(len(lanes), "lane") + ": " + strings.Join(parts, " · ")})
	}
	if full {
		for _, l := range lanes {
			purpose = append(purpose, laneLink(l))
		}
	}
	if p := paneOf(w, t.pane); p != nil {
		purpose = append(purpose, paneLink(p))
	} else {
		purpose = append(purpose, lrow{glyph: "○", text: "no pane is working here"})
	}
	rows := section("FOR", 0, "", purpose...)

	done := lrow{glyph: "○", text: "Work not done", note: "say so when it is finished", act: "done", key: "d"}
	if t.done {
		done = lrow{glyph: "✔", gtone: "emerald", text: "Work done", bold: true, note: agoWords(t.doneAgo) + " by " + t.doneBy, act: "done", key: "d"}
	}
	merged := lrow{glyph: "◇", text: "Not merged", note: plural(t.ahead, "commit") + " ahead of " + defaultInto(t), act: "merged", key: "m"}
	if t.behind > 0 {
		merged.note += " · " + itoa(t.behind) + " behind"
	}
	if t.merged {
		merged = lrow{glyph: "◆", gtone: "teal", text: "Merged into " + t.into, bold: true, note: agoWords(t.mergAgo) + " · in " + t.release, act: "merged", key: "m"}
	}
	disk := lrow{glyph: "▪", text: "On disk", note: t.path}
	if !t.onDisk {
		disk = lrow{glyph: "▫", text: "Removed from disk", note: "was at " + t.path}
	}
	rows = append(rows, section("STATE", 0, "", done, merged, disk)...)

	verb, why := treeNext(t)
	next := lrow{glyph: "▶", gtone: "cyan", text: verb, bold: true, note: why, act: "next", key: "n"}
	if verb == "" {
		next = lrow{glyph: "✔", gtone: "emerald", text: why}
	}
	rows = append(rows, section("NEXT", 0, "", next)...)

	if full {
		linked := []lrow{link("", "⑂", "cyan", t.repo, "repo", wref{"repo", t.repo}), featureLink(t.feature)}
		if t.release != "" && t.release != "next release" {
			linked = append(linked, link("", "◆", "teal", t.release, "release", wref{"release", t.release}))
		}
		linked = append(linked, reviewsWhere(w, func(r *wReview) bool { return r.tree == t.branch })...)
		rows = append(rows, section("LINKED", 0, "", linked...)...)
	}

	var commits, files []lrow
	limit := len(t.commits)
	if !full {
		limit = min(limit, 3)
	}
	for _, c := range t.commits[:limit] {
		commits = append(commits, lrow{glyph: "●", gtone: "cyan", text: c.title, right: "+" + itoa(c.add) + " −" + itoa(c.del) + "  " + ago(c.mins)})
	}
	for _, f := range t.files {
		g, tone := "~", "amber"
		switch f.state {
		case "added":
			g, tone = "+", "emerald"
		case "deleted":
			g, tone = "−", "rose"
		}
		row := lrow{glyph: g, gtone: tone, text: f.path, right: "+" + itoa(f.add) + " −" + itoa(f.del)}
		if full {
			row.act = "reset"
		}
		files = append(files, row)
	}
	rows = append(rows, section("COMMITS "+itoa(len(t.commits)), 1, "no commits of its own", commits...)...)
	rows = append(rows, section("CHANGED "+itoa(len(t.files)), 1, "nothing uncommitted", files...)...)
	if !full {
		return rows
	}
	history := historyOfTree(w, t.branch)
	return append(rows, section("HISTORY "+itoa(len(history)), 1, "nothing recorded here yet", history...)...)
}

func repoRows(w *world, r *wRepo) []lrow {
	if r == nil {
		return nil
	}
	trees := treesOfRepo(w, r.name)
	var wts, lanes, tasks, releases []lrow
	seen := map[string]bool{}
	for _, t := range trees {
		wts = append(wts, treeLink(t))
		for _, l := range lanesOfTree(w, t.branch) {
			if l.status != "done" && l.status != "merged" {
				lanes = append(lanes, laneLink(l))
			}
		}
		if task := taskOf(w, t.task); task != nil && task.status != "done" && !seen[task.title] {
			seen[task.title] = true
			tasks = append(tasks, taskLink(w, task.title))
		}
	}
	for i, rel := range r.releases {
		row := link("", "◆", "teal", rel.tag, rel.title, wref{"release", rel.tag})
		row.right, row.bold = ago(rel.mins), i == 0
		releases = append(releases, row)
	}
	rows := section("WORKTREES "+itoa(len(trees)), 0, "no worktrees", wts...)
	rows = append(rows, section("LANES "+itoa(len(lanes)), 0, "no open lanes", lanes...)...)
	rows = append(rows, section("TASKS "+itoa(len(tasks)), 0, "no open tasks", tasks...)...)
	rows = append(rows, section("PROJECT", 1, "", projectLink(w, r.project))...)
	remote := "no remote: this repo is local only"
	if r.remote != "" {
		remote = r.remote + " · fetched " + agoWords(r.synced) + ""
	}
	rows = append(rows, section("DEFAULT", 1, "", lrow{glyph: "⑂", gtone: "cyan", text: r.branch, bold: true, note: remote})...)
	return append(rows, section("RELEASES "+itoa(len(r.releases)), 1, "no release yet", releases...)...)
}

// recordRows is the plain page of any other record: what it is, and what it links to.
func recordRows(w *world, r wref) []lrow {
	var rows []lrow
	add := func(name, empty string, more ...lrow) { rows = append(rows, section(name, 0, empty, more...)...) }
	treesWhere := func(keep func(*wTree) bool) []lrow {
		var out []lrow
		for _, t := range w.trees {
			if keep(t) {
				out = append(out, treeLink(t))
			}
		}
		return out
	}
	tasksWhere := func(keep func(*wTask) bool) []lrow {
		var out []lrow
		for _, t := range w.tasks {
			if keep(t) {
				out = append(out, taskLink(w, t.title))
			}
		}
		return out
	}
	switch r.kind {
	case "task":
		t := taskOf(w, r.id)
		if t == nil {
			break
		}
		add("STATUS", "", lrow{glyph: stateGlyph(t.status), gtone: t.status, text: strings.ReplaceAll(t.status, "_", " "), bold: true})
		add("PROJECT", "", projectLink(w, t.project))
		add("FEATURE", "", featureLink(t.feature))
		add("WORKTREES", "no worktree yet", treesWhere(func(x *wTree) bool { return x.task == t.title })...)
		var lanes, panes []lrow
		for _, l := range w.lanes {
			if l.task == t.title {
				lanes = append(lanes, laneLink(l))
			}
		}
		for _, p := range w.panes {
			if x := treeOf(w, p.tree); x != nil && x.task == t.title {
				panes = append(panes, paneLink(p))
			}
		}
		add("LANES", "no lanes", lanes...)
		add("PANES", "no pane is working on it", panes...)
		add("REVIEWS", "no review entry", reviewsWhere(w, func(x *wReview) bool { return x.task == t.title })...)
	case "lane":
		for _, l := range w.lanes {
			if l.title != r.id {
				continue
			}
			add("STATUS", "", lrow{glyph: stateGlyph(l.status), gtone: l.status, text: l.status, bold: true})
			add("TASK", "", taskLink(w, l.task))
			add("WORKTREE", "no worktree", treesWhere(func(x *wTree) bool { return x.branch == l.tree })...)
		}
	case "pane":
		p := paneOf(w, r.id)
		if p == nil {
			break
		}
		add("STATE", "", lrow{glyph: stateGlyph(p.state), gtone: p.state, text: strings.ReplaceAll(p.state, "_", " "), bold: true, note: p.doing})
		add("HARNESS", "", lrow{text: p.harness, note: "running " + ago(p.mins)})
		add("WORKTREE", "no worktree", treesWhere(func(x *wTree) bool { return x.branch == p.tree })...)
		if x := treeOf(w, p.tree); x != nil {
			add("TASK", "", taskLink(w, x.task))
		}
	case "project":
		var repos []lrow
		for _, rp := range w.repos {
			if rp.project == r.id {
				repos = append(repos, link("", "⑂", "cyan", rp.name, rp.path, wref{"repo", rp.name}))
			}
		}
		add("REPOS", "no repo", repos...)
		add("TASKS", "no tasks", tasksWhere(func(x *wTask) bool { return x.project == r.id })...)
	case "release":
		for _, rp := range w.repos {
			for _, rel := range rp.releases {
				if rel.tag == r.id {
					add("CHANGE", "", lrow{text: rel.title, bold: true, right: agoWords(rel.mins) + ""})
					add("REPO", "", link("", "⑂", "cyan", rp.name, rp.path, wref{"repo", rp.name}))
				}
			}
		}
		add("WORKTREES", "none carried by it", treesWhere(func(x *wTree) bool { return x.release == r.id })...)
		add("REVIEWS", "no review entry", reviewsWhere(w, func(x *wReview) bool { return x.release == r.id })...)
	case "review":
		for _, x := range w.reviews {
			if x.title != r.id {
				continue
			}
			add("STATE", "", lrow{glyph: reviewGlyph(x.state), gtone: reviewTone(x.state), text: reviewWord(x.state), bold: true, note: x.expect})
			add("RELEASE", "", link("", "◆", "teal", x.release, "release", wref{"release", x.release}))
			add("FEATURE", "", featureLink(x.feature))
			add("TASK", "", taskLink(w, x.task))
			add("WORKTREE", "no worktree", treesWhere(func(t *wTree) bool { return t.branch == x.tree })...)
		}
	case "feature":
		under := func(path string) bool { return path == r.id || strings.HasPrefix(path, r.id+"/") }
		if i := strings.LastIndex(r.id, "/"); i > 0 {
			add("PARENT", "", featureLink(r.id[:i]))
		}
		add("TASKS", "no tasks", tasksWhere(func(x *wTask) bool { return under(x.feature) })...)
		add("REVIEWS", "no review entry", reviewsWhere(w, func(x *wReview) bool { return under(x.feature) })...)
		add("WORKTREES", "no worktree", treesWhere(func(x *wTree) bool { return under(x.feature) })...)
	}
	if len(rows) == 0 {
		rows = []lrow{{text: "This record is gone."}}
	}
	return rows
}

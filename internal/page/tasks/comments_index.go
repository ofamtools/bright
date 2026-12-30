package tasks

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	edgeCommentOn       = "comment_on"
	edgeReplyTo         = "reply_to"
	edgeDirectComment   = "direct_comment"
	edgeThreadedComment = "threaded_comment"
)

// taskCommentSummary aggregates direct and threaded/indirect comments for one task.
type taskCommentSummary struct {
	directCount   int
	threadedCount int
	totalCount    int
	unreadCount   int
	hasUnread     bool
}

// tasksCommentGutterEnabled reports whether the universal comment noun glyph & unread
// indicator renders in task gutters (opt-out via `ui.tasks_comment_gutter`).
func tasksCommentGutterEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_comment_gutter", true)
}

// buildCommentIndex resolves both direct task comments and threaded/indirect comments
// (replies to comments or comments on items linked to a task) and computes aggregate
// comment counts and unread status per task.
func buildCommentIndex(s page.Snapshot, groups map[string]hubGroups) (map[string]taskCommentSummary, map[string][]domain.Record) {
	if rc, ok := s.(page.RecordCounter); ok && rc.RecordCount("comment") == 0 {
		return nil, nil
	}
	comments := s.Find("comment", "")
	if len(comments) == 0 {
		return nil, nil
	}

	commentByID := make(map[string]domain.Record, len(comments))
	for _, c := range comments {
		commentByID[c.ID] = c
	}

	// Build reverse lookup: record ref -> task IDs (from hub groups + explicit relations).
	refTasks := map[domain.Ref]map[string]bool{}
	addRefTask := func(ref domain.Ref, tid string) {
		tid = strings.TrimSpace(tid)
		if ref.IsZero() || tid == "" {
			return
		}
		if refTasks[ref] == nil {
			refTasks[ref] = map[string]bool{}
		}
		refTasks[ref][tid] = true
	}
	for tid, g := range groups {
		for gi := range g {
			for _, r := range g[gi] {
				addRefTask(r.Ref(), tid)
			}
		}
	}

	// Scan relations for comment edges and parent comment edges.
	directEdges := map[string]map[string]bool{}
	linkEdges := map[string]map[string]bool{} // links that do not say whether they are direct
	threadedEdges := map[string]map[string]bool{}
	commentTargets := map[string][]domain.Ref{}
	parentComments := map[string][]string{}

	addMapSet := func(m map[string]map[string]bool, k, v string) {
		if k == "" || v == "" {
			return
		}
		if m[k] == nil {
			m[k] = map[string]bool{}
		}
		m[k][v] = true
	}

	for _, rel := range s.Relations("") {
		from := rel.From
		to := rel.To
		if from.Kind == "task" && to.Kind != "comment" {
			addRefTask(to, from.ID)
		} else if to.Kind == "task" && from.Kind != "comment" {
			addRefTask(from, to.ID)
		}
		if from.Kind != "comment" && to.Kind != "comment" {
			continue
		}
		switch rel.Edge {
		case edgeDirectComment:
			if from.Kind == "comment" && to.Kind == "task" {
				addMapSet(directEdges, from.ID, to.ID)
			}
		case edgeThreadedComment:
			if from.Kind == "comment" && to.Kind == "task" {
				addMapSet(threadedEdges, from.ID, to.ID)
			}
		case edgeReplyTo:
			if from.Kind == "comment" && to.Kind == "comment" {
				parentComments[from.ID] = append(parentComments[from.ID], to.ID)
			}
		case edgeCommentOn:
			if from.Kind == "comment" {
				if to.Kind == "task" {
					addMapSet(linkEdges, from.ID, to.ID)
				} else {
					commentTargets[from.ID] = append(commentTargets[from.ID], to)
				}
			}
		default:
			if from.Kind == "comment" && to.Kind == "task" {
				addMapSet(linkEdges, from.ID, to.ID)
			} else if to.Kind == "comment" && from.Kind == "task" {
				addMapSet(linkEdges, to.ID, from.ID)
			}
		}
	}

	// Resolve tasks for each comment (memoized with cycle guard for reply chains).
	type resolved struct {
		direct   map[string]bool
		threaded map[string]bool
	}
	memo := map[string]resolved{}
	visiting := map[string]bool{}

	var resolve func(cid string) resolved
	resolve = func(cid string) resolved {
		if r, ok := memo[cid]; ok {
			return r
		}
		if visiting[cid] {
			return resolved{}
		}
		visiting[cid] = true
		defer delete(visiting, cid)

		r := resolved{direct: map[string]bool{}, threaded: map[string]bool{}}
		c, ok := commentByID[cid]
		if !ok {
			memo[cid] = r
			return r
		}
		scope := strings.ToLower(strings.TrimSpace(c.StringProp("relationScope")))
		tk := strings.TrimSpace(c.StringProp("targetKind"))
		tid := strings.TrimSpace(c.StringProp("targetId"))
		taskProp := strings.TrimSpace(c.StringProp("taskId"))
		parentID := strings.TrimSpace(c.StringProp("parentCommentId"))

		// A reply, or a comment on something else than a task, reaches its tasks as threaded.
		reply := scope == "threaded" || parentID != "" || len(parentComments[cid]) > 0
		linked := r.direct
		if reply || (tk != "" && tk != "task") {
			linked = r.threaded
		}
		for t := range directEdges[cid] {
			r.direct[t] = true
		}
		for t := range linkEdges[cid] {
			linked[t] = true
		}
		for t := range threadedEdges[cid] {
			r.threaded[t] = true
		}
		if tk == "task" && tid != "" {
			linked[tid] = true
		}
		if taskProp != "" {
			linked[taskProp] = true
		}
		// Resolve comments targeting any non-task record (document, pr, lane, pane, etc.).
		targets := append([]domain.Ref(nil), commentTargets[cid]...)
		if tk != "" && tid != "" && tk != "task" {
			targets = append(targets, domain.Ref{Kind: tk, ID: tid})
		}
		for _, target := range targets {
			if target.Kind == "comment" {
				pr := resolve(target.ID)
				for t := range pr.direct {
					r.threaded[t] = true
				}
				for t := range pr.threaded {
					r.threaded[t] = true
				}
				continue
			}
			for t := range refTasks[target] {
				r.threaded[t] = true
			}
			for _, lt := range s.LinkedTasks(target) {
				if lt = strings.TrimSpace(lt); lt != "" {
					r.threaded[lt] = true
				}
			}
			if rec, found := s.Record(target); found {
				if rt := strings.TrimSpace(rec.StringProp("taskId")); rt != "" {
					r.threaded[rt] = true
				}
			}
		}
		// Resolve reply chains (parentCommentId + reply_to edges).
		parents := append([]string(nil), parentComments[cid]...)
		if parentID != "" {
			parents = append(parents, parentID)
		}
		for _, pid := range parents {
			pr := resolve(pid)
			for t := range pr.direct {
				r.threaded[t] = true
			}
			for t := range pr.threaded {
				r.threaded[t] = true
			}
		}
		// A comment already counted as direct on a task isn't double-counted as threaded on that same task.
		for t := range r.direct {
			delete(r.threaded, t)
		}
		memo[cid] = r
		return r
	}

	summaries := map[string]taskCommentSummary{}
	byTask := map[string][]domain.Record{}
	for _, c := range comments {
		res := resolve(c.ID)
		unread := c.BoolProp("unread")
		for t := range res.direct {
			sum := summaries[t]
			sum.directCount++
			sum.totalCount++
			if unread {
				sum.unreadCount++
				sum.hasUnread = true
			}
			summaries[t] = sum
			byTask[t] = append(byTask[t], c)
		}
		for t := range res.threaded {
			sum := summaries[t]
			sum.threadedCount++
			sum.totalCount++
			if unread {
				sum.unreadCount++
				sum.hasUnread = true
			}
			summaries[t] = sum
			byTask[t] = append(byTask[t], c)
		}
	}
	return summaries, byTask
}

// commentGutterBadge computes the rendered gutter glyph and color for a task's comments
// using the `comment` noun's schema icon and coloring it by aggregate unread status.
func commentGutterBadge(cs taskCommentSummary, s page.Snapshot, pal render.Palette) (text, glyph, colorTok string, fg vt.Color, attr vt.Attr, ok bool) {
	if cs.totalCount <= 0 {
		return "", "", "", vt.ColorDefault, 0, false
	}
	icon, colName := s.Style("comment")
	glyph = cmp.Or(strings.TrimSpace(icon), "❞")
	if cs.hasUnread {
		fg = nonFocusGutterColor(pal.Amber, pal)
		colorTok = "amber"
		attr = vt.AttrBold
	} else {
		base := pal.Muted
		if strings.TrimSpace(colName) != "" {
			if c := pal.SemanticColor(colName); !c.IsDefault() && c != pal.Focus && c != pal.FocusBg {
				base = pal.TextDim
			}
		}
		fg = nonFocusGutterColor(base, pal)
		colorTok = "muted"
		attr = 0
	}
	if cs.totalCount > 1 {
		text = fmt.Sprintf("%s%d", glyph, cs.totalCount)
	} else {
		text = glyph
	}
	return text, glyph, colorTok, fg, attr, true
}

func commentSummaryMeaning(cs taskCommentSummary) string {
	if cs.hasUnread {
		return fmt.Sprintf("%d comment(s) (%d unread · %d direct, %d threaded)", cs.totalCount, cs.unreadCount, cs.directCount, cs.threadedCount)
	}
	return fmt.Sprintf("%d comment(s) (all read · %d direct, %d threaded)", cs.totalCount, cs.directCount, cs.threadedCount)
}

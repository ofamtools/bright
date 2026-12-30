// Package sections builds top-section badges, broken-out Documents & Links rows,
// and shared collapsible-list helpers for the By pane overview.
package sections

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	AllDotBadgesSetting = "ui.by_pane_all_dot_badges"
	BadgeSectionSetting = "ui.by_pane_badge_section"
	DefaultBadgeSetting = "ui.by_pane_default_badge"
	DocRowsSetting      = "ui.by_pane_doc_rows"
	UnreadBadgeSetting  = "ui.by_pane_unread_badge"
	TopicsBadgeKind     = "topics"
	UnreadBadgeKind     = "unread"
	MoreTasks           = "+tasks"
	MoreLanes           = "+lanes"
	MoreDocs            = "+docs"
)

// CachedExtraKinds are extra artifact kinds guaranteed to exist in the shell's cached lists.
var CachedExtraKinds = []string{"link", "snippet", "page", "context", "video", "file", "checklist", "comment", "slack_message"}

// Caps is how many rows each collapsible section shows at most.
type Caps struct{ Tasks, Lanes, Docs, Topics, Facts int }

// Roomy is what each section shows while vertical space is plentiful.
var Roomy = Caps{2, 3, 3, 5, 5}

// ShrinkLadder progressively trims section caps so Conversation always stays visible at the bottom.
var ShrinkLadder = []Caps{{2, 3, 2, 3, 3}, {2, 2, 2, 3, 3}, {1, 2, 2, 3, 3}, {1, 2, 2, 2, 3}, {1, 1, 1, 2, 2}, {1, 1, 1, 1, 1}}

// OwnerIndex holds records grouped by paneId and taskId.
type OwnerIndex struct{ ByPane, ByTask map[string][]domain.Record }

// ByOwner indexes records by both paneId and taskId in one pass.
func ByOwner(recs iter.Seq[domain.Record]) OwnerIndex {
	out := OwnerIndex{ByPane: map[string][]domain.Record{}, ByTask: map[string][]domain.Record{}}
	for rec := range recs {
		paneID := cmp.Or(rec.StringProp("paneId"), rec.StringProp("authorPaneId"))
		if paneID != "" {
			out.ByPane[paneID] = append(out.ByPane[paneID], rec)
		}
		if rec.StringProp("targetKind") == "pane" {
			if targetID := rec.StringProp("targetId"); targetID != "" && targetID != paneID {
				out.ByPane[targetID] = append(out.ByPane[targetID], rec)
			}
		}
		if id := rec.StringProp("taskId"); id != "" {
			out.ByTask[id] = append(out.ByTask[id], rec)
		}
	}
	return out
}

// PaneInput carries pane context and cached record maps used to build badges and doc rows.
type PaneInput struct {
	Pane                                                 domain.Record
	TaskID                                               string
	Waiting, TopicCount                                  int
	Worktree                                             domain.Record
	Turns, Questions, Documents, PRs, Services           []domain.Record
	ExtraByPane, ExtraByTask                             map[string]map[string][]domain.Record
	Relations                                            []domain.Relation
	AllDotBadges, BadgeSection, IncludeCode, UnreadBadge bool
}

// Listed returns visible row keys of a collapsible list plus the count of hidden items.
func Listed(ids []string, more, activeMore string, most int, focus, must string) (rows []string, rest int) {
	n := len(ids)
	if n <= most+1 && activeMore != more {
		return ids, 0
	}
	if activeMore == more {
		at := max(0, slices.Index(ids, focus))
		if focus == more {
			at = n - 1
		}
		from := max(0, min(at-most/2, n-most))
		return append(slices.Clone(ids[from:min(n, from+most)]), more), 0
	}
	rows = slices.Clone(ids[:most])
	if must != "" && slices.Contains(ids, must) && !slices.Contains(rows, must) {
		rows[most-1] = must
	}
	return append(rows, more), n - most
}

// Steps returns every focusable key of a collapsible list, including off-screen rows when expanded.
func Steps(ids, shown []string, more, activeMore string) []string {
	if activeMore == more {
		return append(slices.Clone(ids), more)
	}
	return shown
}

func MoreText(rest int) string {
	if rest == 0 {
		return "− show fewer"
	}
	return fmt.Sprintf("+ %d more", rest)
}

func Plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "y") && len(word) >= 2 && !strings.ContainsRune("aeiou", rune(word[len(word)-2])) {
		return fmt.Sprintf("%d %sies", n, word[:len(word)-1])
	}
	return fmt.Sprintf("%d %ss", n, word)
}

var kindLabels = map[string]string{
	"pr": "PR", "service": "running service", "question": "decision", "decision": "decision",
	"code_file": "code file", "summary_report": "report", "slack_message": "Slack message", "checklist_item": "checklist item",
}

func kindWord(kind string) string {
	if word, ok := kindLabels[kind]; ok {
		return word
	}
	return strings.ReplaceAll(kind, "_", " ")
}

func PluralKind(n int, kind string) string { return Plural(n, kindWord(kind)) }

func OneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func QuestionGroups(qs []domain.Record) [][]domain.Record {
	at := map[string]int{}
	var out [][]domain.Record
	for _, q := range qs {
		key := cmp.Or(strings.TrimSpace(q.StringProp("batchId")), strings.TrimSpace(q.StringProp("groupId")), "task:"+q.StringProp("taskId"))
		i, ok := at[key]
		if !ok {
			i, at[key] = len(out), len(out)
			out = append(out, nil)
		}
		out[i] = append(out[i], q)
	}
	return out
}

func QuestionGroupTitle(q domain.Record) string {
	return cmp.Or(strings.TrimSpace(q.StringProp("batchTitle")), strings.TrimSpace(q.StringProp("groupTitle")), "Other questions")
}

// AgentFolder formats the pane metadata line (harness, model, turn count, parent) and shortened cwd.
func AgentFolder(s page.Snapshot, rec, worktree domain.Record, turns int) (agent, folder string) {
	parts := slices.DeleteFunc([]string{strings.TrimSpace(rec.StringProp("harness")), strings.TrimSpace(rec.StringProp("model"))}, func(v string) bool { return v == "" })
	if turns > 0 {
		parts = append(parts, Plural(turns, "turn"))
	}
	if pid := strings.TrimSpace(rec.StringProp("parentId")); pid != "" {
		if par, ok := s.Record(domain.Ref{Kind: "pane", ID: pid}); ok {
			parts = append(parts, "parent: "+cmp.Or(strings.TrimSpace(par.StringProp("title")), par.StringProp("harness"), "pane"))
		} else if title := strings.TrimSpace(s.PaneTitle(pid)); title != "" && title != pid {
			parts = append(parts, "parent: "+title)
		}
	}
	return strings.Join(parts, " · "), domain.ShortCwd(cmp.Or(strings.TrimSpace(rec.StringProp("cwd")), strings.TrimSpace(worktree.StringProp("path"))))
}

func relatedRecords(s page.Snapshot, in PaneInput) []domain.Record {
	if s == nil || in.Pane.ID == "" {
		return nil
	}
	var out []domain.Record
	seen := map[domain.Ref]bool{in.Pane.Ref(): true}
	add := func(rec domain.Record) {
		if rec.Kind == "" || rec.ID == "" || rec.BoolProp("archived") || seen[rec.Ref()] {
			return
		}
		seen[rec.Ref()] = true
		out = append(out, rec)
	}
	for _, rec := range s.Artifacts(in.Pane.ID, in.TaskID) {
		add(rec)
	}
	dots, _ := s.Dots(in.Pane)
	for _, dot := range dots {
		if dot.Ref.Kind == "" || dot.Ref.ID == "" || seen[dot.Ref] {
			continue
		}
		if rec, ok := s.Record(dot.Ref); ok {
			add(rec)
		} else {
			add(domain.Record{Kind: dot.Ref.Kind, ID: dot.Ref.ID, Props: map[string]any{"title": cmp.Or(strings.TrimSpace(dot.Label), dot.Ref.ID), "status": dot.Status}})
		}
	}
	paneRef, taskRef := in.Pane.Ref(), domain.Ref{Kind: "task", ID: in.TaskID}
	for _, rel := range in.Relations {
		other := domain.Ref{}
		switch {
		case rel.From == paneRef:
			other = rel.To
		case rel.To == paneRef:
			other = rel.From
		case in.TaskID != "" && rel.From == taskRef:
			other = rel.To
		case in.TaskID != "" && rel.To == taskRef:
			other = rel.From
		}
		if other.Kind != "" && other.ID != "" && !seen[other] {
			if rec, ok := s.Record(other); ok {
				add(rec)
			}
		}
	}
	return out
}

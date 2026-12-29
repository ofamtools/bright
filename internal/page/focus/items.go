package focus

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dispatched"
)

const (
	services  = "RUNNING SERVICES"
	input     = "NEEDS YOUR INPUT"
	prompts   = "RECENT PROMPTS"
	tasks     = "RECENT TASKS"
	panes     = "LIVE PANES"
	artifacts = "ARTIFACTS & CONTEXT"

	reports = "STATUS UPDATES · " // and the project

	recent = 4 // rows of each RECENT section
)

// item is one row, under the heading of its section.
type item struct {
	section, project, task string
	record                 domain.Record
}

// startsTask tells whether a task heading comes before row i.
func startsTask(all []item, i int, first bool) bool {
	return all[i].record.Kind == "summary_report" &&
		(first || all[i].task != all[i-1].task || all[i].section != all[i-1].section)
}

// height is the lines of row i with its headings.
func height(all []item, i int, first bool) int {
	h := 1
	if first || all[i].section != all[i-1].section {
		h += 3
	}
	if startsTask(all, i, first) {
		h++
	}
	return h
}

// items are the rows: the status updates by project and task, then the running services, then
// the recent work.
func items(f filter, s page.Snapshot) []item {
	ignored := ignoredSources(s)
	out := reportItems(f, ignored, s)
	if f != showRead && f != showIgnored {
		for _, svc := range domain.RunningServices(s.Records("service")) {
			out = append(out, item{section: services, record: svc})
		}
	}
	if f != showAll && (f != showUnread || len(out) > 0) {
		return out
	}

	for q := range page.Asks(s) {
		if domain.NeedsAnswer(q) && !ignored.has(q.Kind, q.ID) && !ignored.has("question", q.ID) {
			out = append(out, item{section: input, record: q})
		}
	}
	collapse := dispatched.Enabled(s)
	var disp dispatched.Index
	if collapse {
		disp = dispatched.Read(s)
	}
	out = appendRecent(out, prompts, "turn", s, nil)
	out = appendRecent(out, tasks, "task", s, func(r domain.Record) bool { return collapse && disp.IsSubtask(r.ID) })
	for p := range s.LivePanes() {
		if full, ok := s.Current(p.Ref()); ok {
			p = full
		}
		out = append(out, item{section: panes, record: p})
	}
	byKind := settingBool(s, "ui.artifacts_by_kind", true)
	artifactKinds := []struct {
		kind, section string
	}{
		{"document", "DOCUMENTS"},
		{"pr", "PULL REQUESTS"},
		{"snippet", "SNIPPETS"},
		{"link", "LINKS"},
		{"slack_message", "SLACK MESSAGES"},
		{"video", "VIDEOS"},
	}
	for _, ak := range artifactKinds {
		sec := artifacts
		if byKind {
			sec = ak.section
		}
		for r := range s.Records(ak.kind) {
			out = append(out, item{section: sec, record: r})
		}
	}
	return out
}

func appendRecent(out []item, section, kind string, s page.Snapshot, skip func(domain.Record) bool) []item {
	n := 0
	for r := range s.Records(kind) {
		if skip != nil && skip(r) {
			continue
		}
		if n == recent {
			break
		}
		out = append(out, item{section: section, record: r})
		n++
	}
	return out
}

func reportItems(f filter, ignored sources, s page.Snapshot) []item {
	var out []item
	collapse := dispatched.Enabled(s)
	var disp dispatched.Index
	if collapse {
		disp = dispatched.Read(s)
	}
	for rep := range s.Records("summary_report") {
		if f.keeps(rep.BoolProp("read"), ignored.hasReport(rep)) {
			project := page.ProjectTitle(s, rep)
			tid := rep.StringProp("taskId")
			if collapse && tid != "" {
				if anc, ok := disp.Ancestor(tid); ok {
					tid = anc
				}
			}
			out = append(out, item{
				section: reports + project, project: project,
				task:   cmp.Or(s.TaskTitle(tid), "General"),
				record: rep,
			})
		}
	}
	slices.SortStableFunc(out, func(x, y item) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(x.project), strings.ToLower(y.project)),
			cmp.Compare(strings.ToLower(x.task), strings.ToLower(y.task)),
			unreadFirst(x.record, y.record),
			y.record.UpdatedAt.Compare(x.record.UpdatedAt),
			cmp.Compare(x.record.ID, y.record.ID),
		)
	})
	return out
}

func unreadFirst(x, y domain.Record) int {
	switch xRead := x.BoolProp("read"); {
	case xRead == y.BoolProp("read"):
		return 0
	case xRead:
		return 1
	}
	return -1
}

// unread counts the reports that the unread filter keeps.
func unread(s page.Snapshot) int {
	ignored, n := ignoredSources(s), 0
	for rep := range s.Records("summary_report") {
		if showUnread.keeps(rep.BoolProp("read"), ignored.hasReport(rep)) {
			n++
		}
	}
	return n
}

// sources holds what the user doesn't care about, as "kind" or "kind:id".
type sources map[string]bool

func ignoredSources(s page.Snapshot) sources {
	out := sources{}
	for r := range s.Records("setting") {
		if r.ID != "summary.ignored_types" && r.ID != "summary.ignored_sources" {
			continue
		}
		for part := range strings.SplitSeq(r.StringProp("value"), ",") {
			name := normal(part)
			if strings.Contains(name, ":") == (r.ID == "summary.ignored_sources") {
				out[name] = true
			}
		}
	}
	return out
}

func (i sources) has(kind, id string) bool {
	kind, id = normal(kind), normal(id)
	return kind != "" && (i[kind] || id != "" && i[kind+":"+id])
}

func (i sources) hasReport(rep domain.Record) bool {
	return i.has(rep.StringProp("sourceKind"), rep.StringProp("sourceId"))
}

func normal(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func settingBool(s page.Snapshot, id string, fallback bool) bool {
	for r := range s.Records("setting") {
		if r.ID == id {
			if b, ok := r.Props["value"].(bool); ok {
				return b
			}
		}
	}
	return fallback
}

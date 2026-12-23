package questions

import (
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

type group struct {
	id        string
	title     string
	taskID    string
	paneID    string
	questions []domain.Record
	openCount int
}

// groupQuestions puts the questions that match the filter and search into batches, so a
// set asked together is read and answered together.
func groupQuestions(filter string, s page.Snapshot) []group {
	needle := strings.ToLower(strings.TrimSpace(s.Search()))

	var matching []domain.Record
	for q := range s.Records("question") {
		st := q.StringProp("status")
		switch filter {
		case "open":
			if st != "open" {
				continue
			}
		case "answered":
			if st != "answered" && st != "dismissed" {
				continue
			}
		}
		if needle != "" {
			hay := strings.ToLower(q.Title() + " " + q.StringProp("details") + " " + q.StringProp("groupTitle") + " " + q.StringProp("answer"))
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		matching = append(matching, q)
	}
	if len(matching) == 0 {
		return nil
	}

	if !s.Flag("ui.questions_grouped", true) {
		g := group{
			id:        "all",
			title:     "All Questions",
			questions: matching,
		}
		for _, q := range matching {
			if q.StringProp("status") == "open" {
				g.openCount++
			}
		}
		return []group{g}
	}

	byID := map[string]*group{}
	var order []string
	for _, q := range matching {
		gid := strings.TrimSpace(q.StringProp("groupId"))
		taskID := q.StringProp("taskId")
		paneID := q.StringProp("paneId")
		gtitle := strings.TrimSpace(q.StringProp("groupTitle"))
		if gid == "" {
			switch {
			case taskID != "" && paneID != "":
				gid = "tp:" + taskID + ":" + paneID
			case paneID != "":
				gid = "pane:" + paneID
			case taskID != "":
				gid = "task:" + taskID
			default:
				gid = "general"
			}
		}
		if gtitle == "" {
			var parts []string
			if tl := s.TaskTitle(taskID); tl != "" {
				parts = append(parts, tl)
			}
			if pl := s.PaneTitle(paneID); pl != "" {
				parts = append(parts, pl)
			}
			if len(parts) > 0 {
				gtitle = strings.Join(parts, " · ")
			} else if gid != "general" {
				gtitle = gid
			} else {
				gtitle = "General Questions"
			}
		}
		grp, ok := byID[gid]
		if !ok {
			grp = &group{
				id:     gid,
				title:  gtitle,
				taskID: taskID,
				paneID: paneID,
			}
			byID[gid] = grp
			order = append(order, gid)
		}
		if grp.title == "" && gtitle != "" {
			grp.title = gtitle
		}
		grp.questions = append(grp.questions, q)
		if q.StringProp("status") == "open" {
			grp.openCount++
		}
	}

	groups := make([]group, 0, len(order))
	for _, id := range order {
		grp := byID[id]
		sort.SliceStable(grp.questions, func(i, j int) bool {
			si := grp.questions[i].StringProp("status") == "open"
			sj := grp.questions[j].StringProp("status") == "open"
			if si != sj {
				return si
			}
			oi, oj := grp.questions[i].IntProp("groupOrder"), grp.questions[j].IntProp("groupOrder")
			if oi > 0 && oj > 0 && oi != oj {
				return oi < oj
			}
			if !grp.questions[i].CreatedAt.Equal(grp.questions[j].CreatedAt) {
				return grp.questions[i].CreatedAt.Before(grp.questions[j].CreatedAt)
			}
			return grp.questions[i].ID < grp.questions[j].ID
		})
		groups = append(groups, *grp)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if (groups[i].openCount > 0) != (groups[j].openCount > 0) {
			return groups[i].openCount > 0
		}
		if groups[i].openCount != groups[j].openCount {
			return groups[i].openCount > groups[j].openCount
		}
		return groups[i].id < groups[j].id
	})
	return groups
}

// FullText is the question's whole title. Record.Title cuts it to one line.
func FullText(rec domain.Record) string {
	if s := strings.TrimSpace(rec.StringProp("title")); s != "" {
		return s
	}
	return rec.Title()
}

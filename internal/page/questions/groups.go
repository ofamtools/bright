package questions

import (
	"sort"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// filterOffScreen shows the texts that were only read off a terminal.
const filterOffScreen = "off_screen"

type group struct {
	id        string
	batchID   string
	title     string
	kind      string // KindForMe or KindMyQuestion
	taskID    string
	paneID    string
	questions []domain.Record
	openCount int
	latestAt  time.Time
	from      page.Snapshot
}

// groupQuestions puts the questions that match the filter and search into batches, so a
// set asked together is read and answered together. When ui.questions_split_sections is
// enabled (the default), agent decisions ("for_me") and owner Q&As ("my_question") are
// kept in separate groups and ordered into two sections.
func groupQuestions(filter string, s page.Snapshot) []group {
	needle := strings.ToLower(strings.TrimSpace(s.Search()))
	splitSections := s.Flag("ui.questions_split_sections", true)

	var matching []domain.Record
	for q := range page.Asks(s) {
		kind := Classify(q)
		st := q.StringProp("status")
		if (kind == KindOffScreen) != (filter == filterOffScreen) {
			continue // these texts have a view of their own
		}
		switch filter {
		case "open":
			if splitSections && kind == KindMyQuestion {
				// Owner Q&As are normally logged already answered; keep non-dismissed
				// My Questions visible in their section while Questions for Me stays open-only.
				if st == "dismissed" {
					continue
				}
			} else if st != "open" {
				continue
			}
		case "answered":
			if st != "answered" && st != "dismissed" {
				continue
			}
		}
		if needle != "" {
			hay := strings.ToLower(q.Title() + " " + q.StringProp("details") + " " + q.StringProp("prompt") + " " + q.StringProp("batchTitle") + " " + q.StringProp("groupTitle") + " " + q.StringProp("answer") + " " + kind + " " + KindTag(kind))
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
			kind:      KindForMe,
			questions: matching,
			from:      s,
		}
		allMine := true
		for _, q := range matching {
			if !IsMyQuestion(q) {
				allMine = false
			}
			if q.StringProp("status") == "open" {
				g.openCount++
			}
		}
		if allMine {
			g.kind = KindMyQuestion
		}
		return []group{g}
	}

	byID := map[string]*group{}
	var order []string
	for _, q := range matching {
		kind := Classify(q)
		batchID := strings.TrimSpace(q.StringProp("batchId"))
		gid := batchID
		if gid == "" {
			gid = strings.TrimSpace(q.StringProp("groupId"))
		}
		taskID := q.StringProp("taskId")
		paneID := q.StringProp("paneId")
		gtitle := strings.TrimSpace(q.StringProp("batchTitle"))
		if gtitle == "" {
			gtitle = strings.TrimSpace(q.StringProp("groupTitle"))
		}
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
			} else if kind == KindMyQuestion {
				gtitle = "General Q&A"
			} else {
				gtitle = "General Questions"
			}
		}
		mapKey := gid
		if splitSections {
			mapKey = kind + ":" + gid
		}
		grp, ok := byID[mapKey]
		if !ok {
			grp = &group{
				id:      mapKey,
				batchID: batchID,
				title:   gtitle,
				kind:    kind,
				taskID:  taskID,
				paneID:  paneID,
				from:    s,
			}
			byID[mapKey] = grp
			order = append(order, mapKey)
		}
		if grp.batchID == "" && batchID != "" {
			grp.batchID = batchID
		}
		if grp.title == "" && gtitle != "" {
			grp.title = gtitle
		}
		if kind == KindForMe {
			grp.kind = KindForMe
		}
		grp.questions = append(grp.questions, q)
		if q.StringProp("status") == "open" {
			grp.openCount++
		}
		ts := q.UpdatedAt
		if ts.IsZero() {
			ts = q.CreatedAt
		}
		if ts.After(grp.latestAt) {
			grp.latestAt = ts
		}
	}

	groups := make([]group, 0, len(order))
	for _, id := range order {
		grp := byID[id]
		sort.SliceStable(grp.questions, func(i, j int) bool {
			if grp.batchID != "" {
				oi, oj := batchOrder(grp.questions[i]), batchOrder(grp.questions[j])
				if oi > 0 && oj > 0 && oi != oj {
					return oi < oj
				}
			} else {
				si := grp.questions[i].StringProp("status") == "open"
				sj := grp.questions[j].StringProp("status") == "open"
				if si != sj {
					return si
				}
				oi, oj := grp.questions[i].IntProp("groupOrder"), grp.questions[j].IntProp("groupOrder")
				if oi > 0 && oj > 0 && oi != oj {
					return oi < oj
				}
			}
			if !grp.questions[i].CreatedAt.Equal(grp.questions[j].CreatedAt) {
				return grp.questions[i].CreatedAt.Before(grp.questions[j].CreatedAt)
			}
			return grp.questions[i].ID < grp.questions[j].ID
		})
		groups = append(groups, *grp)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if splitSections && groups[i].kind != groups[j].kind {
			return groups[i].kind == KindForMe
		}
		if (groups[i].openCount > 0) != (groups[j].openCount > 0) {
			return groups[i].openCount > 0
		}
		if groups[i].openCount != groups[j].openCount {
			return groups[i].openCount > groups[j].openCount
		}
		if splitSections && groups[i].kind == KindMyQuestion && !groups[i].latestAt.Equal(groups[j].latestAt) {
			return groups[i].latestAt.After(groups[j].latestAt)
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

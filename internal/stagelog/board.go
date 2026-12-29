package stagelog

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/store"
)

// Index is a read-only snapshot of active stage logs and open issues for building coordination boards.
type Index struct {
	enabled    bool
	stageOrder []string
	active     []domain.Record
	issues     []domain.Record
}

// BoardContext carries the coordination records needed to place stage logs onto a repo board.
type BoardContext struct {
	Repo      domain.Record
	Repos     []domain.Record
	Panes     map[string]domain.Record
	Worktrees map[string]domain.Record
	Lanes     []domain.Record
	LaneRepo  func(laneID string) string
	PaneOpen  func(paneID string) bool
	PaneName  func(paneID string) string
}

// LoadIndex reads stage_log records and ui.coordination_stages once per coordination load.
func LoadIndex(ctx context.Context, st *store.Store) (*Index, error) {
	idx := &Index{enabled: StagesEnabled(ctx, st), stageOrder: StageOptions(ctx, st)}
	if !idx.enabled || st == nil {
		return idx, nil
	}
	logs, err := st.List(ctx, domain.Query{Kind: Kind, Limit: 2000})
	if err != nil {
		return nil, err
	}
	for _, rec := range logs {
		lk, stVal := rec.StringProp("logKind"), rec.StringProp("state")
		if lk == LogKindStage && stVal == StateActive && strings.TrimSpace(rec.StringProp("stage")) != "" {
			idx.active = append(idx.active, rec)
		} else if lk == LogKindIssue && stVal == StateOpen {
			idx.issues = append(idx.issues, rec)
		}
	}
	slices.SortStableFunc(idx.active, func(a, b domain.Record) int {
		return cmp.Or(LogTime(b).Compare(LogTime(a)), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(idx.issues, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(SeverityRank(a.StringProp("severity")), SeverityRank(b.StringProp("severity"))), LogTime(b).Compare(LogTime(a)), cmp.Compare(a.ID, b.ID))
	})
	return idx, nil
}

// ApplyToBoard groups active agents into per-stage sections and adds an Open Issues section.
func (idx *Index) ApplyToBoard(items []domain.WorkItem, bc BoardContext) []domain.WorkItem {
	if idx == nil || !idx.enabled || (len(idx.active) == 0 && len(idx.issues) == 0) {
		return items
	}
	laneSet, onBoard := map[string]bool{}, map[string]bool{}
	for _, it := range items {
		if it.LaneID != "" {
			onBoard[it.LaneID] = true
			laneSet[it.LaneID] = it.Group == domain.WorkNow
		}
	}
	active := idx.activeInOpenLanes(bc.Lanes)
	used := map[string]bool{}
	out := slices.Clone(items)
	for i := range out {
		it := &out[i]
		if it.Group != domain.WorkNow {
			continue
		}
		log, ok := matchActive(active, *it, laneSet)
		if !ok {
			continue
		}
		stage := strings.ToLower(strings.TrimSpace(log.StringProp("stage")))
		it.Group, it.Stage, it.StageLogID = domain.WorkStage(stage), stage, log.ID
		used[log.ID] = true
		if it.LaneID == "" {
			it.Title = log.Title()
			if body := strings.TrimSpace(log.StringProp("body")); body != "" {
				it.Note = body
			}
		} else if lt := strings.TrimSpace(log.Title()); lt != "" && lt != it.Title && !strings.Contains(it.Note, lt) {
			if it.Note == "" {
				it.Note = lt
			} else {
				it.Note = lt + " · " + it.Note
			}
		}
	}
	for _, log := range active {
		// A lane has one line: when nobody works on it, its stage does not get a second one.
		if used[log.ID] || onBoard[log.StringProp("laneId")] || resolveLogRepo(log, bc) != bc.Repo.ID {
			continue
		}
		stage := strings.ToLower(strings.TrimSpace(log.StringProp("stage")))
		paneID := log.StringProp("paneId")
		out = append(out, domain.WorkItem{
			Group: domain.WorkStage(stage), Stage: stage, StageLogID: log.ID,
			Title: log.Title(), Status: stage, Note: strings.TrimSpace(log.StringProp("body")),
			PaneID: paneID, Pane: paneTitle(paneID, bc), PaneOpen: isPaneOpen(paneID, bc),
			TaskID: log.StringProp("taskId"), Branch: logBranch(log, bc), UpdatedAt: LogTime(log),
		})
	}
	for _, issue := range idx.issues {
		if resolveLogRepo(issue, bc) != bc.Repo.ID {
			continue
		}
		stage := strings.ToLower(strings.TrimSpace(issue.StringProp("stage")))
		paneID := issue.StringProp("paneId")
		out = append(out, domain.WorkItem{
			Group: domain.WorkIssues, Stage: stage, StageLogID: issue.ID,
			Title: issue.Title(), Parent: stage, Status: cmp.Or(issue.StringProp("severity"), "error"),
			Note:   strings.TrimSpace(issue.StringProp("body")),
			PaneID: paneID, Pane: paneTitle(paneID, bc), PaneOpen: isPaneOpen(paneID, bc),
			TaskID: issue.StringProp("taskId"), Branch: logBranch(issue, bc), UpdatedAt: LogTime(issue),
		})
	}
	slices.SortStableFunc(out, func(a, b domain.WorkItem) int {
		return cmp.Compare(idx.groupRank(a.Group), idx.groupRank(b.Group))
	})
	return out
}

// activeInOpenLanes leaves out the stages of lanes that were closed without closing their stage.
func (idx *Index) activeInOpenLanes(lanes []domain.Record) []domain.Record {
	closed := map[string]bool{}
	for _, lane := range lanes {
		closed[lane.ID] = !domain.OpenLaneStatus(domain.LaneStatus(lane))
	}
	return slices.DeleteFunc(slices.Clone(idx.active), func(log domain.Record) bool { return closed[log.StringProp("laneId")] })
}

func matchActive(active []domain.Record, it domain.WorkItem, activeLanes map[string]bool) (domain.Record, bool) {
	if it.LaneID != "" {
		for _, log := range active {
			if log.StringProp("laneId") == it.LaneID {
				return log, true
			}
		}
	}
	if it.PaneID != "" {
		for _, log := range active {
			if log.StringProp("paneId") != it.PaneID {
				continue
			}
			if lid := log.StringProp("laneId"); lid == "" || lid == it.LaneID || !activeLanes[lid] {
				return log, true
			}
		}
	}
	return domain.Record{}, false
}

func (idx *Index) groupRank(g domain.WorkGroup) int {
	if stage, ok := g.StageName(); ok {
		if i := slices.Index(idx.stageOrder, stage); i >= 0 {
			return i
		}
		return len(idx.stageOrder) + 1
	}
	base := len(idx.stageOrder) + 10
	switch g {
	case domain.WorkNow:
		return base
	case domain.WorkIssues:
		return base + 1
	case domain.WorkPlanned:
		return base + 2
	case domain.WorkNobody:
		return base + 3
	default:
		return base + 4
	}
}

func resolveLogRepo(log domain.Record, bc BoardContext) string {
	if lid := log.StringProp("laneId"); lid != "" && bc.LaneRepo != nil {
		if rid := bc.LaneRepo(lid); rid != "" {
			return rid
		}
	}
	if want := strings.TrimSpace(log.StringProp("repo")); want != "" {
		for _, r := range bc.Repos {
			if r.ID == want || strings.EqualFold(r.Title(), want) {
				return r.ID
			}
		}
	}
	if pid := log.StringProp("paneId"); pid != "" {
		if pane, ok := bc.Panes[pid]; ok {
			if wt, ok := bc.Worktrees[pane.StringProp("worktreeId")]; ok && wt.StringProp("repoId") != "" {
				return wt.StringProp("repoId")
			}
			dir := gittrack.Canonical(domain.ResolveCwd(pane.StringProp("cwd")))
			bestID, bestLen := "", 0
			for _, r := range bc.Repos {
				rp := gittrack.Canonical(domain.ResolveCwd(r.StringProp("path")))
				if rp != "" && (dir == rp || strings.HasPrefix(dir, strings.TrimSuffix(rp, "/")+"/")) && len(rp) > bestLen {
					bestID, bestLen = r.ID, len(rp)
				}
			}
			if bestID != "" {
				return bestID
			}
		}
	}
	return domain.NoRepo
}

func paneTitle(id string, bc BoardContext) string {
	if id == "" {
		return ""
	}
	if bc.PaneName != nil {
		return bc.PaneName(id)
	}
	if p, ok := bc.Panes[id]; ok {
		return p.Title()
	}
	return id
}

func isPaneOpen(id string, bc BoardContext) bool {
	return id != "" && bc.PaneOpen != nil && bc.PaneOpen(id)
}

func logBranch(log domain.Record, bc BoardContext) string {
	if lid := log.StringProp("laneId"); lid != "" {
		for _, l := range bc.Lanes {
			if l.ID == lid {
				if wt, ok := bc.Worktrees[l.StringProp("worktreeId")]; ok && wt.StringProp("branch") != "" {
					return wt.StringProp("branch")
				}
				if b := l.StringProp("branch"); b != "" {
					return b
				}
			}
		}
	}
	if pid := log.StringProp("paneId"); pid != "" {
		if p, ok := bc.Panes[pid]; ok {
			if wt, ok := bc.Worktrees[p.StringProp("worktreeId")]; ok {
				return wt.StringProp("branch")
			}
		}
	}
	return ""
}

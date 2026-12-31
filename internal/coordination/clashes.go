package coordination

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// WorktreeClash describes an active file overlap between two non-archived worktrees
// in the same repository. Pure value object.
type WorktreeClash struct {
	RepoID          string        `json:"repoId"`
	WorktreeAID     string        `json:"worktreeAId"`
	WorktreeBID     string        `json:"worktreeBId"`
	BranchA         string        `json:"branchA"`
	BranchB         string        `json:"branchB"`
	LaneAID         string        `json:"laneAId,omitempty"`
	LaneBID         string        `json:"laneBId,omitempty"`
	PaneAID         string        `json:"paneAId,omitempty"`
	PaneBID         string        `json:"paneBId,omitempty"`
	OrchestratorAID string        `json:"orchestratorAId,omitempty"`
	OrchestratorBID string        `json:"orchestratorBId,omitempty"`
	Files           []string      `json:"files"`
	WorktreeA       domain.Record `json:"-"`
	WorktreeB       domain.Record `json:"-"`
}

// ClashDedupeKey returns a canonical deduplication key for a colliding file between
// two worktrees regardless of argument order.
func ClashDedupeKey(worktreeA, worktreeB, file string) string {
	a, b := strings.TrimSpace(worktreeA), strings.TrimSpace(worktreeB)
	if a > b {
		a, b = b, a
	}
	return a + "\x00" + b + "\x00" + strings.TrimSpace(file)
}

// FilterNewClashFiles returns the subset of clash.Files that have not yet been marked
// in seen, marking each returned file as seen.
func FilterNewClashFiles(clash WorktreeClash, seen map[string]bool) []string {
	var fresh []string
	for _, f := range clash.Files {
		key := ClashDedupeKey(clash.WorktreeAID, clash.WorktreeBID, f)
		if seen != nil && seen[key] {
			continue
		}
		if seen != nil {
			seen[key] = true
		}
		fresh = append(fresh, f)
	}
	return fresh
}

// DetectWorktreeClashes finds active non-archived worktrees in the same repository
// that overlap on one or more persisted changedFiles. It excludes merged, workDone,
// removed, archived, and default-branch (main/master) checkouts, as well as worktrees
// whose linked lanes are all closed/archived.
func DetectWorktreeClashes(worktrees, activeLanes []domain.Record) []WorktreeClash {
	type laneMeta struct {
		hasAny       bool
		hasOpen      bool
		laneID       string
		paneID       string
		orchestrator string
	}
	lanesByWT := map[string]*laneMeta{}
	lanesByBranch := map[string]*laneMeta{}
	recordLane := func(m map[string]*laneMeta, key string, lane domain.Record, open bool) {
		if key == "" {
			return
		}
		meta := m[key]
		if meta == nil {
			meta = &laneMeta{}
			m[key] = meta
		}
		meta.hasAny = true
		if open {
			meta.hasOpen = true
			if meta.laneID == "" {
				meta.laneID = lane.ID
			}
			if meta.paneID == "" {
				meta.paneID = strings.TrimSpace(lane.StringProp("paneId"))
			}
			if meta.orchestrator == "" {
				meta.orchestrator = strings.TrimSpace(lane.StringProp("orchestratorPaneId"))
			}
		}
	}
	for _, lane := range activeLanes {
		open := !lane.BoolProp("archived") && domain.OpenLaneStatus(domain.LaneStatus(lane))
		recordLane(lanesByWT, strings.TrimSpace(lane.StringProp("worktreeId")), lane, open)
		recordLane(lanesByBranch, strings.TrimSpace(lane.StringProp("branch")), lane, open)
	}

	type candidate struct {
		wt    domain.Record
		files []string
		meta  laneMeta
	}
	byRepo := map[string][]candidate{}
	for _, wt := range worktrees {
		if !isClashEligibleWorktree(wt) {
			continue
		}
		repoID := strings.TrimSpace(wt.StringProp("repoId"))
		if repoID == "" {
			continue
		}
		files := normalizedChangedFiles(wt)
		if len(files) == 0 {
			continue
		}
		var meta laneMeta
		if m := lanesByWT[wt.ID]; m != nil {
			meta = *m
		} else if m := lanesByBranch[strings.TrimSpace(wt.StringProp("branch"))]; m != nil {
			meta = *m
		}
		if meta.hasAny && !meta.hasOpen {
			continue
		}
		byRepo[repoID] = append(byRepo[repoID], candidate{wt: wt, files: files, meta: meta})
	}

	var clashes []WorktreeClash
	for repoID, list := range byRepo {
		if len(list) < 2 {
			continue
		}
		slices.SortFunc(list, func(a, b candidate) int {
			return cmp.Compare(a.wt.ID, b.wt.ID)
		})
		for i := range list {
			for j := i + 1; j < len(list); j++ {
				overlap := intersectSorted(list[i].files, list[j].files)
				if len(overlap) == 0 {
					continue
				}
				clashes = append(clashes, WorktreeClash{
					RepoID:          repoID,
					WorktreeAID:     list[i].wt.ID,
					WorktreeBID:     list[j].wt.ID,
					BranchA:         strings.TrimSpace(list[i].wt.StringProp("branch")),
					BranchB:         strings.TrimSpace(list[j].wt.StringProp("branch")),
					LaneAID:         list[i].meta.laneID,
					LaneBID:         list[j].meta.laneID,
					PaneAID:         list[i].meta.paneID,
					PaneBID:         list[j].meta.paneID,
					OrchestratorAID: list[i].meta.orchestrator,
					OrchestratorBID: list[j].meta.orchestrator,
					Files:           overlap,
					WorktreeA:       list[i].wt,
					WorktreeB:       list[j].wt,
				})
			}
		}
	}
	slices.SortFunc(clashes, func(a, b WorktreeClash) int {
		return cmp.Or(cmp.Compare(a.RepoID, b.RepoID), cmp.Compare(a.WorktreeAID, b.WorktreeAID), cmp.Compare(a.WorktreeBID, b.WorktreeBID))
	})
	return clashes
}

func isClashEligibleWorktree(wt domain.Record) bool {
	if wt.ID == "" || wt.BoolProp("archived") || wt.StringProp("status") == "removed" {
		return false
	}
	if wt.BoolProp("merged") || wt.BoolProp("workDone") || wt.BoolProp("mainCheckout") {
		return false
	}
	branch := strings.TrimSpace(wt.StringProp("branch"))
	if branch == "main" || branch == "master" {
		return false
	}
	return true
}

func normalizedChangedFiles(wt domain.Record) []string {
	raw := domain.RecordStringSlice(wt.Props["changedFiles"])
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, f := range raw {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func intersectSorted(a, b []string) []string {
	var out []string
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch cmp.Compare(a[i], b[j]) {
		case 0:
			out = append(out, a[i])
			i++
			j++
		case -1:
			i++
		default:
			j++
		}
	}
	return out
}

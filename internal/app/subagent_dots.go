package app

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/view"
)

const (
	subagentDotGlyph = "◇"
	subagentDotColor = "cyan"
)

// subagentSource is implemented by daemon.Client (reading from its push-cached
// in-memory slice without making any RPC during frame drawing).
type subagentSource interface {
	Subagents() []domain.Subagent
}

func (u *uiState) dotSubagentsEnabled() bool {
	return u.settingBool(domain.SubagentDotsSetting, true)
}

func (a *App) allEphemeralSubagents() []domain.Subagent {
	var out []domain.Subagent
	seen := make(map[string]bool)
	add := func(list []domain.Subagent) {
		for _, s := range list {
			key := s.PaneID + "\x00" + s.ID
			if s.ID == "" || s.PaneID == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, s)
		}
	}
	if src, ok := a.mux.(subagentSource); ok {
		add(src.Subagents())
	}
	if a.signals != nil {
		add(a.signals.ActiveSubagents())
	}
	slices.SortFunc(out, compareSubagents)
	return out
}

func (a *App) liveSubagentsSig() string {
	subs := a.allEphemeralSubagents()
	if len(subs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range subs {
		fmt.Fprintln(&b, s.PaneID, s.ID, s.Name, s.ChildPaneID, s.TranscriptPath)
	}
	return b.String()
}

func (a *App) subagentOwnerPaneID(rec domain.Record) string {
	switch rec.Kind {
	case "pane":
		return rec.ID
	case "turn":
		paneID := strings.TrimSpace(rec.StringProp("paneId"))
		if paneID == "" {
			return ""
		}
		if domain.UnfinishedStatus(rec.StringProp("status")) || rec.BoolProp(domain.HookOpenProp) {
			return paneID
		}
		if a.isNewestTurnOfPane(rec, paneID) {
			return paneID
		}
	}
	return ""
}

func (a *App) isNewestTurnOfPane(rec domain.Record, paneID string) bool {
	turns, err := a.reads.query(domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}})
	if err != nil || len(turns) == 0 {
		return true
	}
	newest := rec
	for _, tr := range turns {
		if tr.CreatedAt.After(newest.CreatedAt) || (tr.CreatedAt.Equal(newest.CreatedAt) && tr.ID > newest.ID) {
			newest = tr
		}
	}
	return newest.ID == rec.ID
}

func (a *App) paneIsGone(paneID string) bool {
	if p, ok := a.livePane(paneID); ok && !p.Alive {
		return true
	}
	if rec, ok := a.reads.record(domain.Ref{Kind: "pane", ID: paneID}); ok {
		if rec.BoolProp("archived") || strings.EqualFold(strings.TrimSpace(rec.StringProp("runStatus")), "exited") {
			return true
		}
	}
	return false
}

func (a *App) liveSubagentsForPane(paneID string) []domain.Subagent {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" || a.paneIsGone(paneID) {
		return nil
	}
	var out []domain.Subagent
	seenID := make(map[string]bool)
	seenPath := make(map[string]bool)
	seenPane := make(map[string]bool)
	add := func(s domain.Subagent) {
		if s.ID == "" || seenID[s.ID] {
			return
		}
		if s.TranscriptPath != "" && seenPath[s.TranscriptPath] {
			return
		}
		if s.ChildPaneID != "" && seenPane[s.ChildPaneID] {
			return
		}
		seenID[s.ID] = true
		if s.TranscriptPath != "" {
			seenPath[s.TranscriptPath] = true
		}
		if s.ChildPaneID != "" {
			seenPane[s.ChildPaneID] = true
		}
		out = append(out, s)
	}

	// Sources (a) & (b): hook-driven + transcript-driven ephemeral subagents.
	for _, s := range a.allEphemeralSubagents() {
		if s.PaneID == paneID {
			add(s)
		}
	}

	// Source (c): live spawned child agent panes (parentId / parentPaneId / orchestratorPaneId / orchestrated lanes).
	if a.mux != nil {
		live := a.mux.List()
		if len(live) > 0 {
			orchestrated := a.orchestratedChildPanes(paneID)
			for _, p := range live {
				if !p.Alive || p.ID == paneID {
					continue
				}
				rec, hasRec := a.reads.record(domain.Ref{Kind: "pane", ID: p.ID})
				isChild := orchestrated[p.ID]
				if !isChild && hasRec && !rec.BoolProp("archived") {
					isChild = rec.StringProp("parentId") == paneID ||
						rec.StringProp("parentPaneId") == paneID ||
						rec.StringProp("orchestratorPaneId") == paneID
				}
				if !isChild {
					continue
				}
				name := cmp.Or(strings.TrimSpace(rec.Title()), strings.TrimSpace(p.Title), p.ID)
				add(domain.Subagent{
					ID:          "pane:" + p.ID,
					PaneID:      paneID,
					Name:        name,
					Source:      "pane",
					ChildPaneID: p.ID,
					StartedAt:   p.StartedAt,
				})
			}
		}
	}
	slices.SortFunc(out, compareSubagents)
	return out
}

func (a *App) orchestratedChildPanes(parentPaneID string) map[string]bool {
	lanes, err := a.reads.query(domain.Query{Kind: "lane"})
	if err != nil || len(lanes) == 0 {
		return nil
	}
	var out map[string]bool
	for _, lane := range lanes {
		if lane.StringProp("orchestratorPaneId") != parentPaneID {
			continue
		}
		childID := strings.TrimSpace(lane.StringProp("paneId"))
		if childID == "" || childID == parentPaneID {
			continue
		}
		if out == nil {
			out = make(map[string]bool)
		}
		out[childID] = true
	}
	return out
}

func (a *App) hasAnyLiveSubagentSource() bool {
	if len(a.allEphemeralSubagents()) > 0 {
		return true
	}
	if a.mux == nil {
		return false
	}
	alive := 0
	for _, p := range a.mux.List() {
		if p.Alive {
			alive++
			if alive >= 2 {
				return true
			}
		}
	}
	return false
}

func (a *App) subagentLinks(rec domain.Record, excluded map[string]bool) []view.Link {
	if !a.ui.dotSubagentsEnabled() || excluded["subagent"] || !a.hasAnyLiveSubagentSource() {
		return nil
	}
	ownerPaneID := a.subagentOwnerPaneID(rec)
	if ownerPaneID == "" {
		return nil
	}
	subs := a.liveSubagentsForPane(ownerPaneID)
	if len(subs) == 0 {
		return nil
	}
	out := make([]view.Link, 0, len(subs))
	for _, sub := range subs {
		label := cmp.Or(strings.TrimSpace(sub.Name), sub.ID)
		spec := domain.DotSpec{
			Ref:    domain.Ref{Kind: "subagent", ID: sub.ID},
			Kind:   "subagent",
			Glyph:  subagentDotGlyph,
			Color:  subagentDotColor,
			Status: "running",
			Label:  label,
			Edge:   "subagent",
		}
		out = append(out, view.Link{Spec: spec, Record: subagentRecord(sub), Live: true})
	}
	return out
}

func (a *App) liveSubagent(ref domain.Ref) (domain.Subagent, bool) {
	if ref.Kind != "subagent" || ref.ID == "" {
		return domain.Subagent{}, false
	}
	for _, s := range a.allEphemeralSubagents() {
		if s.ID == ref.ID && !a.paneIsGone(s.PaneID) {
			return s, true
		}
	}
	if childID, ok := strings.CutPrefix(ref.ID, "pane:"); ok && childID != "" {
		if p, ok := a.livePane(childID); ok && p.Alive {
			rec, _ := a.reads.record(domain.Ref{Kind: "pane", ID: p.ID})
			return domain.Subagent{
				ID:          ref.ID,
				PaneID:      cmp.Or(rec.StringProp("parentId"), rec.StringProp("parentPaneId"), rec.StringProp("orchestratorPaneId")),
				Name:        cmp.Or(strings.TrimSpace(rec.Title()), strings.TrimSpace(p.Title), p.ID),
				Source:      "pane",
				ChildPaneID: p.ID,
				StartedAt:   p.StartedAt,
			}, true
		}
	}
	return domain.Subagent{}, false
}

func (a *App) activateSubagent(sub domain.Subagent) error {
	if sub.ChildPaneID != "" {
		a.openHomeRef(domain.Ref{Kind: "pane", ID: sub.ChildPaneID})
		return nil
	}
	if path := domain.CleanFSPath(sub.TranscriptPath); path != "" {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			a.openFileEditor(path)
			a.ui.setStatus(fmt.Sprintf("Subagent: %s · %s", cmp.Or(sub.Name, sub.ID), filepath.Base(path)), false)
			return nil
		}
	}
	elapsed := ""
	if !sub.StartedAt.IsZero() {
		if d := time.Since(sub.StartedAt).Round(time.Second); d > 0 {
			elapsed = " " + d.String()
		}
	}
	a.ui.setStatus(fmt.Sprintf("Subagent: %s (%s) · running%s", cmp.Or(sub.Name, sub.ID), sub.ID, elapsed), false)
	return nil
}

func subagentRecord(s domain.Subagent) domain.Record {
	props := map[string]any{
		"title":  cmp.Or(strings.TrimSpace(s.Name), s.ID),
		"status": "running",
		"paneId": s.PaneID,
		"source": s.Source,
		"icon":   subagentDotGlyph,
		"color":  subagentDotColor,
	}
	if s.ChildPaneID != "" {
		props["childPaneId"] = s.ChildPaneID
	}
	if s.TranscriptPath != "" {
		props["transcriptPath"] = s.TranscriptPath
	}
	return domain.Record{
		Kind:      "subagent",
		ID:        s.ID,
		CreatedAt: s.StartedAt,
		UpdatedAt: s.StartedAt,
		Props:     props,
	}
}

func compareSubagents(a, b domain.Subagent) int {
	return cmp.Or(
		cmp.Compare(a.PaneID, b.PaneID),
		a.StartedAt.Compare(b.StartedAt),
		cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
		cmp.Compare(a.ID, b.ID),
	)
}

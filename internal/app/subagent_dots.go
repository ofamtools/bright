package app

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/subagents"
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
	JoinsSubagents() bool // the list is the whole one; an older daemon leaves out the child panes
}

func (u *uiState) dotSubagentsEnabled() bool {
	return u.settingBool(domain.SubagentDotsSetting, true)
}

// joinedSubagents is the list that a window without the daemon's made, and what it was made of.
type joinedSubagents struct {
	key  string
	next time.Time
	list []domain.Subagent
}

// of is the list made of what key says, made again when that or the time changed it.
func (j *joinedSubagents) of(key string, now time.Time, collect func() subagents.Output) []domain.Subagent {
	if j.key != key || !j.next.IsZero() && !now.Before(j.next) {
		out := collect()
		j.key, j.next, j.list = key, out.Next, out.List
	}
	return j.list
}

// subagentList is the daemon's list of subagents. Without one, the window makes it itself.
func (a *App) subagentList() []domain.Subagent {
	var own []domain.Subagent
	if src, ok := a.mux.(subagentSource); ok {
		own = src.Subagents()
		if src.JoinsSubagents() {
			return own
		}
	}
	now := time.Now()
	keep := time.Duration(max(0, a.ui.settingInt(domain.SubagentDoneSecondsSetting, domain.DefaultSubagentDoneSeconds))) * time.Second
	if a.signals != nil {
		own = append(own, a.signals.ListedSubagents(now, keep)...)
	}
	var panes []mux.PaneInfo
	alive := 0
	if a.mux != nil {
		panes = a.mux.List()
		for _, p := range panes {
			if p.Alive {
				alive++
			}
		}
	}
	if len(own) == 0 && alive < 2 {
		return nil
	}
	var key strings.Builder
	fmt.Fprintln(&key, a.lib.dataVersion(), keep)
	for _, p := range panes {
		fmt.Fprintln(&key, p.ID, p.Alive, p.Status, p.Harness, p.Title)
	}
	for _, s := range own {
		fmt.Fprintln(&key, s.PaneID, s.ID, s.Name, s.State, s.TranscriptPath)
	}
	return a.joined.of(key.String(), now, func() subagents.Output {
		return subagents.Collect(subagents.ReadRecords(a.reads.record, a.reads.query), panes, own, now, keep)
	})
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
	newest, ok := a.subs.newestTurn(paneID, a.lib.dataVersion(), func() []domain.Record {
		turns, err := a.reads.query(domain.Query{Kind: "turn"})
		if err != nil {
			return nil
		}
		return turns
	})
	return !ok || newest == rec.ID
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

// subagentDrawn reports whether a subagent has a dot in the dot strip, where the dots show
// what is at work. The line of subagents has a mark for every state.
func subagentDrawn(s domain.Subagent) bool { return s.State == "" || s.State.Active() }

// liveSubagentsForPane are the subagents of a pane that have a dot.
func (a *App) liveSubagentsForPane(paneID string) []domain.Subagent {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" || a.paneIsGone(paneID) {
		return nil
	}
	var out []domain.Subagent
	for _, s := range a.subagentsByPane().of(paneID) {
		// A child pane that just closed can still be in the list of the daemon.
		if !subagentDrawn(s) {
			continue
		}
		if p, ok := a.livePane(s.ChildPaneID); s.ChildPaneID != "" && (!ok || !p.Alive) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (a *App) hasAnyLiveSubagentSource() bool { return !a.subagentsByPane().empty() }

func (a *App) subagentLinks(rec domain.Record, excluded map[string]bool) []view.Link {
	if a.ui.subagentSlot() != subagentSlotStrip || excluded["subagent"] || !a.hasAnyLiveSubagentSource() {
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
	for _, s := range a.subagentList() {
		if s.ID == ref.ID && !a.paneIsGone(s.PaneID) {
			return s, true
		}
	}
	// A child pane that is no longer at work is not in the list; its dot still leads to it.
	if childID, ok := strings.CutPrefix(ref.ID, subagents.PanePrefix); ok && childID != "" {
		if p, ok := a.livePane(childID); ok && p.Alive {
			rec, _ := a.reads.record(domain.Ref{Kind: "pane", ID: p.ID})
			return domain.Subagent{
				ID:          ref.ID,
				Name:        cmp.Or(strings.TrimSpace(rec.Title()), strings.TrimSpace(p.Title), p.ID),
				Source:      subagents.PaneSource,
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

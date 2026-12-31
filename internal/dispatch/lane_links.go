package dispatch

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	EdgeWorksOn      = "works_on"
	EdgeOrchestrates = "orchestrates"
	EdgeChildOf      = "child_of"
)

func (d *Dispatcher) laneSoftWarningsEnabled(ctx context.Context) bool {
	return d.store.SettingBool(ctx, "agent.lane_soft_warnings", true)
}

// currentStorePaneID returns $MABUCHII_PANE_ID / $MAB_PANE_ID only when that pane exists in this
// dispatcher's store, keeping isolated tests hermetic while auto-detecting the
// caller pane in live Mabuchii sessions.
func (d *Dispatcher) currentStorePaneID(ctx context.Context) string {
	if d.store == nil {
		return ""
	}
	pid := domain.Env("PANE_ID")
	if pid == "" {
		return ""
	}
	if _, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: pid}); err != nil {
		return ""
	}
	return pid
}

// currentStoreLaneID returns $MABUCHII_LANE_ID / $MAB_LANE_ID only when that lane exists
// in this dispatcher's store, keeping isolated tests hermetic while auto-wiring live sessions.
func (d *Dispatcher) currentStoreLaneID(ctx context.Context) string {
	if d.store == nil {
		return ""
	}
	lid := domain.Env("LANE_ID")
	if lid == "" {
		return ""
	}
	if _, err := d.store.Get(ctx, domain.Ref{Kind: "lane", ID: lid}); err != nil {
		return ""
	}
	return lid
}

// laneAncestors walks parentId upward from laneRec (nearest parent first, root last)
// with cycle protection.
func (d *Dispatcher) laneAncestors(ctx context.Context, laneRec domain.Record) []domain.Record {
	if d.store == nil || laneRec.ID == "" {
		return nil
	}
	seen := map[string]bool{laneRec.ID: true}
	var out []domain.Record
	cur := strings.TrimSpace(laneRec.StringProp("parentId"))
	for cur != "" && !seen[cur] {
		seen[cur] = true
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "lane", ID: cur})
		if err != nil {
			break
		}
		out = append(out, rec)
		cur = strings.TrimSpace(rec.StringProp("parentId"))
	}
	return out
}

// laneDescendants returns every descendant lane under laneID (breadth-first, cycle-safe).
func (d *Dispatcher) laneDescendants(ctx context.Context, laneID string) []domain.Record {
	if d.store == nil || strings.TrimSpace(laneID) == "" {
		return nil
	}
	all, err := d.store.List(ctx, domain.Query{Kind: "lane", Limit: 5000})
	if err != nil || len(all) == 0 {
		return nil
	}
	children := map[string][]domain.Record{}
	for _, l := range all {
		if pid := strings.TrimSpace(l.StringProp("parentId")); pid != "" {
			children[pid] = append(children[pid], l)
		}
	}
	seen := map[string]bool{laneID: true}
	queue := []string{laneID}
	var out []domain.Record
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if seen[ch.ID] {
				continue
			}
			seen[ch.ID] = true
			out = append(out, ch)
			queue = append(queue, ch.ID)
		}
	}
	return out
}

func (d *Dispatcher) linkSubPaneToOrchestrator(ctx context.Context, subPaneID, orchPaneID string) {
	subPaneID = strings.TrimSpace(subPaneID)
	orchPaneID = strings.TrimSpace(orchPaneID)
	if d.store == nil || subPaneID == "" || orchPaneID == "" || subPaneID == orchPaneID {
		return
	}
	subRef := domain.Ref{Kind: "pane", ID: subPaneID}
	orchRef := domain.Ref{Kind: "pane", ID: orchPaneID}
	_, _ = d.store.Relate(ctx, subRef, EdgeChildOf, orchRef, nil)
	if subPane, err := d.store.Get(ctx, subRef); err == nil {
		if strings.TrimSpace(subPane.StringProp("parentId")) == "" {
			_, _ = d.store.Patch(ctx, subRef, map[string]any{"parentId": orchPaneID})
		}
	}
}

// syncLanePaneGraph idempotently maintains the many-to-many lane <-> pane graph:
//   - Child lanes inherit orchestratorPaneId from their parent/root lane.
//   - Setting orchestratorPaneId propagates downward to descendants lacking one,
//     populates blank ancestors up to root, and relates orchestratorPane -[orchestrates]-> lane.
//   - Worker panes (lane.paneId) relate via pane -[works_on]-> lane AND roll up to every
//     ancestor lane up to root, populate pane.laneId if unset, and link to orchestratorPane.
func (d *Dispatcher) syncLanePaneGraph(ctx context.Context, laneRec domain.Record) domain.Record {
	if d.store == nil || laneRec.Kind != "lane" || laneRec.ID == "" {
		return laneRec
	}
	ancestors := d.laneAncestors(ctx, laneRec)
	rootID := laneRec.ID
	if len(ancestors) > 0 {
		rootID = ancestors[len(ancestors)-1].ID
	}

	orchID := strings.TrimSpace(laneRec.StringProp("orchestratorPaneId"))
	if orchID == "" {
		for _, anc := range ancestors {
			if id := strings.TrimSpace(anc.StringProp("orchestratorPaneId")); id != "" {
				orchID = id
				if updated, err := d.store.Patch(ctx, laneRec.Ref(), map[string]any{"orchestratorPaneId": orchID}); err == nil {
					laneRec = updated
				}
				break
			}
		}
	}

	if orchID != "" {
		orchRef := domain.Ref{Kind: "pane", ID: orchID}
		_, _ = d.store.Relate(ctx, orchRef, EdgeOrchestrates, laneRec.Ref(), nil)

		// Fill blank orchestratorPaneId on ancestors up to root without overriding explicit values.
		for _, anc := range ancestors {
			ancOrch := strings.TrimSpace(anc.StringProp("orchestratorPaneId"))
			if ancOrch == "" {
				_, _ = d.store.Patch(ctx, anc.Ref(), map[string]any{"orchestratorPaneId": orchID})
				ancOrch = orchID
			}
			if ancOrch == orchID {
				_, _ = d.store.Relate(ctx, orchRef, EdgeOrchestrates, anc.Ref(), nil)
			}
		}

		// Propagate downward to descendants lacking an orchestratorPaneId.
		for _, desc := range d.laneDescendants(ctx, laneRec.ID) {
			descOrch := strings.TrimSpace(desc.StringProp("orchestratorPaneId"))
			if descOrch == "" {
				_, _ = d.store.Patch(ctx, desc.Ref(), map[string]any{"orchestratorPaneId": orchID})
				descOrch = orchID
			}
			if descOrch == orchID {
				_, _ = d.store.Relate(ctx, orchRef, EdgeOrchestrates, desc.Ref(), nil)
				if wID := strings.TrimSpace(desc.StringProp("paneId")); wID != "" && wID != orchID {
					d.linkSubPaneToOrchestrator(ctx, wID, orchID)
				}
			}
		}

		if orchPane, err := d.store.Get(ctx, orchRef); err == nil {
			if strings.TrimSpace(orchPane.StringProp("laneId")) == "" {
				_, _ = d.store.Patch(ctx, orchRef, map[string]any{"laneId": rootID})
			}
		}
	}

	if workerID := strings.TrimSpace(laneRec.StringProp("paneId")); workerID != "" {
		workerRef := domain.Ref{Kind: "pane", ID: workerID}
		_, _ = d.store.Relate(ctx, workerRef, EdgeWorksOn, laneRec.Ref(), nil)
		for _, anc := range ancestors {
			_, _ = d.store.Relate(ctx, workerRef, EdgeWorksOn, anc.Ref(), nil)
		}
		if workerPane, err := d.store.Get(ctx, workerRef); err == nil {
			if strings.TrimSpace(workerPane.StringProp("laneId")) == "" {
				_, _ = d.store.Patch(ctx, workerRef, map[string]any{"laneId": laneRec.ID})
			}
		}
		if orchID != "" && orchID != workerID {
			d.linkSubPaneToOrchestrator(ctx, workerID, orchID)
		}
	}

	if fresh, err := d.store.Get(ctx, laneRec.Ref()); err == nil {
		return fresh
	}
	return laneRec
}

// syncPaneLaneGraph connects a pane to its lane, rolls up many-to-many works_on edges
// to ancestor/root lanes, populates lane.paneId if empty, and links sub-pane <-> orchestrator.
func (d *Dispatcher) syncPaneLaneGraph(ctx context.Context, paneRec domain.Record, laneID, explicitOrchID string) domain.Record {
	if d.store == nil || paneRec.Kind != "pane" || paneRec.ID == "" {
		return paneRec
	}
	laneID = strings.TrimSpace(laneID)
	if laneID == "" {
		laneID = strings.TrimSpace(paneRec.StringProp("laneId"))
	}
	parentID := strings.TrimSpace(paneRec.StringProp("parentId"))
	if parentID != "" && parentID != paneRec.ID {
		_, _ = d.store.Relate(ctx, paneRec.Ref(), EdgeChildOf, domain.Ref{Kind: "pane", ID: parentID}, nil)
	}
	if laneID == "" {
		return paneRec
	}
	if strings.TrimSpace(paneRec.StringProp("laneId")) == "" {
		if updated, err := d.store.Patch(ctx, paneRec.Ref(), map[string]any{"laneId": laneID}); err == nil {
			paneRec = updated
		}
	}

	laneRef := domain.Ref{Kind: "lane", ID: laneID}
	_, _ = d.store.Relate(ctx, paneRec.Ref(), EdgeWorksOn, laneRef, nil)

	laneRec, err := d.store.Get(ctx, laneRef)
	if err != nil {
		return paneRec
	}
	ancestors := d.laneAncestors(ctx, laneRec)
	for _, anc := range ancestors {
		_, _ = d.store.Relate(ctx, paneRec.Ref(), EdgeWorksOn, anc.Ref(), nil)
	}

	orchID := strings.TrimSpace(laneRec.StringProp("orchestratorPaneId"))
	if orchID == "" {
		for _, anc := range ancestors {
			if id := strings.TrimSpace(anc.StringProp("orchestratorPaneId")); id != "" {
				orchID = id
				break
			}
		}
	}
	if orchID == "" {
		orchID = strings.TrimSpace(explicitOrchID)
	}
	if orchID == "" && parentID != "" && parentID != paneRec.ID {
		orchID = parentID
	}
	if orchID == paneRec.ID {
		orchID = ""
	}

	lanePatch := map[string]any{}
	if strings.TrimSpace(laneRec.StringProp("paneId")) == "" && paneRec.ID != strings.TrimSpace(laneRec.StringProp("orchestratorPaneId")) {
		lanePatch["paneId"] = paneRec.ID
	}
	if strings.TrimSpace(laneRec.StringProp("orchestratorPaneId")) == "" && orchID != "" {
		lanePatch["orchestratorPaneId"] = orchID
	}
	if len(lanePatch) > 0 {
		if updated, perr := d.store.Patch(ctx, laneRec.Ref(), lanePatch); perr == nil {
			laneRec = updated
		}
	}
	if orchID != "" {
		d.linkSubPaneToOrchestrator(ctx, paneRec.ID, orchID)
	}
	d.syncLanePaneGraph(ctx, laneRec)

	if fresh, ferr := d.store.Get(ctx, paneRec.Ref()); ferr == nil {
		return fresh
	}
	return paneRec
}

// syncLanePaneRelation propagates props and root roll-ups when an explicit relation
// connects a lane and a pane via relation.add.
func (d *Dispatcher) syncLanePaneRelation(ctx context.Context, from, to domain.Ref, edge string) {
	if d.store == nil {
		return
	}
	var laneRef, paneRef domain.Ref
	switch {
	case from.Kind == "lane" && to.Kind == "pane":
		laneRef, paneRef = from, to
	case from.Kind == "pane" && to.Kind == "lane":
		paneRef, laneRef = from, to
	default:
		return
	}
	laneRec, lerr := d.store.Get(ctx, laneRef)
	if lerr != nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(edge)) {
	case EdgeOrchestrates, "orchestrated_by":
		if strings.TrimSpace(laneRec.StringProp("orchestratorPaneId")) == "" {
			if updated, err := d.store.Patch(ctx, laneRef, map[string]any{"orchestratorPaneId": paneRef.ID}); err == nil {
				laneRec = updated
			}
		}
		d.syncLanePaneGraph(ctx, laneRec)
	default:
		if paneRec, perr := d.store.Get(ctx, paneRef); perr == nil {
			d.syncPaneLaneGraph(ctx, paneRec, laneRef.ID, "")
		} else {
			if strings.TrimSpace(laneRec.StringProp("paneId")) == "" {
				if updated, err := d.store.Patch(ctx, laneRef, map[string]any{"paneId": paneRef.ID}); err == nil {
					laneRec = updated
				}
			}
			d.syncLanePaneGraph(ctx, laneRec)
		}
	}
}

func (d *Dispatcher) laneSoftWarnings(ctx context.Context, laneRec domain.Record, isCreate bool, changedKey string) []string {
	if !d.laneSoftWarningsEnabled(ctx) || laneRec.Kind != "lane" || laneRec.ID == "" {
		return nil
	}
	status := strings.ToLower(strings.TrimSpace(domain.LaneStatus(laneRec)))
	activeWork := status == "running" || status == "review"
	if !isCreate {
		switch changedKey {
		case "laneStatus":
			if !activeWork {
				return nil
			}
		case "parentId", "paneId", "orchestratorPaneId":
		default:
			return nil
		}
	}

	var warns []string
	if strings.TrimSpace(laneRec.StringProp("paneId")) == "" {
		if activeWork {
			warns = append(warns, fmt.Sprintf(
				"lane:%s is %s without paneId — please update it with the agent pane working on it: mabu record set --kind lane --id %s --key paneId --value <pane-id>",
				laneRec.ID, status, laneRec.ID,
			))
		} else if isCreate {
			warns = append(warns, fmt.Sprintf(
				"lane:%s has no paneId yet — when an agent starts working on it, update paneId: mabu record set --kind lane --id %s --key paneId --value <pane-id>",
				laneRec.ID, laneRec.ID,
			))
		}
	}
	if strings.TrimSpace(laneRec.StringProp("orchestratorPaneId")) == "" {
		warns = append(warns, fmt.Sprintf(
			"lane:%s has no orchestratorPaneId — please record the orchestrator pane coordinating this lane: mabu record set --kind lane --id %s --key orchestratorPaneId --value <pane-id>",
			laneRec.ID, laneRec.ID,
		))
	}
	return warns
}

func (d *Dispatcher) paneSoftWarnings(ctx context.Context, paneRec domain.Record, skip bool) []string {
	if skip || !d.laneSoftWarningsEnabled(ctx) || paneRec.Kind != "pane" || paneRec.ID == "" {
		return nil
	}
	if strings.TrimSpace(paneRec.StringProp("laneId")) != "" {
		return nil
	}
	return []string{fmt.Sprintf(
		"pane:%s has no laneId — if this pane is working on a lane, link it with: mabu record set --kind pane --id %s --key laneId --value <lane-id> (or pass --lane-id)",
		paneRec.ID, paneRec.ID,
	)}
}

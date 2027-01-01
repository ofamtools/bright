package dispatch

import (
	"context"
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/subagents"
)

// SubagentLister gives the list of subagents of a daemon. joined is false when child panes are
// still to be added to it.
type SubagentLister interface {
	ListSubagents() (list []domain.Subagent, joined bool, err error)
}

// SetSubagentSource sets where the list of subagents is made, as the daemon does.
func (d *Dispatcher) SetSubagentSource(source SubagentLister) {
	d.mu.Lock()
	d.subagents = source
	d.mu.Unlock()
}

// subagentList is the daemon's list, or the one that this process makes from its panes.
func (d *Dispatcher) subagentList(ctx context.Context) ([]domain.Subagent, error) {
	d.mu.RLock()
	source, ext := d.subagents, d.signals
	d.mu.RUnlock()
	if source == nil {
		source, _ = d.mux.(SubagentLister)
	}
	now := time.Now()
	keep := time.Duration(max(0, d.store.SettingInt(ctx, domain.SubagentDoneSecondsSetting, domain.DefaultSubagentDoneSeconds))) * time.Second
	var own []domain.Subagent
	if source != nil {
		list, joined, err := source.ListSubagents()
		if err != nil || joined {
			return list, err
		}
		own = list
	} else {
		own = ext.ListedSubagents(now, keep)
	}
	var panes []mux.PaneInfo
	if d.mux != nil {
		panes = d.mux.List()
	}
	return subagents.Collect(subagents.StoredRecords(ctx, d.store.Get, d.store.List), panes, own, now, keep).List, nil
}

func (d *Dispatcher) listSubagents(ctx context.Context, actionID, paneID string) (Result, error) {
	list, err := d.subagentList(ctx)
	if err != nil {
		return Result{}, err
	}
	if paneID != "" {
		list = slices.DeleteFunc(list, func(s domain.Subagent) bool { return s.PaneID != paneID })
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("%d subagent(s)", len(list)), Data: list}, nil
}

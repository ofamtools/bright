package store

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// HandoffConsumeResult reports the outcome of verifying and consuming a handoff record.
type HandoffConsumeResult struct {
	Record          domain.Record `json:"record"`
	HandoffID       string        `json:"handoffId"`
	PaneID          string        `json:"paneId,omitempty"`
	UsageMode       string        `json:"usageMode"`
	Status          string        `json:"status"`
	UseCount        int           `json:"useCount"`
	Disposed        string        `json:"disposed,omitempty"`
	AlreadyConsumed bool          `json:"alreadyConsumed,omitempty"`
}

// HandoffAutoTrash reports whether verified singleUse handoffs should be auto-disposed.
func HandoffAutoTrash(ctx context.Context, st *Store) bool {
	if st == nil {
		return true
	}
	return st.SettingBool(ctx, domain.HandoffAutoTrashSetting, true)
}

// HandoffDisposeMode returns the configured disposal mode ("archive" or "delete") for
// singleUse handoffs when auto-disposal is enabled.
func HandoffDisposeMode(ctx context.Context, st *Store) string {
	if st == nil {
		return domain.HandoffDisposeArchive
	}
	return domain.NormalizeHandoffDispose(st.SettingString(ctx, domain.HandoffDisposeSetting, domain.HandoffDisposeArchive))
}

// ResolveHandoffForPane resolves an active (non-archived) handoff linked to paneID via
// pane.handoffId or $MABUCHII_HANDOFF_ID.
func ResolveHandoffForPane(ctx context.Context, st *Store, paneID string) (domain.Record, bool) {
	if st == nil {
		return domain.Record{}, false
	}
	var handoffID string
	if pid := strings.TrimSpace(paneID); pid != "" {
		if paneRec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: pid}); err == nil {
			handoffID = strings.TrimSpace(paneRec.StringProp("handoffId"))
		}
	}
	if handoffID == "" {
		handoffID = domain.HandoffEnvID()
	}
	if handoffID == "" {
		return domain.Record{}, false
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: domain.HandoffKind, ID: handoffID})
	if err != nil || rec.BoolProp("archived") {
		return domain.Record{}, false
	}
	return rec, true
}

// ConsumeHandoff verifies consumption of a handoff by paneID, increments useCount, stamps
// consumedByPaneId/consumedAt, links `consumed_by`, and auto-disposes singleUse handoffs
// according to `handoffs.auto_trash_single_use` and `handoffs.single_use_dispose`.
// Repeated calls on an already-consumed singleUse handoff are idempotent no-ops.
func ConsumeHandoff(ctx context.Context, st *Store, handoffID, paneID string) (HandoffConsumeResult, error) {
	if st == nil {
		return HandoffConsumeResult{}, errors.New("store is nil")
	}
	handoffID = strings.TrimSpace(handoffID)
	paneID = strings.TrimSpace(paneID)
	if handoffID == "" {
		return HandoffConsumeResult{}, errors.New("handoffId is required")
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: domain.HandoffKind, ID: handoffID})
	if err != nil {
		return HandoffConsumeResult{}, err
	}

	mode := domain.HandoffUsageMode(rec)
	status := domain.HandoffStatus(rec)

	// Idempotent guard: a singleUse handoff already consumed/archived does not double-increment.
	if mode == domain.HandoffUsageSingleUse && (status == domain.HandoffStatusConsumed || rec.BoolProp("archived")) {
		disposed := ""
		if rec.BoolProp("archived") {
			disposed = domain.HandoffDisposeArchive
		}
		return HandoffConsumeResult{
			Record:          rec,
			HandoffID:       rec.ID,
			PaneID:          cmp.Or(paneID, rec.StringProp("consumedByPaneId")),
			UsageMode:       mode,
			Status:          domain.HandoffStatusConsumed,
			UseCount:        rec.IntProp("useCount"),
			Disposed:        disposed,
			AlreadyConsumed: true,
		}, nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	nextCount := rec.IntProp("useCount") + 1
	nextStatus := domain.HandoffStatusReady
	if mode == domain.HandoffUsageSingleUse {
		nextStatus = domain.HandoffStatusConsumed
	}

	patch := map[string]any{
		"useCount":   nextCount,
		"status":     nextStatus,
		"consumedAt": now,
	}
	if paneID != "" {
		patch["consumedByPaneId"] = paneID
	}

	disposed := ""
	autoTrash := mode == domain.HandoffUsageSingleUse && HandoffAutoTrash(ctx, st)
	disposeMode := HandoffDisposeMode(ctx, st)
	if autoTrash && disposeMode == domain.HandoffDisposeArchive {
		patch["archived"] = true
		disposed = domain.HandoffDisposeArchive
	}

	updated, err := st.Patch(ctx, rec.Ref(), patch)
	if err != nil {
		return HandoffConsumeResult{}, err
	}
	if paneID != "" {
		_, _ = st.Relate(ctx, rec.Ref(), domain.EdgeHandoffConsumedBy, domain.Ref{Kind: "pane", ID: paneID}, nil)
	}

	if autoTrash && disposeMode == domain.HandoffDisposeDelete {
		if derr := st.Delete(ctx, rec.Ref()); derr != nil && !errors.Is(derr, ErrNotFound) {
			return HandoffConsumeResult{}, derr
		}
		disposed = domain.HandoffDisposeDelete
	}

	return HandoffConsumeResult{
		Record:    updated,
		HandoffID: updated.ID,
		PaneID:    paneID,
		UsageMode: mode,
		Status:    nextStatus,
		UseCount:  nextCount,
		Disposed:  disposed,
	}, nil
}

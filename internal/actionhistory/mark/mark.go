// Package mark writes highlighted ⚑ MARK entries into action_history so the owner
// can flag moments from anywhere and filter them quickly later.
package mark

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

// Record writes a highlighted marker entry capturing the active context and the
// immediately preceding non-mark action_history entry.
func Record(ctx context.Context, st actionhistory.Store, args map[string]any, surface string) (string, domain.ActionHistoryEntry, error) {
	if st == nil {
		return "", domain.ActionHistoryEntry{}, errors.New("store not configured")
	}
	str := func(k string) string {
		if len(args) == 0 || args[k] == nil {
			return ""
		}
		return strings.TrimSpace(domain.FormatValue(args[k]))
	}
	meta := map[string]any{}
	for _, k := range []string{"note", "expected", "page", "section", "majorMode", "minorModes", "focusedKind", "focusedId", "focusedTitle", "guards", "lastKey"} {
		if v := str(k); v != "" {
			meta[k] = v
		}
	}
	var afterAction, afterID string
	if recent, err := st.ListActionHistory(ctx, "", 10); err == nil {
		for _, e := range recent {
			if e.ActionID != "history.mark" {
				afterAction, afterID = e.ActionID, e.ID
				break
			}
		}
	}
	if afterAction != "" {
		meta["afterAction"] = afterAction
		meta["afterId"] = afterID
	}
	_, argsJSON := actionhistory.SanitizeArgs(meta)

	var parts []string
	if note := cmp.Or(str("expected"), str("note")); note != "" {
		parts = append(parts, note)
	}
	if pg := str("page"); pg != "" {
		if sec := str("section"); sec != "" {
			parts = append(parts, pg+"/"+sec)
		} else {
			parts = append(parts, "page="+pg)
		}
	}
	if fk := str("focusedKind"); fk != "" {
		recLbl := fk
		if fid := str("focusedId"); fid != "" {
			recLbl += ":" + fid
		}
		parts = append(parts, recLbl)
	}
	if mm := str("minorModes"); mm != "" {
		parts = append(parts, "modes="+cmp.Or(str("majorMode"), "normal")+"+"+mm)
	}
	if afterAction != "" {
		parts = append(parts, "after "+afterAction)
	}
	summary := "MARK"
	if len(parts) > 0 {
		summary = "MARK · " + strings.Join(parts, " · ")
	}

	wc := actionhistory.WindowContextFrom(ctx)
	entry := domain.ActionHistoryEntry{
		ID:          actionhistory.NewID(),
		ActionID:    "history.mark",
		ArgsJSON:    argsJSON,
		Surface:     cmp.Or(strings.TrimSpace(surface), "tui"),
		Status:      "mark",
		Message:     render.Truncate(summary, 200),
		PaneID:      str("paneId"),
		TaskID:      str("taskId"),
		ProjectID:   str("projectId"),
		Page:        cmp.Or(str("page"), wc.Page),
		FromPage:    wc.FromPage,
		FocusedKind: cmp.Or(str("focusedKind"), wc.FocusedKind),
		FocusedID:   cmp.Or(str("focusedId"), wc.FocusedID),
		Origin:      domain.MutationOriginUser,
		RanAt:       time.Now().UTC(),
	}
	if err := st.RecordActionHistory(ctx, entry); err != nil {
		return "", domain.ActionHistoryEntry{}, err
	}
	msg := "⚑ Marked moment in action history"
	if afterAction != "" {
		msg += " (after " + afterAction + ")"
	}
	if pg := str("page"); pg != "" {
		msg += " on " + pg
	}
	return msg + " · alt+r to review", entry, nil
}

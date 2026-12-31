package optimistic

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Patched is before with a patch laid over it, and with what follows from the patch alone. The
// store saves with it and the window shows with it, so both come to the same values. dated is true
// when the patch says itself when the record was changed.
func Patched(before domain.Record, patch map[string]any, now time.Time) (after domain.Record, dated bool, err error) {
	after = before.Clone()
	if after.Props == nil {
		after.Props = map[string]any{}
	}
	after.UpdatedAt = now
	for name, value := range patch {
		switch {
		case domain.IsCoreProperty(name):
			if err := SetCore(&after, name, value); err != nil {
				return domain.Record{}, false, err
			}
			dated = dated || name == "updatedAt"
		case value == nil:
			delete(after.Props, name)
		default:
			after.Props[name] = value
		}
	}
	if after.Kind == "task" {
		normalizeTask(before, patch, after.Props)
		StampCompleted(before.Kind == "task" && before.StringProp("status") == "done", patch, after.Props, now)
	}
	if after.Kind == "pane" {
		StampRunStatusSince(before, after.Props, now)
	}
	return after, dated, nil
}

// StampRunStatusSince dates a transition in the same write as the status.
// Repeated reports and unrelated edits leave the pane's clock alone.
func StampRunStatusSince(before domain.Record, props map[string]any, now time.Time) {
	var previous string
	if before.Kind == "pane" {
		previous = before.StringProp("runStatus")
	}
	if status, _ := props["runStatus"].(string); status != previous {
		props[domain.RunStatusSinceProp] = now.UTC().Format(time.RFC3339Nano)
	}
}

// SetCore changes what every record has: its id, its noun and its dates.
func SetCore(rec *domain.Record, key string, value any) error {
	text, _ := value.(string)
	text = strings.TrimSpace(text)
	switch key {
	case "id", "kind":
		if text == "" {
			return fmt.Errorf("%s: a record cannot be without it", key)
		}
		if key == "id" {
			rec.ID = text
		} else {
			rec.Kind = text
		}
	case "createdAt", "updatedAt":
		at, given := value.(time.Time)
		if !given {
			var err error
			if at, err = time.Parse(time.RFC3339, text); err != nil {
				return fmt.Errorf("%s: %q is no time such as 2026-01-31T09:00:00Z", key, domain.FormatValue(value))
			}
		}
		if key == "createdAt" {
			rec.CreatedAt = at.UTC()
		} else {
			rec.UpdatedAt = at.UTC()
		}
	}
	return nil
}

// StampCompleted keeps a task's completedAt in step with its status: set when the
// status becomes done, removed when it leaves done. Every task write passes here (Create and
// Patch), so the TUI, CLI, MCP and pipelines all stamp it. completedAt stays an ordinary
// property: a change that writes it keeps the value it wrote.
func StampCompleted(wasDone bool, patch, props map[string]any, now time.Time) {
	if _, explicit := patch["completedAt"]; explicit {
		return
	}
	status, _ := props["status"].(string)
	switch isDone := status == "done"; {
	case isDone && !wasDone:
		props["completedAt"] = now.UTC().Format(time.RFC3339)
	case !isDone && wasDone:
		delete(props, "completedAt")
	}
}

// normalizeTask keeps the title of a task one short line, and its whole text in the body.
func normalizeTask(before domain.Record, patch, props map[string]any) {
	_, hasTitle := patch["title"]
	_, hasBody := patch["body"]
	if hasTitle {
		newTitle, _ := props["title"].(string)
		if domain.IsLongTaskTitle(newTitle) {
			if !hasBody && strings.TrimSpace(before.StringProp("body")) == "" {
				props["body"] = newTitle
			}
			props["title"] = domain.CompactTaskTitle(newTitle)
		}
	}
	if hasBody && !hasTitle {
		newBody, _ := props["body"].(string)
		oldTitle := before.StringProp("title")
		oldBody := before.StringProp("body")
		if strings.TrimSpace(oldTitle) == "" || (oldBody != "" && oldTitle == domain.CompactTaskTitle(oldBody)) {
			if strings.TrimSpace(newBody) != "" {
				props["title"] = domain.CompactTaskTitle(newBody)
			}
		}
	}
}

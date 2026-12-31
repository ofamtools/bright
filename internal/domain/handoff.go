package domain

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// HandoffKind is the first-class noun kind for structured agent handoffs.
	HandoffKind = "handoff"

	// Handoff usage modes.
	HandoffUsageSingleUse = "singleUse"
	HandoffUsageMultiUse  = "multiUse"

	// Handoff lifecycle statuses.
	HandoffStatusReady    = "ready"
	HandoffStatusClaimed  = "claimed"
	HandoffStatusConsumed = "consumed"

	// Single-use disposal modes controlled by handoffs.single_use_dispose.
	HandoffDisposeArchive = "archive"
	HandoffDisposeDelete  = "delete"

	// Handoff settings (category: "automation").
	HandoffAutoTrashSetting = "handoffs.auto_trash_single_use"
	HandoffDisposeSetting   = "handoffs.single_use_dispose"

	// Graph relation edges for handoff delivery and consumption.
	EdgeHandoffDeliveredTo = "delivered_to"
	EdgeHandoffConsumedBy  = "consumed_by"
)

var repairBranchPattern = regexp.MustCompile(`(?i)^repair/(v\d+\.\d+\.\d+)(?:$|[-_/])`)

// HandoffEnvID returns the active handoff ID from $MABUCHII_HANDOFF_ID (or $MAB_HANDOFF_ID).
func HandoffEnvID() string { return Env("HANDOFF_ID") }

// NormalizeHandoffUsageMode validates and normalizes a usageMode argument,
// defaulting empty to singleUse.
func NormalizeHandoffUsageMode(raw string) (string, bool) {
	switch strings.TrimSpace(raw) {
	case "", HandoffUsageSingleUse:
		return HandoffUsageSingleUse, true
	case HandoffUsageMultiUse:
		return HandoffUsageMultiUse, true
	default:
		return "", false
	}
}

// HandoffUsageMode returns the effective usageMode of a handoff record (defaulting to singleUse).
func HandoffUsageMode(rec Record) string {
	if mode, ok := NormalizeHandoffUsageMode(rec.StringProp("usageMode")); ok {
		return mode
	}
	return HandoffUsageSingleUse
}

// HandoffStatus returns the effective lifecycle status of a handoff record (defaulting to ready).
func HandoffStatus(rec Record) string {
	switch strings.TrimSpace(rec.StringProp("status")) {
	case HandoffStatusClaimed:
		return HandoffStatusClaimed
	case HandoffStatusConsumed:
		return HandoffStatusConsumed
	default:
		return HandoffStatusReady
	}
}

// IsSingleUseHandoff reports whether rec is a singleUse handoff.
func IsSingleUseHandoff(rec Record) bool {
	return HandoffUsageMode(rec) == HandoffUsageSingleUse
}

// NormalizeHandoffDispose returns "delete" or "archive" (default) for handoffs.single_use_dispose.
func NormalizeHandoffDispose(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), HandoffDisposeDelete) {
		return HandoffDisposeDelete
	}
	return HandoffDisposeArchive
}

// HandoffTitleFromBody returns title when provided, otherwise derives a clean single-line
// title from the first non-empty line of body.
func HandoffTitleFromBody(title, body string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#*- "))
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > 72 {
			return string(r[:71]) + "…"
		}
		return line
	}
	return "Handoff"
}

// FormatHandoffBlock renders a structured Markdown section for delivering a handoff
// via pane.spawn prompt context or `mabu prime`.
func FormatHandoffBlock(rec Record) string {
	var b strings.Builder
	mode := HandoffUsageMode(rec)
	fmt.Fprintf(&b, "## Handoff (%s, %s)\n", rec.ID, mode)
	if title := strings.TrimSpace(rec.StringProp("title")); title != "" {
		fmt.Fprintf(&b, "**Title:** %s\n", title)
	}
	if branch := strings.TrimSpace(rec.StringProp("branch")); branch != "" {
		fmt.Fprintf(&b, "**Branch:** `%s`\n", branch)
	}
	if files := strings.TrimSpace(rec.StringProp("files")); files != "" {
		fmt.Fprintf(&b, "**Files:** %s\n", files)
	}
	if body := strings.TrimSpace(rec.StringProp("body")); body != "" {
		b.WriteString("\n")
		b.WriteString(body)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// RepairVersionFromBranch extracts a semver tag like "v0.3.446" when branch matches
// the `repair/vX.Y.Z` convention.
func RepairVersionFromBranch(branch string) string {
	m := repairBranchPattern.FindStringSubmatch(strings.TrimSpace(branch))
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// TouchesPersistencePaths reports whether any changed file path modifies store,
// queue, or daemon persistence/locking packages.
func TouchesPersistencePaths(paths []string) bool {
	for _, p := range paths {
		norm := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(p)), "./")
		if strings.HasPrefix(norm, "internal/store/") ||
			strings.HasPrefix(norm, "internal/queue/") ||
			strings.HasPrefix(norm, "internal/daemon/") {
			return true
		}
	}
	return false
}

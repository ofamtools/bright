// Package entrydiag provides display helpers for queue entry failure classes,
// stale waiting markers, run priority, and non-truncated step output tails.
package entrydiag

import (
	"encoding/json"
	"fmt"
	"iter"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// StaleThreshold marks multi-day waiting entries and runs apart from fresh blockers.
const StaleThreshold = 48 * time.Hour

// PrioritizeBatchRun reports whether an entry's batch run (runId) should be shown
// and opened ahead of its earlier preparation run (readyRunId).
func PrioritizeBatchRun(e domain.Record) bool {
	if e.StringProp("runId") == "" {
		return false
	}
	switch e.StringProp("state") {
	case domain.EntryTaken, domain.EntryGivenBack:
		return true
	case domain.EntryWaitsForYou, domain.EntryStopped:
		return e.StringProp("readyAt") != "" || e.StringProp("readyRunId") == ""
	}
	return false
}

// RunProps returns the ordered run reference property names for an entry.
func RunProps(e domain.Record) []string {
	if PrioritizeBatchRun(e) {
		return []string{"runId", "readyRunId"}
	}
	return []string{"readyRunId", "runId"}
}

// IsStale reports whether a waiting entry has been stuck for multiple days.
func IsStale(e domain.Record, since, now time.Time) bool {
	return e.StringProp("state") == domain.EntryWaitsForYou && !since.IsZero() && now.Sub(since) >= StaleThreshold
}

// FailClass returns a concise failure tag (disk, timeout, network, clash, daemon, test)
// when known, or "" for ordinary human prompts/questions without a failure signature.
func FailClass(e domain.Record) string {
	switch c := strings.ToLower(strings.TrimSpace(e.StringProp("failClass"))); c {
	case "disk", "timeout", "network", "clash", "daemon":
		return c
	case "code":
		return "test"
	}
	low := strings.ToLower(e.StringProp("reason"))
	switch {
	case containsAny(low, "no space left on device", "low_disk", "enospc", "disk full", "infra failure (disk)"):
		return "disk"
	case containsAny(low, "exit status 124", "exit code 124", "timed out", "context deadline exceeded", "infra failure (timeout)"):
		return "timeout"
	case containsAny(low, "could not resolve host", "connection refused", "fetch failed", "network is unreachable", "infra failure (network)"):
		return "network"
	case containsAny(low, "clashes with", "left out by batch clashes", "merge conflict"):
		return "clash"
	case containsAny(low, "daemon stopped during"):
		return "daemon"
	case containsAny(low, "test fail", "tests fail", "go test", "--- fail:", "fails with", "fails on"):
		return "test"
	}
	return ""
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// WaitHow formats the concise status cell and ink color for a waits_for_you entry.
func WaitHow(e domain.Record, why string, since, now time.Time) (string, string) {
	base := why
	if base == "" {
		base = "waits for your word"
	}
	if cls := FailClass(e); cls != "" && !strings.HasPrefix(base, "["+cls+"]") {
		base = "[" + cls + "] " + base
	}
	if IsStale(e, since, now) {
		return base + " · stale", "amber"
	}
	return base, "orange"
}

// WaitStanding formats the detail header line and ink color for a waits_for_you entry.
func WaitStanding(e domain.Record, longDur string, since, now time.Time) (string, string) {
	cls := FailClass(e)
	suffix := ""
	if cls != "" {
		suffix = " · " + cls
	}
	if IsStale(e, since, now) {
		return "stale — waited " + longDur + " for you" + suffix, "amber"
	}
	return "has waited " + longDur + " for you" + suffix, "orange"
}

// WaitNote summarizes fresh vs multi-day stale entries beside the waits_for_you heading.
func WaitNote(entries []domain.Record, sinceFn func(domain.Record) time.Time, now time.Time) string {
	stale := 0
	for _, e := range entries {
		if IsStale(e, sinceFn(e), now) {
			stale++
		}
	}
	if stale == 0 {
		return "the others go on without it"
	}
	if stale == len(entries) {
		return fmt.Sprintf("the others go on without it · %d stale (>2d)", stale)
	}
	return fmt.Sprintf("the others go on without it · %d fresh, %d stale (>2d)", len(entries)-stale, stale)
}

// OutputTail extracts the last maxLines non-empty lines from a step's full output.
func OutputTail(raw string, maxLines int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || maxLines <= 0 {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			for _, key := range []string{"output", "reason", "error"} {
				if s, ok := obj[key].(string); ok && strings.TrimSpace(s) != "" {
					trimmed = strings.TrimSpace(s)
					break
				}
			}
		}
	}
	var kept []string
	for _, l := range strings.Split(trimmed, "\n") {
		if s := strings.TrimRight(l, " \r\t"); strings.TrimSpace(s) != "" {
			kept = append(kept, s)
		}
	}
	if len(kept) > maxLines {
		kept = kept[len(kept)-maxLines:]
	}
	return strings.Join(kept, "\n")
}

// MarkStale appends a stale tag when a run has been waiting across multiple days.
func MarkStale(text string, waited time.Duration) string {
	if waited >= StaleThreshold {
		return text + " · stale"
	}
	return text
}

// MatchesDecision reports whether an open decision belongs to entry e or its active runs.
func MatchesDecision(e, d domain.Record) bool {
	if !domain.NeedsAnswer(d) {
		return false
	}
	if d.StringProp("queueEntryId") == e.ID {
		return true
	}
	dRun := d.StringProp("runId")
	if dRun == "" {
		return false
	}
	return dRun == e.StringProp("readyRunId") || dRun == e.StringProp("runId")
}

// FailedStep returns the step name and non-truncated output tail if steps[idx] failed.
func FailedStep(steps []page.StepResult, idx int, full func() string) (string, string) {
	if idx < 0 || idx >= len(steps) || steps[idx].Status != "failed" {
		return "", ""
	}
	return steps[idx].Name, OutputTail(full(), 10)
}

// OpenDecision is the open decision that an entry waits for, if there is one.
func OpenDecision(e domain.Record, decisions iter.Seq[domain.Record]) (domain.Record, bool) {
	if st := e.StringProp("state"); st != domain.EntryWaitsForYou && st != domain.EntryGettingReady {
		return domain.Record{}, false
	}
	for d := range decisions {
		if MatchesDecision(e, d) {
			return d, true
		}
	}
	return domain.Record{}, false
}

// AnswerFirst reports whether the run that makes a waiting entry ready still waits for an answer.
// Trying the entry again would leave that run behind and start a second one beside it. A run that
// is not known counts as live while a decision is open.
func AnswerFirst(e domain.Record, known, live, asked bool) bool {
	if e.StringProp("state") != domain.EntryWaitsForYou || e.StringProp("readyAt") != "" || e.StringProp("readyRunId") == "" {
		return false
	}
	return known && live || !known && asked
}

// WaitRunAction returns the label and description for opening what a waiting entry waits for:
// its open decision, or else its run.
func WaitRunAction(e domain.Record, asked bool) (name, what string) {
	if asked {
		return "Answer it", "opens the decision"
	}
	if PrioritizeBatchRun(e) {
		return "See the failed run", "opens the run that stopped it"
	}
	return "Answer it", "opens the step that asks you"
}

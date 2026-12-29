// Package diag classifies queue run failures, reads full step outputs from disk when
// run logs are truncated, and builds fair retry and batch-clash patches for queue entries.
package diag

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

const (
	// ClashLimit is how many batch-clash deferrals an entry tolerates before waiting for a person.
	ClashLimit = 8

	// StoredOutputCap is the inline log prefix length stored on a run record.
	StoredOutputCap = 2000

	ClassDisk    = "disk"
	ClassTimeout = "timeout"
	ClassNetwork = "network"
	ClassClash   = "clash"
	ClassDaemon  = "daemon"
	ClassCode    = "code"
)

// IsBatchClash reports whether a put-back reason reflects a batch merge clash or deferral
// caused by another branch rather than a defect in the entry itself.
func IsBatchClash(reason string) bool {
	low := strings.ToLower(reason)
	for _, needle := range []string{"clashes with", "left out", "clash", "conflict", "batch defer"} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// IsInfra reports whether a failure class is an infrastructure problem that should not
// blame individual branches.
func IsInfra(class string) bool {
	switch class {
	case ClassDisk, ClassTimeout, ClassNetwork, ClassDaemon:
		return true
	}
	return false
}

// FullStepOutput returns the full output of step idx, falling back to the saved artifact
// file on disk whenever the inline output stored on the run record was truncated.
func FullStepOutput(run domain.Record, idx int, step pipeline.StepResult) string {
	if len(step.Output) >= StoredOutputCap || strings.TrimSpace(step.Output) == "" {
		if whole := pipeline.ReadStepOutput(run.StringProp("artifactsDir"), idx, step.ID, step.Name); whole != "" {
			return whole
		}
	}
	return step.Output
}

// FailedOn reads the branch and commit on which a run failed without any entry too, reading
// full step artifacts when the inline output was truncated.
func FailedOn(run domain.Record) (name, commit string) {
	for i, step := range pipeline.ParseStepLogs(run) {
		if step.Status != "failed" {
			continue
		}
		if n, c := parseFailsOn(FullStepOutput(run, i, step)); n != "" && c != "" {
			return n, c
		}
	}
	return "", ""
}

func parseFailsOn(raw string) (string, string) {
	dec := json.NewDecoder(strings.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return "", ""
	}
	for dec.More() {
		field, err := dec.Token()
		if err != nil {
			break
		}
		if field != "failsOn" {
			if dec.Decode(new(json.RawMessage)) != nil {
				break
			}
			continue
		}
		var on struct{ Name, Commit string }
		if dec.Decode(&on) == nil && on.Name != "" && on.Commit != "" {
			return on.Name, on.Commit
		}
		break
	}
	return "", ""
}

// ClassifyText maps failure output or summary text to a failure class, or "" if unclassified.
func ClassifyText(text string) string {
	low := strings.ToLower(text)
	for _, s := range []string{"no space left on device", "low_disk", "enospc", "disk full", "insufficient disk", "out of disk"} {
		if strings.Contains(low, s) {
			return ClassDisk
		}
	}
	for _, s := range []string{"exit status 124", "exit code 124", "timed out", "context deadline exceeded", "command timeout"} {
		if strings.Contains(low, s) {
			return ClassTimeout
		}
	}
	for _, s := range []string{"could not resolve host", "unable to access", "connection refused", "connection reset", "temporary failure in name resolution", "tls handshake timeout", "fetch failed", "network is unreachable", "i/o timeout"} {
		if strings.Contains(low, s) {
			return ClassNetwork
		}
	}
	if IsBatchClash(low) {
		return ClassClash
	}
	return ""
}

// Trouble returns a human-readable diagnostic reason and failure class for an ended or lost run,
// consulting full step artifacts on disk when inline step logs were truncated.
func Trouble(run domain.Record, lost bool) (why, class string) {
	if lost {
		return "The daemon stopped during " + run.Title() + ", and nothing went on with it", ClassDaemon
	}
	summary := cmp.Or(run.StringProp("summary"), run.Title()+" "+run.StringProp("status"))
	var tail string
	var truncated bool
	var hadFailedStep bool
	for i, step := range pipeline.ParseStepLogs(run) {
		if step.Status != "failed" {
			continue
		}
		hadFailedStep = true
		full := FullStepOutput(run, i, step)
		if len(step.Output) >= StoredOutputCap && len(full) > len(step.Output) {
			truncated = true
		}
		if c := ClassifyText(summary + "\n" + full); c != "" && class == "" {
			class = c
		}
		if tail == "" {
			tail = extractTail(full, 6)
		}
	}
	if class == "" {
		class = ClassifyText(summary)
	}
	if class == "" && hadFailedStep {
		class = ClassCode
	}
	why = summary
	if IsInfra(class) {
		note := fmt.Sprintf("Infra failure (%s) — branches are not to blame", class)
		if !strings.Contains(strings.ToLower(why), "infra failure") {
			why = strings.TrimSpace(why + "\n" + note)
		}
		if tail != "" && !strings.Contains(why, tail) {
			why = strings.TrimSpace(why + "\n" + tail)
		}
	} else if truncated && tail != "" && !strings.Contains(why, tail) {
		why = strings.TrimSpace(why + "\n" + tail)
	}
	return why, class
}

func extractTail(raw string, maxLines int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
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
	return Tail(trimmed, maxLines)
}

// Tail returns up to maxLines trailing non-empty lines, trimming overly long lines.
func Tail(text string, maxLines int) string {
	if maxLines <= 0 {
		return ""
	}
	var kept []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if len(line) > 220 {
			line = line[:217] + "..."
		}
		kept = append(kept, line)
	}
	if len(kept) > maxLines {
		kept = kept[len(kept)-maxLines:]
	}
	return strings.Join(kept, "\n")
}

// ClashPatch puts an entry back after a batch clash without charging timesAgain.
func ClashPatch(e domain.Record, commit, reason string, at time.Time) map[string]any {
	return ClashPatchWithLimit(e, commit, reason, at, ClashLimit)
}

// ClashPatchWithLimit puts an entry back after a batch clash, transitioning to waits_for_you
// once clashTries exceeds limit (defaulting to ClashLimit when limit <= 0).
func ClashPatchWithLimit(e domain.Record, commit, reason string, at time.Time, limit int) map[string]any {
	if limit <= 0 {
		limit = ClashLimit
	}
	tries := e.IntProp("clashTries") + 1
	stamp := at.UTC().Format(time.RFC3339Nano)
	state := domain.EntryGettingReady
	why := reason
	if tries > limit {
		state = domain.EntryWaitsForYou
		why = strings.TrimSpace(fmt.Sprintf("Left out by batch clashes %d times already\n%s", limit, reason))
	}
	props := map[string]any{
		"state": state, "stateSince": stamp, "reason": nil, "sendingAt": nil,
		"failsOn": nil, "failsOnCommit": nil, "clashTries": tries, "failClass": ClassClash, "askedAt": stamp,
	}
	if why != "" {
		props["reason"] = why
	}
	if commit != "" {
		props["commit"] = commit
	}
	for _, key := range []string{"readyAt", "readyRunId", "readyCommit", "goesAlong", "offeredAt"} {
		props[key] = nil
	}
	return props
}

// RetryPatch resets counters and stale failure state for a single waiting entry, returning
// it to ready when its prepared commit still matches currentCommit, or getting_ready otherwise.
func RetryPatch(e domain.Record, currentCommit string, at time.Time) map[string]any {
	stamp := at.UTC().Format(time.RFC3339Nano)
	props := map[string]any{
		"stateSince": stamp, "reason": nil, "runId": nil, "sendingAt": nil,
		"failsOn": nil, "failsOnCommit": nil, "goesAlong": nil, "offeredAt": nil,
		"timesAgain": nil, "clashTries": nil, "failClass": nil,
	}
	readyCommit := e.StringProp("readyCommit")
	sameCommit := currentCommit == "" || currentCommit == readyCommit
	if e.StringProp("readyAt") != "" && (e.StringProp("branch") == "" || readyCommit != "" && sameCommit) {
		props["state"], props["readyAt"] = domain.EntryReady, stamp
		return props
	}
	props["state"], props["askedAt"] = domain.EntryGettingReady, stamp
	props["readyAt"], props["readyRunId"], props["readyCommit"] = nil, nil, nil
	if currentCommit != "" {
		props["commit"] = currentCommit
	}
	return props
}

// SetClass writes a non-empty failure class onto props, or nil when empty.
func SetClass(props map[string]any, class string) {
	if class == "" {
		props["failClass"] = nil
		return
	}
	props["failClass"] = class
}

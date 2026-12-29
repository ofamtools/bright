package recover

import (
	"fmt"
	"strings"
	"time"
)

// DefaultSilentAutoRetrySec is the default silence threshold before automatic
// fresh-agent recovery triggers when a step enables autoFreshRetries.
const DefaultSilentAutoRetrySec = 120

// Structured failure classes preserved before step output truncation.
const (
	ClassInfra       = "infra"
	ClassFlake       = "flake"
	ClassClash       = "clash"
	ClassAgentSilent = "agent_silent"
	ClassCode        = "code"
)

// Budget tracks automatic fresh-agent recovery attempts and silence timing for one agent step.
// Strictly encapsulated: zero exported fields.
type Budget struct {
	limit       int
	used        int
	silentAfter time.Duration
	silentSince time.Time
}

// NewBudget creates a recovery budget from step configuration.
// When retries <= 0, automatic recovery is disabled.
func NewBudget(retries, silentSec int) *Budget {
	if retries <= 0 {
		return &Budget{}
	}
	if silentSec <= 0 {
		silentSec = DefaultSilentAutoRetrySec
	}
	return &Budget{
		limit:       retries,
		silentAfter: time.Duration(silentSec) * time.Second,
	}
}

// ResetSilence clears the silence clock at the start of a fresh wait.
func (b *Budget) ResetSilence() {
	if b != nil {
		b.silentSince = time.Time{}
	}
}

// Used reports how many automatic fresh-agent retries have been consumed.
func (b *Budget) Used() int {
	if b == nil {
		return 0
	}
	return b.used
}

// Limit reports the maximum configured automatic fresh-agent retries.
func (b *Budget) Limit() int {
	if b == nil {
		return 0
	}
	return b.limit
}

// OnPaneGone consumes one automatic retry when a strict agent pane exits without completing the step.
func (b *Budget) OnPaneGone(harness, paneID string) (string, bool) {
	if b == nil || b.limit <= 0 || b.used >= b.limit {
		return "", false
	}
	b.silentSince = time.Time{}
	b.used++
	return fmt.Sprintf("Auto-fresh recovery (%d/%d): %s pane %s exited without completing the step.", b.used, b.limit, harness, paneID), true
}

// OnTick observes pane activity and consumes one automatic retry after sustained silence with
// zero background work and zero user input. bgCheck is called lazily once silentAfter elapses.
func (b *Budget) OnTick(now time.Time, active, bgKnown, userActive bool, bgCheck func() bool, harness, paneID string) (string, bool) {
	if b == nil || b.limit <= 0 || b.used >= b.limit {
		return "", false
	}
	if active || bgKnown || userActive {
		b.silentSince = time.Time{}
		return "", false
	}
	if b.silentSince.IsZero() {
		b.silentSince = now
		return "", false
	}
	if now.Sub(b.silentSince) < b.silentAfter {
		return "", false
	}
	if bgCheck != nil && bgCheck() {
		b.silentSince = now
		return "", false
	}
	b.silentSince = time.Time{}
	b.used++
	return fmt.Sprintf("Auto-fresh recovery (%d/%d): %s in %s stayed silent for %s without completing the step.", b.used, b.limit, harness, paneID, b.silentAfter), true
}

var clashPatterns = []string{
	"conflict (",
	"merge conflict",
	"clashes with",
	"does it clash",
	"unmerged files",
	"<<<<<<<",
	"fix conflicts and then commit",
	"needs merge",
	"patch failed",
	"cannot apply",
}

var agentSilentPatterns = []string{
	"stayed silent",
	"without completing the step",
	"stopped without an answer",
	"closed and nothing was said",
	"not with one of its answers",
	"no agent can be asked",
	"pane closed",
	"exited with code",
}

var flakePatterns = []string{
	"data race",
	"test timed out",
	"flaky",
	"temporarily unavailable",
	"eagain",
	"broken pipe",
	"connection reset by peer",
	"frame budget",
}

var infraPatterns = []string{
	"connection refused",
	"no such host",
	"dial tcp",
	"i/o timeout",
	"tls handshake",
	"could not resolve host",
	"unable to access",
	"http 502",
	"http 503",
	"http 504",
	"rate limit",
	"429 too many requests",
	"no space left on device",
	"disk full",
	"sqlite_busy",
	"database is locked",
	"permission denied",
	"exec format error",
	"cannot allocate memory",
	"out of memory",
	"exit status 137",
	"context deadline exceeded",
	"git fetch",
	"authentication failed",
	"token expired",
}

// Classify categorizes a step failure from its full pre-truncation output and error.
func Classify(output string, err error) string {
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	if strings.TrimSpace(output) == "" && strings.TrimSpace(errText) == "" {
		return ""
	}
	combined := strings.ToLower(output + "\n" + errText)
	switch {
	case matchesAny(combined, clashPatterns):
		return ClassClash
	case matchesAny(combined, agentSilentPatterns):
		return ClassAgentSilent
	case matchesAny(combined, flakePatterns):
		return ClassFlake
	case matchesAny(combined, infraPatterns):
		return ClassInfra
	default:
		return ClassCode
	}
}

func matchesAny(text string, patterns []string) bool {
	for _, p := range patterns {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

// LastLines returns up to maxLines trailing non-empty trimmed lines of text.
func LastLines(text string, maxLines int) string {
	var kept []string
	for _, l := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			kept = append(kept, t)
		}
	}
	if len(kept) > maxLines {
		kept = kept[len(kept)-maxLines:]
	}
	return strings.Join(kept, "\n")
}

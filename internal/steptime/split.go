// Package steptime reads from the output of a step how long it waited and how long it worked.
package steptime

import (
	"regexp"
	"strconv"
	"time"
)

var (
	heavyTimingRe = regexp.MustCompile(`waited\s+(\d+)(ms|s)\s+ran\s+(\d+)(ms|s)`)
	waitMsRe      = regexp.MustCompile(`(?i)\bwait_?ms[=:]\s*(\d+)`)
	workMsRe      = regexp.MustCompile(`(?i)\bwork_?ms[=:]\s*(\d+)`)
)

// Split splits the time of an attempt into what it waited for a lock and what it worked, in
// milliseconds. What the output says about that counts before the wait that was observed.
func Split(output string, total, observedWait time.Duration) (waitMs, workMs int64) {
	totalMs := max(int64(0), total.Milliseconds())
	toMs := func(raw, unit string) int64 {
		n, _ := strconv.ParseInt(raw, 10, 64)
		if unit == "s" {
			return n * 1000
		}
		return n
	}
	if m := heavyTimingRe.FindStringSubmatch(output); len(m) == 5 {
		return toMs(m[1], m[2]), toMs(m[3], m[4])
	}
	wm, rm := waitMsRe.FindStringSubmatch(output), workMsRe.FindStringSubmatch(output)
	if len(wm) == 2 || len(rm) == 2 {
		if len(wm) == 2 {
			waitMs = toMs(wm[1], "ms")
		}
		if len(rm) == 2 {
			workMs = toMs(rm[1], "ms")
		}
		if len(rm) != 2 && totalMs > 0 {
			workMs = max(int64(0), totalMs-waitMs)
		} else if len(wm) != 2 && totalMs > 0 {
			waitMs = max(int64(0), totalMs-workMs)
		}
		return max(int64(0), waitMs), max(int64(0), workMs)
	}
	waitMs = min(max(int64(0), observedWait.Milliseconds()), max(totalMs, int64(0)))
	if totalMs == 0 {
		waitMs = max(int64(0), observedWait.Milliseconds())
	}
	return waitMs, max(int64(0), totalMs-waitMs)
}

// Package workqueue implements tag-driven autonomous work queues (#idle, #ready,
// custom tag queues) with host keyboard/mouse idle detection, active-agent slot caps,
// CPU/RAM/disk load guards, planning-first sub-item dispatch, and periodic stall
// detection + auto-drain for release queues.
package workqueue

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// IdleFunc reports how long the host keyboard and mouse have been idle.
type IdleFunc func(ctx context.Context) (time.Duration, bool)

// HostIdleTime reads the OS-wide keyboard and mouse idle duration.
// On macOS it queries IOHIDSystem's HIDIdleTime via ioreg (fast, no permissions).
// On Linux it falls back to xprintidle if installed.
func HostIdleTime(ctx context.Context) (time.Duration, bool) {
	if domain.Env("NO_EXEC") == "1" {
		return 0, false
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.CommandContext(cmdCtx, "ioreg", "-c", "IOHIDSystem").Output()
		if err != nil {
			return 0, false
		}
		return parseIOHIDIdleNanos(out)
	case "linux":
		out, err := exec.CommandContext(cmdCtx, "xprintidle").Output()
		if err != nil {
			return 0, false
		}
		ms, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		if err != nil || ms < 0 {
			return 0, false
		}
		return time.Duration(ms) * time.Millisecond, true
	default:
		return 0, false
	}
}

func parseIOHIDIdleNanos(out []byte) (time.Duration, bool) {
	for _, line := range bytes.Split(out, []byte("\n")) {
		if !bytes.Contains(line, []byte("HIDIdleTime")) {
			continue
		}
		_, rhs, ok := strings.Cut(string(line), "=")
		if !ok {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(rhs))
		if len(fields) == 0 {
			continue
		}
		ns, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || ns < 0 {
			continue
		}
		return time.Duration(ns) * time.Nanosecond, true
	}
	return 0, false
}

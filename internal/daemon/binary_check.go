package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

const (
	// handoffFormat rises when an older daemon could no longer take over the panes.
	handoffFormat = 1
	// checkWithin is long, because macOS looks at a new program before its first start.
	checkWithin = 5 * time.Second
	// readWithin is shorter, so that the owner reads what is wrong with the data.
	readWithin = 3 * time.Second
)

// handoffCheck is what a binary says about a handoff that it could take over.
type handoffCheck struct {
	Format  int    `json:"format"`
	Panes   int    `json:"panes"`
	Version string `json:"version"`
}

// CheckHandoff reads a handoff as a new daemon would, but takes nothing over and leaves the
// file. An upgrade asks the new binary for this first: `bright daemon check --handoff FILE`. It
// also reads the data, and changes nothing there. An older daemon does not say where they are;
// then they are at dbPath.
func CheckHandoff(w io.Writer, path, dbPath string) error {
	h, err := readHandoff(path)
	if err != nil {
		return err
	}
	for _, p := range h.Panes {
		vt.Restore(p.TermState)
	}
	if err := store.Readable(cmp.Or(h.DBPath, dbPath), readWithin); err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(handoffCheck{Format: h.Format, Panes: len(h.Panes), Version: buildinfo.Current().Version})
}

// checkBinary starts the new binary once, while nothing is stopped yet. Its error is for the
// owner.
func checkBinary(ctx context.Context, binary, handoffPath string, panes int) error {
	ctx, cancel := context.WithTimeout(ctx, checkWithin)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "daemon", "check", "--handoff", handoffPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s did not answer within %s", binary, checkWithin)
	}
	if err != nil && cmd.ProcessState == nil {
		return err // it names the binary
	}
	if strings.Contains(said.String(), "unknown daemon subcommand") {
		return fmt.Errorf("%s is an older version that cannot say if it can take over the panes", binary)
	}
	if err != nil {
		line, _, _ := strings.Cut(strings.TrimSpace(said.String()), "\n")
		return fmt.Errorf("%s failed: %s", binary, cmp.Or(line, err.Error()))
	}
	var got handoffCheck
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		return fmt.Errorf("%s ended without an answer", binary)
	}
	if got.Format != handoffFormat || got.Panes != panes {
		return fmt.Errorf("%s cannot take over the panes: it read %d of %d", binary, got.Panes, panes)
	}
	return nil
}

func readHandoff(path string) (*daemonHandoff, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read daemon handoff %s: %w", path, err)
	}
	var h daemonHandoff
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("parse daemon handoff %s: %w", path, err)
	}
	if h.Format > handoffFormat {
		return nil, fmt.Errorf("the handoff has format %d, this version reads up to %d", h.Format, handoffFormat)
	}
	return &h, nil
}

// notUpgraded is what the owner reads after an upgrade that did not happen.
func notUpgraded(reason error) string {
	return fmt.Sprintf("The daemon stays on %s and all panes live on: %v", cmp.Or(buildinfo.Current().Version, "its version"), reason)
}

// Package audio provides cross-platform OS audio device, media playback, and
// Phase-1 speech dictation backends with zero CGO dependencies.
package audio

import (
	"context"
	"os/exec"
)

// runCommand is the single reviewed subprocess choke point for short-lived OS audio,
// media, and STT commands (registered in internal/archtest/program_starts.json).
func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}

// startCommand creates a managed child command (e.g. ffmpeg/rec audio capture) through
// the single reviewed subprocess choke point (registered in program_starts.json).
func startCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

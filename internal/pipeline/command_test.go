package pipeline

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestWhatACommandWritesIsToldWhileItRuns(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "go"), 0o600); err != nil {
		t.Fatal(err)
	}
	told := make(chan string, 9)
	ended := make(chan string, 1)
	go func() {
		out, err := runCommand(t.Context(), anyStart, StepSpec{Command: "echo first; read x < go; echo $x"}, dir, nil, func(tail string) { told <- tail })
		if err != nil {
			t.Error(err)
		}
		ended <- out
	}()
	if tail := <-told; tail != "first" {
		t.Errorf("it told %q", tail)
	}
	select {
	case <-ended:
		t.Fatal("it did not wait")
	default:
	}
	if out, err := runCommand(t.Context(), anyStart, StepSpec{Command: "echo second > go"}, dir, nil, nil); err != nil {
		t.Fatal(err, out)
	}
	if out := <-ended; out != "first\nsecond" {
		t.Errorf("all of it is %q", out)
	}
}

// Of the programs here one does not listen to the first signal, one has a group of its own, and one
// lost its parent.
func TestAStopEndsAllProgramsOfACommand(t *testing.T) {
	command := `sh -c 'trap "" TERM; echo $$; while :; do sleep 60; done' &
perl -e 'setpgrp; $| = 1; print "$$\n"; sleep 60' &
(sh -c 'echo $$; exec sleep 60' &)
wait`
	ctx, cancel := context.WithCancel(t.Context())
	out := newLiveOutput(nil)
	three := make(chan struct{})
	go func() {
		for strings.Count(out.tail(), "\n") < 2 {
			<-out.news
		}
		close(three)
	}()
	ended := make(chan error, 1)
	go func() {
		_, err := runCommandInto(ctx, anyStart, StepSpec{Command: command}, t.TempDir(), nil, out)
		ended <- err
	}()
	<-three
	pids := strings.Fields(out.tail())
	cancel()
	select {
	case err := <-ended:
		if err != context.Canceled {
			t.Errorf("it ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the step did not end")
	}
	for _, text := range pids {
		pid, _ := strconv.Atoi(text)
		for end := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Errorf("the program %d still runs", pid)
				_ = syscall.Kill(pid, syscall.SIGKILL)
				break
			}
		}
	}
}

func TestACleanEnvironment(t *testing.T) {
	t.Setenv("MABUCHII_PANE_ID", "of-the-daemon")
	step := StepSpec{Command: `echo "$MABUCHII_PANE_ID$MABUCHII_RUN_ID" "${RUN_VALUE_1}" "${HOME:+home}"`, ValueEnv: []string{"RUN_VALUE_1=v"}}
	for clean, want := range map[bool]string{true: "v home", false: "of-the-daemonr v home"} {
		step.CleanEnv = clean
		if out, err := runCommand(t.Context(), anyStart, step, t.TempDir(), []string{"MABUCHII_RUN_ID=r"}, nil); err != nil || out != want {
			t.Errorf("clean %v: %q, %v", clean, out, err)
		}
	}
}

// anyStart lets every command start.
func anyStart(context.Context, domain.ProgramStart) error { return nil }

package mux

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bright/internal/domain"
)

type testRules struct {
	list atomic.Pointer[domain.OffLimits]
}

func (r *testRules) set(list string) {
	l := domain.NewOffLimits(list, nil, nil)
	r.list.Store(&l)
}
func (r *testRules) MayStart(start domain.ProgramStart) error { return r.list.Load().Check(start) }
func (r *testRules) NoteFor(told string) (note, now string)   { return r.list.Load().NewsSince(told) }

func TestPanesFollowTheListOfWhatIsOffLimits(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	got := filepath.Join(dir, "got")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> "+got+"\ncat >> "+got+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rules := &testRules{}
	rules.set("program:claude")
	m := New(nil)
	defer m.StopAll()
	m.SetStartRules(rules)
	spec := &HarnessSpec{ID: "claude", Title: "Claude", Binary: program}
	for name, opts := range map[string]SpawnOptions{
		"program": {Harness: "claude", HarnessSpec: spec, InitialPrompt: "Fix it"},
		"command": {Harness: "shell", Command: "cd / && " + program},
		"shell":   {Harness: "shell", InitialPrompt: program + " hello"},
	} {
		var blocked *domain.OffLimitsError
		if _, err := m.Spawn(opts); !errors.As(err, &blocked) || blocked.Entry() != "program:claude" || len(m.List()) != 0 {
			t.Errorf("%s: %v, %d panes", name, err, len(m.List()))
		}
	}
	reads := func(want string, times int) string {
		t.Helper()
		var text string
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			raw, _ := os.ReadFile(got)
			if text = string(raw); strings.Count(text, want) == times {
				return text
			}
		}
		t.Fatalf("%q is not there %d times:\n%s", want, times, text)
		return ""
	}
	rules.set("model:opus")
	info, err := m.Spawn(SpawnOptions{Harness: "claude", HarnessSpec: spec, InitialPrompt: "Fix it"})
	if err != nil {
		t.Fatal(err)
	}
	if text := reads("the model opus", 1); !strings.HasPrefix(text, "Fix it\n\n[Off limits on this machine: ") || info.Prompt != strings.TrimSpace(text) {
		t.Errorf("the first prompt is %q, told as %q", text, info.Prompt)
	}
	send := func(text string) {
		t.Helper()
		if err := m.SendLine(info.ID, text, true); err != nil {
			t.Fatal(err)
		}
	}
	send("and the tests")
	reads("and the tests", 1)
	reads("the model opus", 1)
	rules.set("model:sonnet")
	send("/clear all")
	reads("/clear all", 1)
	send("now the docs")
	reads("the model sonnet", 1)
}

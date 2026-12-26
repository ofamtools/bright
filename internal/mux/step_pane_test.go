package mux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheModelReachesTheProgram(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "")
	dir := t.TempDir()
	got, script := filepath.Join(dir, "got"), filepath.Join(dir, "program")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s|' \"$@\" > "+got+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := New(nil)
	t.Cleanup(m.StopAll)
	ended := make(chan string, 8)
	m.SetStateChangeCallback(func(info PaneInfo, _ string) {
		if !info.Alive {
			ended <- info.ID
		}
	})
	for id, want := range map[string]string{"claude": "--model|small|Mend it.|", "codex": "--model|small|Mend it.|", "omp": "--model|small|Mend it.|", "antigravity": "--model|small|-i|Mend it.|"} {
		spec := BuiltinHarness(id)
		spec.Binary = script
		if _, err := m.Spawn(SpawnOptions{Harness: id, HarnessSpec: &spec, Model: "small", InitialPrompt: "Mend it.", Cwd: dir}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("the program does not end")
		}
		if raw, _ := os.ReadFile(got); string(raw) != want {
			t.Errorf("%s was started with %q", id, raw)
		}
	}
	if _, err := m.Spawn(SpawnOptions{Harness: "shell", Model: "small", Cwd: dir}); err == nil || !strings.Contains(err.Error(), "small") {
		t.Errorf("a shell with a model: %v", err)
	}
}

func TestOnlyKeysOfAPersonCountAsTyped(t *testing.T) {
	for keys, want := range map[string]bool{"\x1b[I": false, "\x1b[<64;10;10M": false, "\x1b[A": false, "a": true, "\r": true, "\x1b": true} {
		b := newInputBox(BoxEmpty, "", true)
		b.feed([]byte(keys), time.Now(), scene{dialog: func() bool { return false }})
		if b.everTyped() != want {
			t.Errorf("%q counts as typed: %v", keys, !want)
		}
	}
}

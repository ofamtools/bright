package transcript

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestStepsSayWhereAnAgentWorksNotWhereItLooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "talk.jsonl")
	write := func(text string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	call := func(id, sec, name, input string) string {
		return `{"type":"assistant","timestamp":"2026-12-26T08:00:` + sec + `Z","cwd":"/other","message":{"content":[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}]}}` + "\n"
	}
	write(call("1", "01", "Bash", `{"command":"cd ~/a && go test ./..."}`) +
		`{"type":"user","message":{"content":[{"tool_use_id":"1","type":"tool_result","content":"\"timestamp\":\"no\""}]},"timestamp":"2026-12-26T08:00:09Z"}` + "\n" +
		call("2", "10", "Read", `{"file_path":"/b/x.go"}`) +
		call("3", "11", "Bash", `{"command":"grep -n x /b/x.go"}`) +
		call("4", "12", "Edit", `{"file_path":"/b/x.go"}`))
	r, err := OpenSteps("claude", path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Read(0); err != nil {
		t.Fatal(err)
	}
	s := r.Steps()
	if len(s) != 2 || !slices.Equal(s[0].Dirs, []string{filepath.Join(home, "a")}) || s[0].End.Sub(s[0].Start) != 8*time.Second ||
		!slices.Equal(s[1].Files, []string{"/b/x.go"}) || !s[1].End.IsZero() {
		t.Fatalf("steps = %+v", s)
	}
	write(call("5", "20", "Bash", `{"command":"ls /b"}`) + call("6", "21", "Bash", `{"command":"W=/c; cat > $W/f <<'E'\ncd /d\nE\ngit -C \"$W\" add f"}`) +
		"\n" + call("7", "22", "Bash", `{"command":"go vet ./... 2>/dev/null"}`))
	if err := r.Read(0); err != nil {
		t.Fatal(err)
	}
	if s = r.Steps(); len(s) != 4 || !slices.Equal(s[3].Dirs, []string{"/other"}) || !slices.Equal(s[2].Dirs, []string{"/c", "/c/f"}) {
		t.Errorf("steps = %+v", s)
	}
}

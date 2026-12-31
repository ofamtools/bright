package archtest

import (
	"slices"
	"testing"
)

// Every program that Mabuchii starts passes the list of what is off limits, or stands in
// program_starts.json with the reason why it need not.
func TestEveryProgramStartAsksWhetherItIsOffLimits(t *testing.T) {
	known, err := KnownStarts()
	if err != nil {
		t.Fatal(err)
	}
	found, err := CheckProgramStarts("../..", known)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Error(f)
	}
}

func TestANewWayToStartAProgramIsFound(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"desk/desk.go": `package desk

import run "os/exec"

func good(name string) { mayStart(name); run.Command(name) }
func late(name string) { run.Command(name); mayStart(name) }
func named() { run.Command("git"); run.Command("somebody") }
func byHand() { _ = run.Cmd{} }
func listed(name string) { run.Command(name) }
`})
	got, err := CheckProgramStarts(root, ReviewedStarts{
		Programs:  map[string]string{"git": "no agent"},
		Functions: map[string]string{"desk/desk.go listed": "its own binary", "desk/desk.go gone": "old"},
	})
	want := []string{
		"desk/desk.go byHand: makes an exec.Cmd by hand; use exec.Command, so that it can be checked",
		"desk/desk.go gone: is in program_starts.json, but nothing starts it any more",
		"desk/desk.go late: starts a program without asking whether it is off limits",
		"desk/desk.go named: starts somebody without asking whether it is off limits",
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q (%v)", got, err)
	}
}

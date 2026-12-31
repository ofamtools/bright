package entry

import (
	"os"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/store"
)

func TestHelpAndAPlanWriteNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bright.db")
	t.Setenv("HOME", dir)
	t.Setenv("MABUCHII_DB", path)
	t.Setenv("MABUCHII_SOCKET", filepath.Join(dir, "no.sock"))
	for _, args := range [][]string{{"--help"}, {"help", "topic"}, {"topic", "--help"}, {"view", "set", "--help"}} {
		if err := run(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("%v made a database", args)
		}
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	before, _ := os.ReadFile(path)
	for _, args := range [][]string{{"topic", "sort_older"}, {"topic", "sort_older", "--days", "3"}, {"mcp", "call", "topic.sort_older", "{}"}} {
		if err := run(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the dry run changed the database")
	}
	if asksForHelp([]string{"task", "create", "--title", "--help"}) {
		t.Error("a title is not a call for help: the record would be lost")
	}
	if onlyPlans([]string{"topic", "sort_older", "--run"}) || onlyPlans([]string{"mcp", "call", "topic.sort_older", `{"run":true}`}) {
		t.Error("run must be able to write")
	}
}

package dispatch

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// laundry shares the step "look" between its two pipelines.
const laundry = `{
  "nouns": [{"id": "sock", "plural": "Socks", "properties": [{"name": "title", "type": "string"}, {"name": "colour", "type": "string"}]}],
  "pipelines": [
    {"id": "wash", "title": "Wash", "runs": "any", "steps": [
      {"id": "soak", "name": "Soak", "stepKind": "shell", "command": "echo wet"},
      {"id": "look", "name": "Look", "stepKind": "gate", "expect": "wet"}]},
    {"id": "dry", "title": "Dry", "steps": [
      {"id": "spray", "name": "Spray", "stepKind": "shell", "command": "echo still wet"},
      {"id": "look"},
      {"id": "fold", "name": "Fold", "stepKind": "record", "action": "record.create", "args": {"kind": "sock", "props": {"title": "Folded", "colour": "red"}}}]}],
  "queues": [{"id": "basket", "title": "Basket", "starts": "after_pause", "pauseSec": 120, "readyPipelineId": "wash", "runPipelineId": "dry"}]
}`

// Pipelines with names that Mabuchii has never heard of come from a file and run. What is there when
// the file is read again stays as the owner made it, and only what is missing is added.
func TestPipelinesComeFromAFileAndRun(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, pipeline.NewEngine(st, nil, nil))
	path := filepath.Join(t.TempDir(), "laundry.json")
	if err := os.WriteFile(path, []byte(laundry), 0o600); err != nil {
		t.Fatal(err)
	}
	do := func(action string, args map[string]any) Result {
		t.Helper()
		res, err := d.Execute(ctx, action, args)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return res
	}
	read := func() (added, kept []string) {
		t.Helper()
		data := do("pipeline.read_file", map[string]any{"path": path}).Data.(map[string]any)
		return data["added"].([]string), data["kept"].([]string)
	}
	steps := func(id string) (out []string) {
		pipe, err := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: id})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range pipeline.LoadSteps(ctx, st, pipe) {
			out = append(out, s.Name)
		}
		return out
	}

	added, kept := read()
	if want := []string{"noun:sock", "step:soak", "step:look", "pipeline:wash", "step:spray", "step:fold", "pipeline:dry", "queue:basket"}; !slices.Equal(added, want) || len(kept) != 0 {
		t.Fatalf("added %v, kept %v", added, kept)
	}
	if got := steps("dry"); !slices.Equal(got, []string{"Spray", "Look", "Fold"}) {
		t.Fatalf("dry has the steps %v", got)
	}
	basket, _ := st.Get(ctx, domain.Ref{Kind: "queue", ID: "basket"})
	if basket.IntProp("pauseSec") != 120 || basket.StringProp("runPipelineId") != "dry" {
		t.Errorf("the queue has %v", basket.Props)
	}
	run := do("pipeline.run", map[string]any{"id": "dry"}).Data.(domain.Record)
	socks, _ := st.List(ctx, domain.Query{Kind: "sock"})
	if run.StringProp("status") != "passed" || len(socks) != 1 || socks[0].StringProp("colour") != "red" {
		t.Fatalf("the run is %s, and it made %v", run.StringProp("status"), socks)
	}

	do("pipeline.detach_step", map[string]any{"pipelineId": "wash", "stepId": "look"})
	do("record.set", map[string]any{"kind": "step", "id": "soak", "key": "command", "value": "echo my way"})
	do("record.delete", map[string]any{"kind": "queue", "id": "basket", "permanent": true})
	added, kept = read()
	if !slices.Equal(added, []string{"queue:basket"}) || !slices.Equal(kept, []string{"noun:sock", "pipeline:wash", "pipeline:dry"}) {
		t.Errorf("read again: added %v, kept %v", added, kept)
	}
	soak, _ := st.Get(ctx, domain.Ref{Kind: "step", ID: "soak"})
	if got := steps("wash"); !slices.Equal(got, []string{"Soak"}) || soak.StringProp("command") != "echo my way" {
		t.Errorf("read again: wash has %v, soak runs %q", got, soak.StringProp("command"))
	}

	if _, err := d.Execute(ctx, "pipeline.read_file", map[string]any{"path": path + ".gone"}); err == nil || !strings.Contains(err.Error(), "laundry.json.gone") {
		t.Errorf("a file that is not there: %v", err)
	}
	for command, refused := range map[string]bool{`bash -c 'cat {{what}}'`: true, `bash -c 'cat "$1"' - {{what}}`: false} {
		raw, _ := json.Marshal(map[string]any{"steps": []any{map[string]any{"id": "iron", "name": "Iron", "stepKind": "shell", "command": command}}})
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := d.Execute(ctx, "pipeline.read_file", map[string]any{"path": path})
		_, gone := st.Get(ctx, domain.Ref{Kind: "step", ID: "iron"})
		if (err != nil) != refused || (gone != nil) != refused || refused && !strings.Contains(err.Error(), `"Iron"`) {
			t.Errorf("%s: %v, step: %v", command, err, gone)
		}
		_ = st.Delete(ctx, domain.Ref{Kind: "step", ID: "iron"})
	}
}

// A step sends the work back twice, and the third time another step decides, whatever they are called.
func TestMadeUpAnswersLeadTheWay(t *testing.T) {
	var did []string
	do, _ := readLaundry(t, `{"pipelines": [{"id": "wash", "title": "Wash", "steps": [
		{"id": "soak", "name": "Soak", "stepKind": "record", "action": "made_up.soak"},
		{"id": "look", "name": "Look", "stepKind": "record", "action": "made_up.look",
		 "answers": {"clean": {"go": "on"}, "dirty": {"go": "back", "to": "soak", "times": 2, "then": "granny"}}},
		{"id": "granny", "name": "Ask Granny", "stepKind": "record", "action": "made_up.granny", "onlyWhenSent": true,
		 "answers": {"clean": {"go": "on"}, "dirty": {"go": "end"}}}]}]}`, func(name string) any {
		did = append(did, name)
		return map[string]any{"answer": map[string]string{"look": "dirty", "granny": "clean"}[name]}
	})
	run := do("pipeline.run", map[string]any{"id": "wash"}).Data.(domain.Record)
	if want := []string{"soak", "look", "soak", "look", "soak", "look", "granny"}; run.StringProp("status") != "passed" || !slices.Equal(did, want) {
		t.Fatalf("the run is %s, the steps were %v, want %v", run.StringProp("status"), did, want)
	}
}

// An entry goes into a queue from a file, a run takes it, and it is given back.
func TestAMadeUpQueueGivesAndTakes(t *testing.T) {
	do, st := readLaundry(t, `{
		"pipelines": [{"id": "wash", "title": "Wash"}, {"id": "dry", "title": "Dry", "steps": [
			{"id": "fill", "name": "Fill", "stepKind": "record", "action": "queue.take", "args": {"id": "basket", "runId": "$args.runId"}}]}],
		"queues": [{"id": "basket", "title": "Basket", "starts": "by_key", "readyPipelineId": "wash", "runPipelineId": "dry"}]}`, nil)
	ctx := t.Context()
	do("queue.add", map[string]any{"queueId": "basket", "title": "Socks"})
	entries, err := st.List(ctx, domain.Query{Kind: "queue_entry"})
	if err != nil || len(entries) != 1 {
		t.Fatalf("handed in one thing, and there are %d: %v", len(entries), err)
	}
	entry := entries[0].Ref()
	do("record.set", map[string]any{"kind": entry.Kind, "id": entry.ID, "key": "state", "value": domain.EntryReady})
	run := do("pipeline.run", map[string]any{"id": "dry"}).Data.(domain.Record)
	if got, _ := st.Get(ctx, entry); got.StringProp("state") != domain.EntryTaken || got.StringProp("runId") != run.ID {
		t.Fatalf("the run is %s, and the entry has %v", run.StringProp("status"), got.Props)
	}
	do("queue.give_back", map[string]any{"id": entry.ID, "reason": "a red sock"})
	if got, _ := st.Get(ctx, entry); got.StringProp("state") != domain.EntryGivenBack || got.StringProp("reason") != "a red sock" {
		t.Errorf("given back: %v", got.Props)
	}
}

// readLaundry reads a file with pipelines into a new Mabuchii. madeUp does the actions made_up.NAME.
func readLaundry(t *testing.T, file string, madeUp func(name string) any) (do func(string, map[string]any) Result, st *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	eng := pipeline.NewEngine(st, nil, nil)
	d := New(st, catalog.NewDefault(), nil, eng)
	eng.SetInvoker(func(ctx context.Context, action string, args map[string]any) (any, error) {
		if name, ok := strings.CutPrefix(action, "made_up."); ok {
			return madeUp(name), nil
		}
		res, err := d.Execute(ctx, action, args)
		return res.Data, err
	})
	do = func(action string, args map[string]any) Result {
		t.Helper()
		res, err := d.Execute(t.Context(), action, args)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return res
	}
	path := filepath.Join(t.TempDir(), "laundry.json")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	do("pipeline.read_file", map[string]any{"path": path})
	return do, st
}

// Re-reading a file with sync enabled updates unmodified definitions in place while preserving hand-edited ones.
func TestPipelineReadFileSyncRespectsHandEdits(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, pipeline.NewEngine(st, nil, nil))
	path := filepath.Join(t.TempDir(), "laundry.json")
	if err := os.WriteFile(path, []byte(laundry), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "pipeline.read_file", map[string]any{"path": path, "sync": true}); err != nil {
		t.Fatal(err)
	}
	// Hand-edit step:soak; leave step:spray and queue:basket unmodified.
	if _, err := d.Execute(ctx, "record.set", map[string]any{"kind": "step", "id": "soak", "key": "command", "value": "echo custom"}); err != nil {
		t.Fatal(err)
	}
	updatedFile := strings.ReplaceAll(strings.ReplaceAll(laundry, "echo wet", "echo v2"), "echo still wet", "echo mist")
	if err := os.WriteFile(path, []byte(updatedFile), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := d.Execute(ctx, "pipeline.read_file", map[string]any{"path": path, "sync": true})
	if err != nil {
		t.Fatal(err)
	}
	data := res.Data.(map[string]any)
	if got := data["updated"].([]string); !slices.Equal(got, []string{"step:spray"}) {
		t.Fatalf("updated = %v, want [step:spray]", got)
	}
	if got := data["keptEdited"].([]string); !slices.Equal(got, []string{"step:soak"}) {
		t.Fatalf("keptEdited = %v, want [step:soak]", got)
	}
	spray, _ := st.Get(ctx, domain.Ref{Kind: "step", ID: "spray"})
	soak, _ := st.Get(ctx, domain.Ref{Kind: "step", ID: "soak"})
	if spray.StringProp("command") != "echo mist" || soak.StringProp("command") != "echo custom" {
		t.Fatalf("spray=%q soak=%q", spray.StringProp("command"), soak.StringProp("command"))
	}
}

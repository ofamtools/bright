package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

func TestCLICatalogListPrintsAllActionsAndJSON(t *testing.T) {
	h := newCLI(t)
	wantCount := len(h.runner.catalog.All())

	out, err := h.run("catalog", "list")
	if err != nil {
		t.Fatalf("catalog list: %v", err)
	}
	for _, want := range []string{
		"ID",
		"COMMAND",
		"KEY",
		"MODE",
		"TITLE",
		"catalog.list",
		"catalog list",
		"Inspect action catalog",
		"record.list",
		"record list",
		"noun.list",
		fmt.Sprintf("%d catalog action(s)", wantCount),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("catalog list output missing %q\npreview:\n%s", want, out[:min(len(out), 800)])
		}
	}
	// Every registered action ID must appear on its own row.
	lines := strings.Split(strings.TrimSpace(out), "\n")
	// Header + wantCount rows + blank line + summary line.
	if len(lines) != wantCount+3 {
		t.Errorf("got %d lines, want %d (header + %d actions + blank + summary)", len(lines), wantCount+3, wantCount)
	}

	// Verify --json still outputs the full structured JSON payload.
	jsonOut, err := h.run("catalog", "list", "--json")
	if err != nil {
		t.Fatalf("catalog list --json: %v", err)
	}
	var res struct {
		ActionID string               `json:"actionId"`
		Message  string               `json:"message"`
		Data     []catalog.ActionSpec `json:"data"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &res); err != nil {
		t.Fatalf("unmarshal catalog list --json: %v", err)
	}
	if res.ActionID != "catalog.list" {
		t.Errorf("actionId = %q, want catalog.list", res.ActionID)
	}
	if len(res.Data) != wantCount {
		t.Errorf("json data len = %d, want %d", len(res.Data), wantCount)
	}
}

func TestCLIOtherListCommandsPrintItems(t *testing.T) {
	t.Run("noun list", func(t *testing.T) {
		h := newCLI(t)
		out, err := h.run("noun", "list")
		if err != nil {
			t.Fatalf("noun list: %v", err)
		}
		for _, want := range []string{"KIND", "PLURAL", "DESCRIPTION", "task", "pane", "noun(s)"} {
			if !strings.Contains(out, want) {
				t.Errorf("noun list missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("relation list", func(t *testing.T) {
		h := newCLI(t)
		if _, err := h.st.Relate(context.Background(),
			domain.Ref{Kind: "pane", ID: "pane-x1"},
			"works_on",
			domain.Ref{Kind: "task", ID: "task-08"},
			nil,
		); err != nil {
			t.Fatal(err)
		}
		out, err := h.run("relation", "list", "--kind", "pane", "--id", "pane-x1")
		if err != nil {
			t.Fatalf("relation list: %v", err)
		}
		for _, want := range []string{"FROM", "EDGE", "TO", "pane:pane-x1", "works_on", "task:task-08", "relation(s)"} {
			if !strings.Contains(out, want) {
				t.Errorf("relation list missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("dot list", func(t *testing.T) {
		h := newCLI(t)
		if _, err := h.st.Relate(context.Background(),
			domain.Ref{Kind: "task", ID: "task-08"},
			"has_pane",
			domain.Ref{Kind: "pane", ID: "pane-x1"},
			nil,
		); err != nil {
			t.Fatal(err)
		}
		out, err := h.run("dot", "list", "--kind", "task", "--id", "task-08")
		if err != nil {
			t.Fatalf("dot list: %v", err)
		}
		for _, want := range []string{"REF", "EDGE", "LABEL", "pane:pane-x1", "Main workspace", "linked dots"} {
			if !strings.Contains(out, want) {
				t.Errorf("dot list missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("page tabs", func(t *testing.T) {
		h := newCLI(t)
		out, err := h.run("page", "tabs")
		if err != nil {
			t.Fatalf("page tabs: %v", err)
		}
		for _, want := range []string{"GROUP", "ID", "KIND", "TITLE", "tabs at the"} {
			if !strings.Contains(out, want) {
				t.Errorf("page tabs missing %q:\n%s", want, out)
			}
		}
		// --json still returns the structured pageTabList object.
		jsonOut, err := h.run("page", "tabs", "--json")
		if err != nil {
			t.Fatalf("page tabs --json: %v", err)
		}
		var res struct {
			Data struct {
				Place string           `json:"place"`
				Tabs  []domain.PageRow `json:"tabs"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(jsonOut), &res); err != nil {
			t.Fatalf("unmarshal page tabs --json: %v", err)
		}
		if res.Data.Place == "" || len(res.Data.Tabs) == 0 {
			t.Errorf("unexpected page tabs json: %+v", res.Data)
		}
	})

	t.Run("task tree", func(t *testing.T) {
		h := newCLI(t)
		out, err := h.run("task", "tree", "--id", "task-01")
		if err != nil {
			t.Fatalf("task tree: %v", err)
		}
		for _, want := range []string{"ID", "STATUS", "PRIORITY", "TITLE", "task-01", "Task tree for task-01"} {
			if !strings.Contains(out, want) {
				t.Errorf("task tree missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("record graph", func(t *testing.T) {
		h := newCLI(t)
		if _, err := h.st.Relate(context.Background(),
			domain.Ref{Kind: "pane", ID: "pane-x1"},
			"works_on",
			domain.Ref{Kind: "task", ID: "task-08"},
			nil,
		); err != nil {
			t.Fatal(err)
		}
		out, err := h.run("record", "graph", "--kind", "pane", "--id", "pane-x1")
		if err != nil {
			t.Fatalf("record graph: %v", err)
		}
		for _, want := range []string{"DEPTH", "DIR", "EDGE", "REF", "TITLE", "direct", "works_on", "task:task-08"} {
			if !strings.Contains(out, want) {
				t.Errorf("record graph missing %q:\n%s", want, out)
			}
		}
	})
}

func TestWriteResultAdditionalListTypes(t *testing.T) {
	t.Run("live mux panes", func(t *testing.T) {
		var buf bytes.Buffer
		res := dispatch.Result{
			ActionID: "pane.list",
			Message:  "2 live pane(s)",
			Data: []mux.PaneInfo{
				{ID: "pane-1", Status: "running", Harness: "claude", TaskID: "task-01", Title: "Builder"},
				{ID: "pane-2", Status: "idle", Harness: "codex", Title: "Reviewer"},
			},
		}
		if err := writeResult(&buf, res, false); err != nil {
			t.Fatalf("writeResult: %v", err)
		}
		out := buf.String()
		for _, want := range []string{"ID", "STATUS", "HARNESS", "TASK", "TITLE", "pane-1", "running", "claude", "task-01", "Builder", "pane-2", "Reviewer", "2 live pane(s)"} {
			if !strings.Contains(out, want) {
				t.Errorf("pane list missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("bindings", func(t *testing.T) {
		var buf bytes.Buffer
		res := dispatch.Result{
			ActionID: "binding.list",
			Message:  "1 binding(s)",
			Data: []catalog.DefaultBinding{
				{ID: "b1", Key: "g c", Mode: "normal", Action: "catalog.list", Label: "Catalog"},
			},
		}
		if err := writeResult(&buf, res, false); err != nil {
			t.Fatalf("writeResult: %v", err)
		}
		out := buf.String()
		for _, want := range []string{"KEY", "MODE", "ACTION", "LABEL", "g c", "catalog.list", "Catalog", "1 binding(s)"} {
			if !strings.Contains(out, want) {
				t.Errorf("binding list missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("map slice", func(t *testing.T) {
		var buf bytes.Buffer
		res := dispatch.Result{
			ActionID: "tag.run_action",
			Message:  "Ran task.complete on 1/1 record(s) tagged #ship",
			Data: []map[string]any{
				{"ref": "task:task-01", "title": "Ship Mabuchii", "action": "task.complete", "message": "Completed Ship Mabuchii"},
			},
		}
		if err := writeResult(&buf, res, false); err != nil {
			t.Fatalf("writeResult: %v", err)
		}
		out := buf.String()
		for _, want := range []string{"REF", "TITLE", "ACTION", "MESSAGE", "task:task-01", "Ship Mabuchii", "task.complete", "Completed Ship Mabuchii"} {
			if !strings.Contains(out, want) {
				t.Errorf("map slice missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("empty slices omit header", func(t *testing.T) {
		for name, data := range map[string]any{
			"actions":   []catalog.ActionSpec{},
			"nouns":     []domain.NounSchema{},
			"relations": []domain.Relation{},
			"panes":     []mux.PaneInfo{},
			"dots":      []domain.DotSpec{},
			"maps":      []map[string]any{},
		} {
			var buf bytes.Buffer
			res := dispatch.Result{ActionID: "test.list", Message: "0 item(s)", Data: data}
			if err := writeResult(&buf, res, false); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got := buf.String(); got != "0 item(s)\n" {
				t.Errorf("%s: got %q, want %q", name, got, "0 item(s)\n")
			}
		}
	})
}

func TestAudioStatusPrintsItsTable(t *testing.T) {
	view := domain.AudioView{
		Platform:  "darwin",
		Volume:    domain.AudioVolume{Known: true, OutputVolume: 40, InputVolume: 70, InputMuted: true},
		Media:     []domain.MediaApp{{App: "Music", State: domain.MediaStatePlaying, Title: "Song", Artist: "Band"}},
		Outputs:   []domain.AudioDevice{{Name: "Speakers", Default: true, Transport: "builtin", Channels: 2, SampleRate: 48000}},
		Inputs:    []domain.AudioDevice{{Name: "Desk Mic", Channels: 1, SampleRate: 44100}},
		Dictation: domain.DictationCapability{SetupHint: "install whisper"},
	}
	var out bytes.Buffer
	if err := writeResult(&out, dispatch.Result{Data: view, Message: "summary line"}, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"AUDIO & MEDIA (darwin)",
		"Output volume:  40% (on)   Input volume:  70% (muted)",
		"NOW PLAYING (1)", "Song — Band",
		"OUTPUT DEVICES (1)\n  * Speakers", "2ch 48000Hz",
		"INPUT DEVICES (1)\n    Desk Mic", "1ch 44100Hz",
		"Setup needed: install whisper",
		"summary line",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

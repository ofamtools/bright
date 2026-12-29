package dispatch_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/o-hostkit/audio"
)

func TestARoutedDictationNamesItsPane(t *testing.T) {
	f := newPromptFixture(t, false)
	pane, err := f.st.Create(t.Context(), "pane", "pane-live", map[string]any{"title": "Live Worker", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: pane.ID, Title: "Live Worker", Harness: "claude", Status: "idle", Alive: true})
	said, err := f.st.Create(t.Context(), domain.DictationKind, "", map[string]any{"title": "Hello", "transcript": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.disp.Execute(t.Context(), "dictation.route", map[string]any{"id": said.ID, "route": "pane", "paneId": pane.ID}); err != nil {
		t.Fatal(err)
	}
	got, err := f.st.Get(t.Context(), said.Ref())
	if err != nil || got.StringProp("targetLabel") != "Live Worker" || got.StringProp("targetPaneId") != pane.ID {
		t.Errorf("routed to %q (%s): %v", got.StringProp("targetLabel"), got.StringProp("targetPaneId"), err)
	}
}

type hearsHello struct{ audio.Backend }

func (hearsHello) Transcribe(context.Context, audio.DictationConfig, string) (string, string, error) {
	return "hello there", "fake", nil
}

func TestATranscriptTracksTheBrowsedFileItIsOf(t *testing.T) {
	f := newPromptFixture(t, false)
	f.disp.UseAudioBackend(hearsHello{})
	dir := t.TempDir()
	path, bare := filepath.Join(dir, "talk.wav"), filepath.Join(dir, "bare.wav")
	for _, p := range []string{path, bare} {
		if err := os.WriteFile(p, []byte("sound"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.create("project", "proj", map[string]any{"title": "Talks"})
	f.create("dir", domain.DirRecordID(dir), map[string]any{"title": "talks", "path": dir, "projectId": "proj"})

	res, err := f.disp.Execute(t.Context(), "file.transcribe", map[string]any{"id": domain.FileRecordID(path), "path": path})
	if err != nil {
		t.Fatal(err)
	}
	said := res.Data.(domain.Record)
	file, err := f.st.Get(t.Context(), domain.Ref{Kind: "file", ID: domain.FileRecordID(path)})
	if err != nil {
		t.Fatal(err)
	}
	if !file.BoolProp("tracked") || file.StringProp("projectId") != "proj" || said.StringProp("projectId") != "proj" {
		t.Errorf("file %v, transcript %v", file.Props, said.Props)
	}
	for edge, from := range map[string]domain.Ref{"transcribes": said.Ref(), "in_dir": file.Ref(), "in_project": file.Ref()} {
		if rels, err := f.st.Related(t.Context(), from, edge); err != nil || len(rels) != 1 {
			t.Errorf("%s: %v, %v", edge, rels, err)
		}
	}

	if _, err := f.disp.Execute(t.Context(), "dictation.transcribe", map[string]any{"path": bare}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Get(t.Context(), domain.Ref{Kind: "file", ID: domain.FileRecordID(bare)}); err == nil {
		t.Error("a bare path was tracked")
	}
}

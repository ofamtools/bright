package mdweb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func browse(t *testing.T, h *Handler, dir string) (int, browseListing) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/index/browse?dir="+url.QueryEscape(dir), nil))
	var got browseListing
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec.Code, got
}

func TestIndexBrowseListsFoldersAndDocuments(t *testing.T) {
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, filepath.Join(work, "b.md"), "# B\n")
	mustWriteFile(t, filepath.Join(work, "photo.png"), "x")
	mustWriteFile(t, filepath.Join(work, "Docs", "a.md"), "# A\n")
	mustWriteFile(t, filepath.Join(work, ".notes", "n.md"), "# N\n")
	if err := os.Symlink(filepath.Join(work, "Docs"), filepath.Join(work, "linked")); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(Config{AllowAnyLocalFile: true, IndexPath: "memory"})
	defer h.Close()

	code, got := browse(t, h, work)
	want := []browseEntry{
		{"Docs", filepath.Join(work, "Docs"), true},
		{"linked", filepath.Join(work, "Docs"), true},
		{".notes", filepath.Join(work, ".notes"), true},
		{"b.md", filepath.Join(work, "b.md"), false},
	}
	if code != http.StatusOK || len(got.Entries) != len(want) || got.OtherFiles != 1 || got.Parent != filepath.Dir(work) {
		t.Fatalf("browse = %d %+v", code, got)
	}
	for i := range want {
		if got.Entries[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got.Entries[i], want[i])
		}
	}
	if code, _ := browse(t, h, filepath.Join(work, "gone")); code != http.StatusNotFound {
		t.Errorf("missing folder = %d, want 404", code)
	}
}

func TestIndexBrowseStaysInTheServedFolder(t *testing.T) {
	work := t.TempDir()
	root := filepath.Join(work, "root")
	mustWriteFile(t, filepath.Join(root, "a.md"), "# A\n")
	h := NewHandler(Config{RootDir: root, IndexPath: "memory"})
	defer h.Close()

	if code, got := browse(t, h, ""); code != http.StatusOK || got.Parent != "" || len(got.Entries) != 1 {
		t.Errorf("root = %d %+v", code, got)
	}
	if code, _ := browse(t, h, work); code != http.StatusForbidden {
		t.Errorf("above the root = %d, want 403", code)
	}
}

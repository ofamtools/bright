package domain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFSPathPartsAndDeterministicIDs(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "Guide.MD")
	if err := os.WriteFile(fp, []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	full, dname, bname, ext := FSPathParts(fp, false)
	if full != filepath.Clean(fp) {
		t.Errorf("fullPath = %q, want %q", full, filepath.Clean(fp))
	}
	if dname != filepath.Clean(dir) {
		t.Errorf("dirname = %q, want %q", dname, filepath.Clean(dir))
	}
	if bname != "Guide.MD" {
		t.Errorf("basename = %q, want Guide.MD", bname)
	}
	if ext != ".md" {
		t.Errorf("ext = %q, want .md", ext)
	}

	dfull, ddname, dbname, dext := FSPathParts(dir, true)
	if dfull != filepath.Clean(dir) || ddname != filepath.Dir(filepath.Clean(dir)) || dbname != filepath.Base(filepath.Clean(dir)) || dext != "" {
		t.Errorf("dir parts = (%q, %q, %q, %q)", dfull, ddname, dbname, dext)
	}

	fid1 := FileRecordID(fp)
	fid2 := FileRecordID(filepath.Join(dir, ".", "Guide.MD"))
	if !strings.HasPrefix(fid1, "file-") || fid1 != fid2 {
		t.Errorf("FileRecordID not deterministic: %q vs %q", fid1, fid2)
	}
	did1 := DirRecordID(dir)
	did2 := DirRecordID(dir + string(filepath.Separator))
	if !strings.HasPrefix(did1, "dir-") || did1 != did2 {
		t.Errorf("DirRecordID not deterministic: %q vs %q", did1, did2)
	}
}

func TestBuildFSRecordUntrackedAndTrackedMerge(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "main.go")
	if err := os.WriteFile(fp, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(fp)
	if err != nil {
		t.Fatal(err)
	}

	untracked := BuildFSRecord(fp, false, info, nil)
	if untracked.Kind != "file" || untracked.ID != FileRecordID(fp) {
		t.Fatalf("untracked ref = %s, want file:%s", untracked.Ref(), FileRecordID(fp))
	}
	if untracked.StringProp("path") != filepath.Clean(fp) ||
		untracked.StringProp("dirname") != filepath.Clean(dir) ||
		untracked.StringProp("basename") != "main.go" ||
		untracked.StringProp("ext") != ".go" {
		t.Fatalf("unexpected untracked path props: %+v", untracked.Props)
	}
	if untracked.BoolProp("tracked") || untracked.BoolProp("marked") {
		t.Fatalf("expected tracked=false marked=false, got %+v", untracked.Props)
	}

	stored := Record{
		Kind: "file",
		ID:   FileRecordID(fp),
		Props: map[string]any{
			"title":       "Entrypoint",
			"description": "Custom note",
			"marked":      true,
			"projectId":   "proj-1",
		},
	}
	merged := BuildFSRecord(fp, false, info, &stored)
	if !merged.BoolProp("tracked") || !merged.BoolProp("marked") {
		t.Fatalf("expected tracked=true marked=true, got %+v", merged.Props)
	}
	if merged.StringProp("title") != "Entrypoint" || merged.StringProp("description") != "Custom note" || merged.StringProp("projectId") != "proj-1" {
		t.Fatalf("lost stored props on merge: %+v", merged.Props)
	}
	if merged.StringProp("basename") != "main.go" || merged.StringProp("dirname") != filepath.Clean(dir) {
		t.Fatalf("missing live path props on merge: %+v", merged.Props)
	}
	stored.Props["tracked"] = false
	if kept := BuildFSRecord(fp, false, info, &stored); kept.BoolProp("tracked") {
		t.Fatalf("tracked=false was overwritten: %+v", kept.Props)
	}
}

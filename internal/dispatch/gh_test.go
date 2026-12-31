package dispatch_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func writeFakeGH(t *testing.T, dir, logPath, scriptBody string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	binPath := filepath.Join(dir, "gh")
	content := "#!/bin/sh\n" +
		"printf 'PWD=%s\\nGH_CONFIG_DIR=%s\\nGH_HOST=%s\\nARGS=%s\\n' \"$PWD\" \"$GH_CONFIG_DIR\" \"$GH_HOST\" \"$*\" > \"" + logPath + "\"\n" +
		scriptBody + "\n"
	if err := os.WriteFile(binPath, []byte(content), 0o755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	return binPath
}

func TestGHSettingsSeeded(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, id := range []string{domain.GHBinSetting, domain.GHCwdSetting, domain.GHConfigDirSetting, domain.GHHostSetting} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			t.Fatalf("expected seeded setting %s: %v", id, err)
		}
		if rec.StringProp("category") != "git" {
			t.Errorf("setting %s category = %q, want git", id, rec.StringProp("category"))
		}
		if rec.StringProp("valueType") != "string" {
			t.Errorf("setting %s valueType = %q, want string", id, rec.StringProp("valueType"))
		}
	}
}

func TestGHConfigurableBinCwdConfigDirAndHost(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "0")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	tmp := t.TempDir()
	if eval, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = eval
	}
	binDir := filepath.Join(tmp, "custom-gh-bin")
	workDir := filepath.Join(tmp, "work-dir")
	cfgDir := filepath.Join(tmp, "gh-cfg")
	for _, d := range []string{workDir, cfgDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "hosts.yml"), []byte("ghe.example.com:\n    user: octo-work\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(tmp, "gh.log")
	writeFakeGH(t, binDir, logPath, `echo " 1 file changed, 2 insertions(+)"`)

	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHBinSetting}, "value", binDir)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHCwdSetting}, "value", workDir)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHConfigDirSetting}, "value", cfgDir)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHHostSetting}, "value", "ghe.example.com")

	prRec, err := st.Create(ctx, "pr", "pr-42", map[string]any{
		"title":  "Fix auth",
		"repo":   "acme/app",
		"number": 42,
		"url":    "https://ghe.example.com/acme/app/pull/42",
		"status": "open",
	})
	if err != nil {
		t.Fatalf("create pr: %v", err)
	}

	disp := dispatch.New(st, catalog.NewDefault(), nil, nil)
	res, err := disp.Execute(ctx, "pr.diff", map[string]any{"id": prRec.ID})
	if err != nil {
		t.Fatalf("pr.diff: %v", err)
	}
	if !strings.Contains(res.Message, "diff loaded") {
		t.Fatalf("expected diff loaded from custom gh, got %q (warnings=%v)", res.Message, res.Warnings)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read gh log: %v", err)
	}
	got := string(raw)
	for _, want := range []string{
		"PWD=" + workDir,
		"GH_CONFIG_DIR=" + cfgDir,
		"GH_HOST=ghe.example.com",
		"ARGS=pr diff 42 -R acme/app --stat",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("gh log missing %q:\n%s", want, got)
		}
	}

	// PlanPullApproval reads the active account from gh.config_dir + gh.host.
	plan, err := disp.PlanPullApproval(ctx, prRec.ID)
	if err != nil {
		t.Fatalf("PlanPullApproval: %v", err)
	}
	if plan.Account != "octo-work" {
		t.Errorf("PlanPullApproval account = %q, want octo-work", plan.Account)
	}

	// SendPullApproval runs gh pr review with configured bin, cwd, config_dir, and host.
	disp.SetOwner(func() bool { return true })
	wait, err := disp.SendPullApproval(ctx, prRec.ID)
	if err != nil {
		t.Fatalf("SendPullApproval: %v", err)
	}
	if _, err := wait(); err != nil {
		t.Fatalf("wait SendPullApproval: %v", err)
	}
	raw, _ = os.ReadFile(logPath)
	for _, want := range []string{
		"PWD=" + workDir,
		"GH_CONFIG_DIR=" + cfgDir,
		"GH_HOST=ghe.example.com",
		"ARGS=pr review 42 -R acme/app --approve",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("approve gh log missing %q:\n%s", want, string(raw))
		}
	}
}

func TestPRBabysitUsesConfiguredGHAndFallbackCwd(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "0")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	tmp := t.TempDir()
	if eval, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = eval
	}
	binDir := filepath.Join(tmp, "gh-bin")
	workDir := filepath.Join(tmp, "gh-cwd")
	_ = os.MkdirAll(workDir, 0o755)
	logPath := filepath.Join(tmp, "babysit.log")
	writeFakeGH(t, binDir, logPath, `
if [ "$2" = "checks" ]; then
  echo '[{"name":"ci","state":"SUCCESS","bucket":"pass","link":"https://example.com"}]'
fi`)

	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHBinSetting}, "value", filepath.Join(binDir, "gh"))
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHCwdSetting}, "value", workDir)

	prRec, err := st.Create(ctx, "pr", "pr-99", map[string]any{
		"title":  "Babysit test",
		"url":    "https://github.com/acme/app/pull/99",
		"draft":  true,
		"status": "draft",
	})
	if err != nil {
		t.Fatalf("create pr: %v", err)
	}

	disp := dispatch.New(st, catalog.NewDefault(), nil, nil)
	res, err := disp.Execute(ctx, "pr.babysit", map[string]any{
		"id":             prRec.ID,
		"readyOnGreen":   true,
		"pollSeconds":    1,
		"timeoutSeconds": 5,
	})
	if err != nil {
		t.Fatalf("pr.babysit: %v", err)
	}
	if !strings.Contains(res.Message, "CI green") {
		t.Fatalf("unexpected message: %q", res.Message)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read babysit log: %v", err)
	}
	if !strings.Contains(string(raw), "PWD="+workDir) {
		t.Errorf("expected babysit gh to run in %s, got:\n%s", workDir, string(raw))
	}
}

func TestPRDiffSurfacesGHErrorWarningWithBinAndDir(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "0")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	tmp := t.TempDir()
	if eval, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = eval
	}
	binDir := filepath.Join(tmp, "gh-fail")
	workDir := filepath.Join(tmp, "wrong-dir")
	_ = os.MkdirAll(workDir, 0o755)
	logPath := filepath.Join(tmp, "fail.log")
	ghPath := writeFakeGH(t, binDir, logPath, `echo "To get started with GitHub CLI, please run: gh auth login" >&2; exit 4`)

	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHBinSetting}, "value", ghPath)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.GHCwdSetting}, "value", workDir)

	prRec, _ := st.Create(ctx, "pr", "pr-77", map[string]any{
		"title":  "Auth fail",
		"repo":   "acme/app",
		"number": 77,
	})
	disp := dispatch.New(st, catalog.NewDefault(), nil, nil)
	res, err := disp.Execute(ctx, "pr.diff", map[string]any{"id": prRec.ID})
	if err != nil {
		t.Fatalf("pr.diff should fall back softly, got err: %v", err)
	}
	joined := strings.Join(res.Warnings, "\n")
	for _, want := range []string{ghPath, workDir, "gh auth login"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected warning to include %q, got %v", want, res.Warnings)
		}
	}
}

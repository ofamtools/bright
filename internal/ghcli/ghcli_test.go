package ghcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveBinAcceptsExecutableOrDirectory(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "gh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveBin(Config{Bin: dir})
	if err != nil || got != bin {
		t.Fatalf("ResolveBin(dir) = (%q, %v), want %q", got, err, bin)
	}
	got, err = ResolveBin(Config{Bin: bin})
	if err != nil || got != bin {
		t.Fatalf("ResolveBin(bin) = (%q, %v), want %q", got, err, bin)
	}
	if _, err := ResolveBin(Config{Bin: filepath.Join(dir, "missing-gh")}); err == nil {
		t.Fatal("expected error for missing gh path")
	}
}

func TestConfigDirAndHostPrecedence(t *testing.T) {
	t.Setenv("GH_CONFIG_DIR", "/env/gh")
	t.Setenv("GH_HOST", "env.example.com")
	if dir, err := ConfigDir(Config{ConfigDir: "/cfg/gh"}); err != nil || dir != "/cfg/gh" {
		t.Fatalf("ConfigDir(cfg) = (%q, %v)", dir, err)
	}
	if dir, err := ConfigDir(Config{}); err != nil || dir != "/env/gh" {
		t.Fatalf("ConfigDir(env) = (%q, %v)", dir, err)
	}
	if got := Host(Config{Host: "ghe.corp.test"}); got != "ghe.corp.test" {
		t.Fatalf("Host(cfg) = %q", got)
	}
	if got := Host(Config{}); got != "env.example.com" {
		t.Fatalf("Host(env) = %q", got)
	}
	t.Setenv("GH_HOST", "")
	if got := Host(Config{}); got != "github.com" {
		t.Fatalf("Host(default) = %q", got)
	}
}

func TestHostLoginsForCustomHost(t *testing.T) {
	hosts := `github.com:
    user: personal
ghe.corp.test:
    users:
        corp-alt:
        corp-main:
    user: corp-main
`
	if got := strings.Join(HostLogins(hosts, "ghe.corp.test"), " "); got != "corp-main corp-alt" {
		t.Fatalf("ghe logins = %q", got)
	}
	if got := strings.Join(HostLogins(hosts, ""), " "); got != "personal" {
		t.Fatalf("default logins = %q", got)
	}
}

func TestCommandAppliesBinCwdAndEnvOverrides(t *testing.T) {
	tmp := t.TempDir()
	if eval, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = eval
	}
	binDir := filepath.Join(tmp, "bin")
	workDir := filepath.Join(tmp, "work")
	cfgDir := filepath.Join(tmp, "cfg")
	for _, d := range []string{binDir, workDir, cfgDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\nprintf 'PWD=%s|CFG=%s|HOST=%s|ARGS=%s\\n' \"$PWD\" \"$GH_CONFIG_DIR\" \"$GH_HOST\" \"$*\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", "/old/cfg")
	t.Setenv("GH_HOST", "old.example.com")

	cmd, bin, err := Command(context.Background(), Config{
		Bin:       binDir,
		Cwd:       workDir,
		ConfigDir: cfgDir,
		Host:      "ghe.corp.test",
	}, "", "auth", "status")
	if err != nil {
		t.Fatalf("Command: %v", err)
	}
	if bin != filepath.Join(binDir, "gh") {
		t.Fatalf("bin = %q", bin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run fake gh: %v (%s)", err, out)
	}
	want := "PWD=" + workDir + "|CFG=" + cfgDir + "|HOST=ghe.corp.test|ARGS=auth status"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

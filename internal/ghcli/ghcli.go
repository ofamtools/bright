// Package ghcli centralizes how Bright locates, configures, and invokes the GitHub CLI (gh)
// and reads gh's own hosts.yml configuration.
package ghcli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"bright/internal/domain"
)

// Config holds the user-configurable gh settings (each field is optional; empty inherits defaults).
type Config struct {
	Bin       string // setting:gh.bin — path to gh executable, folder containing gh, or binary name on PATH
	Cwd       string // setting:gh.cwd — working directory for gh commands
	ConfigDir string // setting:gh.config_dir — GH_CONFIG_DIR override
	Host      string // setting:gh.host — GH_HOST override (default github.com)
}

// ResolveBin resolves the gh executable path from cfg.Bin (accepting an executable path,
// a directory containing gh, or a command name on PATH), or LookPath("gh") when empty.
func ResolveBin(cfg Config) (string, error) {
	raw := strings.TrimSpace(cfg.Bin)
	if raw == "" {
		return exec.LookPath("gh")
	}
	resolved := domain.ResolveCwd(raw)
	if info, err := os.Stat(resolved); err == nil && info.IsDir() {
		resolved = filepath.Join(resolved, "gh")
	}
	return exec.LookPath(resolved)
}

// ConfigDir returns the directory where gh stores hosts.yml:
// cfg.ConfigDir -> $GH_CONFIG_DIR -> $XDG_CONFIG_HOME/gh -> ~/.config/gh.
func ConfigDir(cfg Config) (string, error) {
	if raw := strings.TrimSpace(cfg.ConfigDir); raw != "" {
		return domain.ResolveCwd(raw), nil
	}
	if dir := strings.TrimSpace(os.Getenv("GH_CONFIG_DIR")); dir != "" {
		return domain.ResolveCwd(dir), nil
	}
	base := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "gh"), nil
}

// Host returns the GitHub hostname: cfg.Host -> $GH_HOST -> "github.com".
func Host(cfg Config) string {
	if h := strings.TrimSpace(cfg.Host); h != "" {
		return h
	}
	if h := strings.TrimSpace(os.Getenv("GH_HOST")); h != "" {
		return h
	}
	return "github.com"
}

// Command builds an exec.Cmd for gh honoring cfg.Bin, cfg.Cwd (when dir is empty),
// cfg.ConfigDir (GH_CONFIG_DIR), and cfg.Host (GH_HOST).
func Command(ctx context.Context, cfg Config, dir string, args ...string) (*exec.Cmd, string, error) {
	bin, err := ResolveBin(cfg)
	if err != nil {
		return nil, "", fmt.Errorf("gh executable not found (%w)", err)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if resolvedDir := strings.TrimSpace(domain.ResolveCwd(dir)); resolvedDir != "" {
		cmd.Dir = resolvedDir
	} else if cfgDir := strings.TrimSpace(domain.ResolveCwd(cfg.Cwd)); cfgDir != "" {
		cmd.Dir = cfgDir
	}
	overrides := map[string]string{}
	if cfgDir := strings.TrimSpace(cfg.ConfigDir); cfgDir != "" {
		overrides["GH_CONFIG_DIR"] = domain.ResolveCwd(cfgDir)
	}
	if host := strings.TrimSpace(cfg.Host); host != "" {
		overrides["GH_HOST"] = host
	}
	if len(overrides) > 0 {
		cmd.Env = applyEnvOverrides(os.Environ(), overrides)
	}
	return cmd, bin, nil
}

// HostLogins parses the logins for host (default "github.com") from gh's hosts.yml text,
// placing the active user first.
func HostLogins(hosts, host string) []string {
	if strings.TrimSpace(host) == "" {
		host = "github.com"
	}
	wantHeader := host + ":"
	var out []string
	active, inHost, inUsers := "", false, false
	for _, line := range strings.Split(hosts, "\n") {
		trim := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		switch {
		case trim == "" || strings.HasPrefix(trim, "#"):
		case indent == 0:
			inHost, inUsers = trim == wantHeader, false
		case !inHost:
		case trim == "users:":
			inUsers = true
		case strings.HasPrefix(trim, "user:"):
			active, inUsers = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trim, "user:")), `"'`), false
		case inUsers && indent >= 8 && strings.HasSuffix(trim, ":") && !strings.Contains(strings.TrimSuffix(trim, ":"), ":"):
			out = append(out, strings.TrimSuffix(trim, ":"))
		case inUsers && indent < 8:
			inUsers = false
		}
	}
	if active != "" {
		rest := []string{active}
		for _, name := range out {
			if name != active {
				rest = append(rest, name)
			}
		}
		out = rest
	}
	return out
}

// ActiveLogin reads the active login for Host(cfg) from hosts.yml without contacting GitHub.
// Returns "" when an env token overrides hosts.yml or when no active login is found.
func ActiveLogin(cfg Config, mayReadDefault bool) string {
	if os.Getenv("GH_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" {
		return ""
	}
	if strings.TrimSpace(cfg.ConfigDir) == "" && strings.TrimSpace(os.Getenv("GH_CONFIG_DIR")) == "" && !mayReadDefault {
		return ""
	}
	dir, err := ConfigDir(cfg)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil {
		return ""
	}
	logins := HostLogins(string(data), Host(cfg))
	if len(logins) == 0 {
		return ""
	}
	return logins[0]
}

func applyEnvOverrides(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	seen := make(map[string]bool, len(overrides))
	for _, kv := range base {
		key, _, ok := strings.Cut(kv, "=")
		if ok {
			if val, replace := overrides[key]; replace {
				if !seen[key] {
					out = append(out, key+"="+val)
					seen[key] = true
				}
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		if !seen[k] {
			out = append(out, k+"="+v)
		}
	}
	return out
}

package domain

import (
	"os"
	"path/filepath"
	"strings"
)

// Env returns the trimmed value of MABUCHII_<suffix>, falling back to MAB_<suffix>.
func Env(suffix string) string { return EnvFrom(os.Getenv, suffix) }

// EnvFrom returns the trimmed value of MABUCHII_<suffix>, falling back to MAB_<suffix>, using getenv.
func EnvFrom(getenv func(string) string, suffix string) string {
	if v := strings.TrimSpace(getenv("MABUCHII_" + suffix)); v != "" {
		return v
	}
	return strings.TrimSpace(getenv("MAB_" + suffix))
}

// DualEnv returns both MAB_<suffix>=val and MABUCHII_<suffix>=val pairs for spawned child processes.
func DualEnv(suffix, val string) []string {
	return []string{"MAB_" + suffix + "=" + val, "MABUCHII_" + suffix + "=" + val}
}

// DefaultDBPath returns the Mabuchii SQLite path for home, preserving an existing legacy
// ~/.local/share/bright/bright.db when no ~/.local/share/mabuchii/mabuchii.db exists yet.
func DefaultDBPath(home string) string {
	modern := filepath.Join(home, ".local", "share", "mabuchii", "mabuchii.db")
	if _, err := os.Stat(modern); err == nil {
		return modern
	}
	legacy := filepath.Join(home, ".local", "share", "bright", "bright.db")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return modern
}

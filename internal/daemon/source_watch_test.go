package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// A test that starts a Server must not read GitHub with the login of whoever runs the test.
func TestAServerReadsGitHubOnlyWhenItIsAllowedTo(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	gh := filepath.Join(dir, "gh")
	if err := os.WriteFile(gh, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hosts := "github.com:\n    users:\n        made-up:\n    user: made-up\n"
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(hosts), 0o600); err != nil {
		t.Fatal(err)
	}
	for id, value := range map[string]string{domain.GHBinSetting: gh, domain.GHConfigDirSetting: dir, domain.GHHostSetting: "github.com"} {
		if _, err := st.Upsert(t.Context(), "setting", id, map[string]any{"value": value}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, noExec string
		allowed      bool
		reads        bool
	}{
		{"as a test starts it", "", false, false},
		{"as the program starts it", "", true, true},
		{"MABUCHII_NO_EXEC=0", "0", false, true},
		{"MABUCHII_NO_EXEC=1", "1", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("MABUCHII_NO_EXEC", c.noExec)
			srv := NewServer(st, filepath.Join(dir, "b.sock"))
			if c.allowed {
				srv.AllowGitHub()
			}
			logins, err := srv.gitHub().Accounts(t.Context())
			if c.reads && (err != nil || strings.Join(logins, ",") != "made-up") {
				t.Errorf("the logins are %v, %v", logins, err)
			}
			if !c.reads && (err == nil || !strings.Contains(err.Error(), "may not run gh")) {
				t.Errorf("it read %v, %v", logins, err)
			}
		})
	}
}

package webauth

import (
	"strings"
	"testing"
)

func TestAuthenticateLocalURL(t *testing.T) {
	tok := "abc123token"
	active := "http://127.0.0.1:7420"

	cases := []struct {
		name     string
		target   string
		active   string
		wantAuth bool
	}{
		{"exact active URL", "http://127.0.0.1:7420/page/demo", active, true},
		{"localhost same port", "http://localhost:7420/md/view?file=/tmp/a.md", active, true},
		{"default port when active empty", "http://127.0.0.1:7420/", "", true},
		{"wildcard active accepts loopback on same port", "https://127.0.0.1:8443/upload", "https://0.0.0.0:8443", true},
		{"different local port not authenticated", "http://127.0.0.1:3000/", active, false},
		{"external https URL never gets token", "https://github.com/ofamtools/bright", active, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AuthenticateLocalURL(tc.target, tc.active, tok)
			hasTok := strings.Contains(got, "token="+tok)
			if hasTok != tc.wantAuth {
				t.Fatalf("AuthenticateLocalURL(%q, %q) = %q (hasTok=%v, want %v)", tc.target, tc.active, got, hasTok, tc.wantAuth)
			}
		})
	}
}

func TestSafeNextPath(t *testing.T) {
	if got := SafeNextPath("/md/files/a.md?sort=name"); got != "/md/files/a.md?sort=name" {
		t.Fatalf("SafeNextPath relative = %q", got)
	}
	for _, bad := range []string{"", "//evil.example", "https://evil.example/foo", "/bad\r\nheader"} {
		if got := SafeNextPath(bad); got != "/" {
			t.Fatalf("SafeNextPath(%q) = %q, want /", bad, got)
		}
	}
}

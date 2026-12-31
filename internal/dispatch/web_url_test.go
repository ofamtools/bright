package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/dispatch"
)

func TestRetargetAndAuthenticateLocalWebURL(t *testing.T) {
	const (
		active = "http://127.0.0.1:59876"
		tok    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	)

	cases := []struct {
		name   string
		target string
		want   string
	}{
		{
			name:   "stale default port page retargets and authenticates",
			target: "http://127.0.0.1:7420/page/my-audit",
			want:   "http://127.0.0.1:59876/page/my-audit?token=" + tok,
		},
		{
			name:   "stale ephemeral port md file retargets and authenticates",
			target: "http://127.0.0.1:54321/md/files/tmp/report.md",
			want:   "http://127.0.0.1:59876/md/files/tmp/report.md?token=" + tok,
		},
		{
			name:   "localhost on active port normalizes to 127.0.0.1 origin and authenticates",
			target: "http://localhost:59876/page/my-audit",
			want:   "http://127.0.0.1:59876/page/my-audit?token=" + tok,
		},
		{
			name:   "unrelated local dev server untouched without token",
			target: "http://localhost:3000/page/about",
			want:   "http://localhost:3000/page/about",
		},
		{
			name:   "external URL untouched without token",
			target: "https://github.com/ofamtools/mabuchii/pull/1",
			want:   "https://github.com/ofamtools/mabuchii/pull/1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dispatch.AuthenticateLocalWebURL(tc.target, active, tok); got != tc.want {
				t.Fatalf("AuthenticateLocalWebURL(%q) = %q, want %q", tc.target, got, tc.want)
			}
		})
	}
}

func TestDispatcherSetWebInfoFeedsPageOpenBrowser(t *testing.T) {
	st, _, d := newGateway(t, nil)
	ctx := context.Background()
	if _, err := st.Create(ctx, "page", "page-web-test", map[string]any{"title": "Web Audit"}); err != nil {
		t.Fatalf("create page: %v", err)
	}
	d.SetWebInfo(func() (string, string) {
		return "http://127.0.0.1:59876", "abcdef0123456789abcdef0123456789"
	})

	res, err := d.Execute(ctx, "page.open_browser", map[string]any{"id": "page-web-test"})
	if err != nil {
		t.Fatalf("page.open_browser: %v", err)
	}
	done, _ := res.Data.(map[string]any)
	gotURL, _ := done["url"].(string)
	if gotURL != "http://127.0.0.1:59876/page/page-web-test" {
		t.Fatalf("page.open_browser url = %q, want live webInfo URL", gotURL)
	}
	if strings.Contains(res.Message, "abcdef0123456789") {
		t.Fatalf("page.open_browser message leaked auth token: %q", res.Message)
	}
}

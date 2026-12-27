package github

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bright/internal/ghcli"
)

const hosts = `example.test:
    user: other
github.com:
    git_protocol: ssh
    users:
        jo-home:
        jo-work:
    user: jo-work
`

func TestTheLoginsComeFromGhsFile(t *testing.T) {
	if got := strings.Join(HostLogins(hosts), " "); got != "jo-work jo-home" {
		t.Fatalf("logins = %q", got)
	}
}

func node(number int, title, author string, more string) string {
	return `{"number":` + string(rune('0'+number)) + `,"title":` + title + `,"url":"https://example.test/acme/shop/pull/` + string(rune('0'+number)) + `",
	"repository":{"nameWithOwner":"acme/shop"},"author":{"login":"` + author + `"},"additions":40,"deletions":2,"changedFiles":3,
	"createdAt":"2026-03-01T08:00:00Z","updatedAt":"2026-03-01T09:00:00Z","headRefName":"fix/tax"` + more + `}`
}

func TestReadSortsPullRequestsAndKeepsTheTokenInTheHeader(t *testing.T) {
	var auth []string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		auth = append(auth, r.Header.Get("Authorization"))
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "sekret") || strings.Contains(r.URL.String(), "sekret") {
			t.Error("the token must be in the header only")
		}
		if strings.Contains(string(body), "resource(url") {
			_, _ = io.WriteString(w, `{"data":{"rateLimit":{"cost":1,"remaining":4990,"limit":5000},"r0":{"url":"https://example.test/acme/shop/pull/9","state":"MERGED","updatedAt":"2026-03-01T09:30:00Z"}}}`)
			return
		}
		mine := node(1, `"Retry tax\u0007 lookup\n\u202Eonce"`, "jo-work", `,"commits":{"nodes":[{"commit":{"committedDate":"2026-03-01T08:30:00Z","statusCheckRollup":{"contexts":{"nodes":[
			{"__typename":"CheckRun","status":"COMPLETED","conclusion":"FAILURE"},{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"},{"__typename":"CheckRun","status":"IN_PROGRESS"}]}}}}]}`)
		asked := node(2, `"Refunds"`, "tomas", `,"reviewRequests":{"nodes":[{"requestedReviewer":{"__typename":"User","login":"jo-work"}}]},
			"timelineItems":{"nodes":[{"createdAt":"2026-02-27T08:00:00Z","requestedReviewer":{"__typename":"User","login":"jo-work"}}]}`)
		again := node(3, `"Postcodes"`, "anja", `,"commits":{"nodes":[{"commit":{"committedDate":"2026-03-01T08:30:00Z"}}]},
			"latestReviews":{"nodes":[{"state":"CHANGES_REQUESTED","submittedAt":"2026-02-28T08:00:00Z","author":{"login":"jo-work"}}]}`)
		stale := node(4, `"Read and done"`, "anja", `,"commits":{"nodes":[{"commit":{"committedDate":"2026-02-20T08:30:00Z"}}]},
			"latestReviews":{"nodes":[{"state":"APPROVED","submittedAt":"2026-02-28T08:00:00Z","author":{"login":"jo-work"}}]}`)
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"jo-work"},"rateLimit":{"cost":2,"remaining":4991,"limit":5000},
			"mine":{"nodes":[`+mine+`]},"asked":{"nodes":[`+asked+`]},"reviewed":{"nodes":[`+again+`,`+stale+`]}}}`)
	}))
	defer srv.Close()
	src := NewWith(srv.URL, func() ([]string, error) { return []string{"jo-work"}, nil },
		func(context.Context, string) (string, error) { return "sekret", nil })
	res, err := src.Read(t.Context(), "jo-work", []string{"https://example.test/acme/shop/pull/1", "https://example.test/acme/shop/pull/9"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || auth[0] != "Bearer sekret" || res.Used != 3 || res.Left != 4990 || res.Max != 5000 {
		t.Fatalf("calls %d, used %d, left %d", calls, res.Used, res.Left)
	}
	if len(res.Items) != 4 {
		raw, _ := json.Marshal(res.Items)
		t.Fatalf("want mine, asked, new commits and the merged one, got %s", raw)
	}
	mine, asked, again, gone := res.Items[0].Props, res.Items[1].Props, res.Items[2].Props, res.Items[3]
	if mine["title"] != "Retry tax lookup once" || mine["mine"] != true || mine["checksFailed"] != 1 || mine["checksPending"] != 1 || mine["checksTotal"] != 3 || mine["checks"] != "failing" {
		t.Errorf("mine: %v", mine)
	}
	if asked["reviewAsked"] != "you" || asked["askedAt"] != "2026-02-27T08:00:00Z" || asked["mine"] != false {
		t.Errorf("asked: %v", asked)
	}
	if again["myReview"] != "changes_requested" || again["pushedAt"] != "2026-03-01T08:30:00Z" {
		t.Errorf("reviewed with new commits: %v", again)
	}
	if !gone.Gone || gone.Props["status"] != "merged" {
		t.Errorf("gone: %+v", gone)
	}
}

func TestTroubleIsSaidInPlainWordsWithoutTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	token := func(context.Context, string) (string, error) { return "sekret", nil }
	src := NewWith(srv.URL, nil, token)
	_, err := src.Read(t.Context(), "jo-work", nil)
	if err == nil || !strings.Contains(err.Error(), "gh auth login") || strings.Contains(err.Error(), "sekret") {
		t.Fatalf("not logged in: %v", err)
	}
	srv.Close() // nobody answers: offline
	_, err = src.Read(t.Context(), "jo-work", nil)
	if err == nil || !strings.Contains(err.Error(), "could not be reached") || strings.Contains(err.Error(), "sekret") {
		t.Fatalf("offline: %v", err)
	}
}

func TestConfiguredBinCwdConfigDirAndHostForWatcher(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "0")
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
	if err := os.WriteFile(filepath.Join(cfgDir, "hosts.yml"), []byte("ghe.corp.test:\n    user: corp-user\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(tmp, "gh.log")
	script := "#!/bin/sh\nprintf 'PWD=%s\\nCFG=%s\\nHOST=%s\\nARGS=%s\\n' \"$PWD\" \"$GH_CONFIG_DIR\" \"$GH_HOST\" \"$*\" > \"" + logPath + "\"\necho tok-from-custom-gh\n"
	if err := os.WriteFile(filepath.Join(binDir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	src := NewWithConfig(func(context.Context) ghcli.Config {
		return ghcli.Config{Bin: binDir, Cwd: workDir, ConfigDir: cfgDir, Host: "ghe.corp.test"}
	})
	accounts, err := src.Accounts(t.Context())
	if err != nil || strings.Join(accounts, ",") != "corp-user" {
		t.Fatalf("Accounts() = (%v, %v), want [corp-user]", accounts, err)
	}
	tok, err := src.ghToken(t.Context(), "corp-user")
	if err != nil || tok != "tok-from-custom-gh" {
		t.Fatalf("ghToken() = (%q, %v)", tok, err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{
		"PWD=" + workDir,
		"CFG=" + cfgDir,
		"HOST=ghe.corp.test",
		"ARGS=auth token --hostname ghe.corp.test --user corp-user",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("gh log missing %q:\n%s", want, got)
		}
	}
	if gotURL := src.graphqlURL(t.Context()); gotURL != "https://ghe.corp.test/api/graphql" {
		t.Errorf("graphqlURL = %q", gotURL)
	}
	if gotREST := src.restBaseURL(t.Context()); gotREST != "https://ghe.corp.test/api/v3" {
		t.Errorf("restBaseURL = %q", gotREST)
	}
}

func TestAllowExecGuardBlocksAndOverrides(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "")
	src := New()
	src.SetAllowExec(func() bool { return false })
	if _, err := src.Accounts(t.Context()); err == nil || !strings.Contains(err.Error(), "may not run gh") {
		t.Fatalf("Accounts() with allowExec=false = %v, want guard error", err)
	}
	if _, err := src.ghToken(t.Context(), "octocat"); err == nil || !strings.Contains(err.Error(), "may not run gh") {
		t.Fatalf("ghToken() with allowExec=false = %v, want guard error", err)
	}
	t.Setenv("BRIGHT_NO_EXEC", "1")
	src.SetAllowExec(func() bool { return true })
	if src.mayRun() {
		t.Fatal("mayRun() = true with BRIGHT_NO_EXEC=1, want false")
	}
	t.Setenv("BRIGHT_NO_EXEC", "0")
	src.SetAllowExec(func() bool { return false })
	if !src.mayRun() {
		t.Fatal("mayRun() = false with BRIGHT_NO_EXEC=0, want true")
	}
}

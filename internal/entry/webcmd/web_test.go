package webcmd

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/web"

	mdweb "github.com/ofamtools/o-mdweb"
)

func TestParseWebArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    webCmdSpec
		wantErr string
	}{
		{
			name: "no args defaults to open dashboard",
			args: nil,
			want: webCmdSpec{sub: "open"},
		},
		{
			name: "shorthand file path",
			args: []string{"README.md"},
			want: webCmdSpec{sub: "open", path: "README.md"},
		},
		{
			name: "shorthand dir with --no-open",
			args: []string{"./dir", "--no-open"},
			want: webCmdSpec{sub: "open", path: "./dir", noOpen: true},
		},
		{
			name: "shorthand file with --json and flag before path",
			args: []string{"--json", "foo.md"},
			want: webCmdSpec{sub: "open", path: "foo.md", jsonOut: true},
		},
		{
			name: "open with path and --json",
			args: []string{"open", "README.md", "--json"},
			want: webCmdSpec{sub: "open", path: "README.md", jsonOut: true},
		},
		{
			name: "open without path",
			args: []string{"open"},
			want: webCmdSpec{sub: "open"},
		},
		{
			name: "open with --no-open=true",
			args: []string{"open", "--no-open=true", "doc.md"},
			want: webCmdSpec{sub: "open", path: "doc.md", noOpen: true},
		},
		{
			name: "url with path",
			args: []string{"url", "README.md"},
			want: webCmdSpec{sub: "url", path: "README.md"},
		},
		{
			name: "url without path and --json",
			args: []string{"url", "--json"},
			want: webCmdSpec{sub: "url", jsonOut: true},
		},
		{
			name: "url with --auth and path",
			args: []string{"url", "--auth", "README.md"},
			want: webCmdSpec{sub: "url", path: "README.md", auth: true},
		},
		{
			name: "token with --copy and --json",
			args: []string{"token", "--copy", "--json"},
			want: webCmdSpec{sub: "token", copyClip: true, jsonOut: true},
		},
		{
			name: "share with ttl, password, provider, copy, detach",
			args: []string{"share", "--ttl", "45m", "--password", "pw-123", "--provider", "lan", "--copy", "--detach"},
			want: webCmdSpec{sub: "share", ttlMinutes: 45, password: "pw-123", provider: "lan", copyClip: true, detach: true},
		},
		{
			name: "share --stop",
			args: []string{"share", "--stop"},
			want: webCmdSpec{sub: "share", stopShare: true},
		},
		{
			name: "share --status --json",
			args: []string{"share", "--status", "--json"},
			want: webCmdSpec{sub: "share", statusShare: true, jsonOut: true},
		},
		{
			name:    "share invalid ttl",
			args:    []string{"share", "--ttl", "bogus"},
			wantErr: `invalid --ttl "bogus"`,
		},
		{
			name:    "token unexpected positional arg",
			args:    []string{"token", "extra"},
			wantErr: `unexpected argument "extra" for mabu web token`,
		},
		{
			name: "serve with path, port, sort, index, open",
			args: []string{"serve", "README.md", "--port", "0", "--sort", "modified-desc", "--index", "/tmp/idx.json", "--open"},
			want: webCmdSpec{
				sub:          "serve",
				path:         "README.md",
				port:         0,
				portExplicit: true,
				sortOrder:    mdweb.DirSortModifiedDesc,
				indexPath:    "/tmp/idx.json",
				open:         true,
			},
		},
		{
			name: "serve with equals syntax",
			args: []string{"serve", "--host=127.0.0.1", "--port=4180", "--sort=created", "--index=/tmp/i.json", "--open=true"},
			want: webCmdSpec{
				sub:          "serve",
				host:         "127.0.0.1",
				hostExplicit: true,
				port:         4180,
				portExplicit: true,
				sortOrder:    mdweb.DirSortCreatedDesc,
				indexPath:    "/tmp/i.json",
				open:         true,
			},
		},
		{
			name: "serve with --addr",
			args: []string{"serve", "--addr", "127.0.0.1:8080"},
			want: webCmdSpec{sub: "serve", addr: "127.0.0.1:8080"},
		},
		{
			name: "actions with --file",
			args: []string{"actions", "--file", "README.md"},
			want: webCmdSpec{sub: "actions", fileFilter: "README.md"},
		},
		{
			name: "actions with --file=value",
			args: []string{"actions", "--file=docs/guide.md"},
			want: webCmdSpec{sub: "actions", fileFilter: "docs/guide.md"},
		},
		{
			name: "help subcommand",
			args: []string{"help"},
			want: webCmdSpec{sub: "help"},
		},
		{
			name: "--help flag",
			args: []string{"--help"},
			want: webCmdSpec{sub: "help"},
		},
		{
			name: "subcommand --help",
			args: []string{"serve", "--help"},
			want: webCmdSpec{sub: "help"},
		},
		{
			name:    "unknown flag on shorthand",
			args:    []string{"--bogus"},
			wantErr: `unknown flag "--bogus"`,
		},
		{
			name:    "unknown flag on open",
			args:    []string{"open", "README.md", "--bogus"},
			wantErr: `unknown flag "--bogus"`,
		},
		{
			name:    "unknown flag on url",
			args:    []string{"url", "--no-open"},
			wantErr: `unknown flag "--no-open"`,
		},
		{
			name:    "unknown flag on serve",
			args:    []string{"serve", "--bogus"},
			wantErr: `unknown flag "--bogus"`,
		},
		{
			name:    "unknown flag on actions",
			args:    []string{"actions", "--json"},
			wantErr: `unknown flag "--json"`,
		},
		{
			name:    "extra positional arg on open",
			args:    []string{"open", "a.md", "b.md"},
			wantErr: `unexpected extra argument "b.md"`,
		},
		{
			name:    "extra positional arg on shorthand",
			args:    []string{"a.md", "b.md"},
			wantErr: `unexpected extra argument "b.md"`,
		},
		{
			name:    "extra positional arg on url",
			args:    []string{"url", "a.md", "b.md"},
			wantErr: `unexpected extra argument "b.md"`,
		},
		{
			name:    "extra positional arg on serve",
			args:    []string{"serve", "a.md", "b.md"},
			wantErr: `unexpected extra argument "b.md"`,
		},
		{
			name:    "unexpected positional arg on actions",
			args:    []string{"actions", "a.md"},
			wantErr: `unexpected argument "a.md"`,
		},
		{
			name:    "missing value for --port",
			args:    []string{"serve", "--port"},
			wantErr: `flag "--port" requires a value`,
		},
		{
			name:    "invalid port",
			args:    []string{"serve", "--port", "abc"},
			wantErr: `invalid port "abc"`,
		},
		{
			name:    "invalid sort",
			args:    []string{"serve", "--sort", "random"},
			wantErr: `--sort:`,
		},
		{
			name:    "combine --addr and --port",
			args:    []string{"serve", "--addr", "127.0.0.1:7420", "--port", "8080"},
			wantErr: `cannot combine --addr with --host or --port`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseWebArgs(tc.args)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (spec=%+v)", tc.wantErr, got)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestResolveServeAddr(t *testing.T) {
	if got := resolveServeAddr(webCmdSpec{sub: "serve"}); got != "127.0.0.1:7420" {
		t.Fatalf("dashboard default addr = %q, want 127.0.0.1:7420", got)
	}
	if got := resolveServeAddr(webCmdSpec{sub: "serve", path: "README.md"}); got != "127.0.0.1:4173" {
		t.Fatalf("path default addr = %q, want 127.0.0.1:4173", got)
	}
	if got := resolveServeAddr(webCmdSpec{sub: "serve", path: "README.md", port: 0, portExplicit: true}); got != "127.0.0.1:0" {
		t.Fatalf("explicit port 0 addr = %q, want 127.0.0.1:0", got)
	}
	if got := resolveServeAddr(webCmdSpec{sub: "serve", addr: "127.0.0.1:9999"}); got != "127.0.0.1:9999" {
		t.Fatalf("explicit addr = %q, want 127.0.0.1:9999", got)
	}
}

func TestWebPathResolutionAgainstLiveWebServer(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)

	srv := web.NewServer(st, cat, m, disp, "127.0.0.1:0")
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start web server: %v", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Stop(shutCtx)
	}()

	dir := t.TempDir()
	mdFile := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(mdFile, []byte("# End-to-End Mabuchii Web\n\nRendered via **mdweb**!\n"), 0o644); err != nil {
		t.Fatalf("write temp md file: %v", err)
	}
	if _, err := st.Create(ctx, "project", "proj-webcmd-test", map[string]any{"title": "WebCmd Test", "cwd": dir}); err != nil {
		t.Fatalf("register project dir: %v", err)
	}

	absPath, isDir, err := statWebPath(mdFile)
	if err != nil {
		t.Fatalf("statWebPath: %v", err)
	}
	if isDir {
		t.Fatal("expected file, got dir")
	}
	targetURL := buildWebTargetURL(baseURL, absPath, isDir)
	if !strings.Contains(targetURL, "/md/view?file=") {
		t.Fatalf("unexpected targetURL %q", targetURL)
	}

	// Unauthenticated request must return 401.
	unauthResp, err := http.Get(targetURL)
	if err != nil {
		t.Fatalf("unauth GET %s: %v", targetURL, err)
	}
	_, _ = io.Copy(io.Discard, unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated %s, got %d", targetURL, unauthResp.StatusCode)
	}

	authURL := web.WithAuthToken(targetURL, srv.AuthToken())
	resp, err := http.Get(authURL)
	if err != nil {
		t.Fatalf("GET %s: %v", authURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status=%d body=%s", authURL, resp.StatusCode, string(body))
	}
	if !strings.Contains(string(body), "End-to-End Mabuchii Web") || !strings.Contains(string(body), "mdweb") {
		t.Fatalf("expected rendered markdown HTML, got: %s", string(body))
	}

	// Missing path returns a clear stat error.
	if _, _, err := statWebPath(filepath.Join(dir, "missing.md")); err == nil {
		t.Fatal("expected error for missing path")
	}
}

func TestStreamWebActions(t *testing.T) {
	var gotQuery, gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/md/api/actions/stream" {
			http.NotFound(w, r)
			return
		}
		gotQuery = r.URL.Query().Get("file")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: ready\ndata: {\"ok\":true}\n\n")
		_, _ = io.WriteString(w, "event: action\ndata: {\"kind\":\"toggle\",\"line\":3}\n\n")
	}))
	defer ts.Close()

	var buf bytes.Buffer
	if err := streamWebActions(context.Background(), ts.URL, "tok-abc", "README.md", &buf); err != nil {
		t.Fatalf("streamWebActions: %v", err)
	}
	if gotAuth != "Bearer tok-abc" {
		t.Fatalf("Authorization = %q, want Bearer tok-abc", gotAuth)
	}
	wantAbs, _ := filepath.Abs("README.md")
	if gotQuery != wantAbs {
		t.Fatalf("file query = %q, want %q", gotQuery, wantAbs)
	}
	if got := strings.TrimSpace(buf.String()); got != `{"kind":"toggle","line":3}` {
		t.Fatalf("streamed output = %q, want action JSON line", got)
	}
}

func TestRunWebServePath(t *testing.T) {
	// Without --index the document index beside the database is used, the same one
	// as the dashboard and the daemon use.
	t.Run("index beside the database", func(t *testing.T) {
		checkRunWebServePath(t, nil, true)
	})
	t.Run("index given", func(t *testing.T) {
		checkRunWebServePath(t, []string{"--index", "memory"}, false)
	})
}

func checkRunWebServePath(t *testing.T, indexArgs []string, wantKeptIndex bool) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MABUCHII_NO_EXEC", "1")
	dir := t.TempDir()
	mdFile := filepath.Join(dir, "guide.md")
	if err := os.WriteFile(mdFile, []byte("# Standalone Serve Guide\n\nWorks!\n"), 0o644); err != nil {
		t.Fatalf("write guide.md: %v", err)
	}

	dataDir := t.TempDir()
	keptDoc := filepath.Join(dataDir, "kept-in-index.md")
	if err := os.WriteFile(keptDoc, []byte("# Kept\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", keptDoc, err)
	}
	if _, err := mdweb.NewIndexStore(filepath.Join(dataDir, "mdweb-index.json"), dataDir).Add(keptDoc, mdweb.SourceFile, false); err != nil {
		t.Fatalf("fill the index: %v", err)
	}

	args := append([]string{"serve", mdFile, "--port", "0", "--sort", "modified-desc"}, indexArgs...)
	spec, err := parseWebArgs(args)
	if err != nil {
		t.Fatalf("parseWebArgs: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pr, pw := io.Pipe()
	errCh := make(chan error, 1)
	go func() {
		errCh <- runWebServePath(ctx, filepath.Join(dataDir, "bright.db"), spec, pw)
		_ = pw.Close()
	}()

	lineCh := make(chan string, 1)
	go func() {
		b := make([]byte, 4096)
		n, _ := pr.Read(b)
		lineCh <- string(b[:n])
	}()

	var banner string
	select {
	case banner = <-lineCh:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("timed out waiting for serve banner")
	}

	// Extract http://127.0.0.1:<port>/ from banner.
	start := strings.Index(banner, "http://")
	if start < 0 {
		cancel()
		t.Fatalf("banner missing URL: %q", banner)
	}
	fields := strings.Fields(banner[start:])
	if len(fields) == 0 {
		cancel()
		t.Fatalf("could not parse URL from banner: %q", banner)
	}
	serveURL := fields[0]

	resp, err := http.Get(serveURL)
	if err != nil {
		cancel()
		t.Fatalf("GET %s: %v", serveURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Standalone Serve Guide") {
		cancel()
		t.Fatalf("GET %s: status=%d body=%s", serveURL, resp.StatusCode, string(body))
	}

	u, err := url.Parse(serveURL)
	if err != nil {
		t.Fatalf("parse %s: %v", serveURL, err)
	}
	resp, err = http.Get("http://" + u.Host + "/api/index")
	if err != nil {
		t.Fatalf("GET /api/index: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/index: status=%d body=%s", resp.StatusCode, string(body))
	}
	if got := strings.Contains(string(body), keptDoc); got != wantKeptIndex {
		t.Fatalf("index of the database served = %v, want %v: %s", got, wantKeptIndex, string(body))
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("runWebServePath returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runWebServePath shutdown")
	}
}

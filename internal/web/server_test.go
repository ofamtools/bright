package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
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

	mdweb "github.com/ofamtools/o-mdweb"
)

func TestWebServerEndpointsAndActions(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "1")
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

	srv := NewServer(st, cat, m, disp, "127.0.0.1:0")
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start web server: %v", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Stop(shutCtx); err != nil {
			t.Errorf("stop web server: %v", err)
		}
	}()

	// 1. Index HTML (public shell) and ?token= cookie bootstrap
	resp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(htmlBytes), "mabuchii") {
		t.Fatalf("unexpected GET /: status=%d", resp.StatusCode)
	}

	noFollow := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	bootResp, err := noFollow.Get(baseURL + "/?token=" + srv.AuthToken())
	if err != nil {
		t.Fatalf("GET /?token=: %v", err)
	}
	_, _ = io.Copy(io.Discard, bootResp.Body)
	_ = bootResp.Body.Close()
	if bootResp.StatusCode != http.StatusSeeOther || bootResp.Header.Get("Location") != "/" {
		t.Fatalf("GET /?token= expected 303 -> /, got %d -> %q", bootResp.StatusCode, bootResp.Header.Get("Location"))
	}
	if sc := bootResp.Header.Get("Set-Cookie"); !strings.Contains(sc, authCookieName+"=") || !strings.Contains(sc, "HttpOnly") || !strings.Contains(sc, "SameSite=Strict") {
		t.Fatalf("expected HttpOnly SameSite=Strict auth cookie, got %q", sc)
	}

	// Unauthenticated API requests must be rejected with 401.
	unauthResp, err := http.Get(baseURL + "/api/overview")
	if err != nil {
		t.Fatalf("unauth GET /api/overview: %v", err)
	}
	_, _ = io.Copy(io.Discard, unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/overview, got %d", unauthResp.StatusCode)
	}

	authReq := func(method, path string, body io.Reader, contentType string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, baseURL+path, body)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthToken())
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return r
	}

	// 2. Security headers & body limits on POST /api/action
	badCT := authReq(http.MethodPost, "/api/action", strings.NewReader(`{"action":"task.create"}`), "text/plain")
	_, _ = io.Copy(io.Discard, badCT.Body)
	_ = badCT.Body.Close()
	if badCT.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain POST, got %d", badCT.StatusCode)
	}

	badOriginReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/overview", nil)
	badOriginReq.Header.Set("Authorization", "Bearer "+srv.AuthToken())
	badOriginReq.Header.Set("Origin", "http://evil.example")
	badOriginResp, err := http.DefaultClient.Do(badOriginReq)
	if err != nil {
		t.Fatalf("bad origin request: %v", err)
	}
	_, _ = io.Copy(io.Discard, badOriginResp.Body)
	_ = badOriginResp.Body.Close()
	if badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin Origin, got %d", badOriginResp.StatusCode)
	}

	badHostReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/overview", nil)
	badHostReq.Host = "evil.example:7420"
	badHostReq.Header.Set("Authorization", "Bearer "+srv.AuthToken())
	badHostResp, err := http.DefaultClient.Do(badHostReq)
	if err != nil {
		t.Fatalf("bad host request: %v", err)
	}
	_, _ = io.Copy(io.Discard, badHostResp.Body)
	_ = badHostResp.Body.Close()
	if badHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host, got %d", badHostResp.StatusCode)
	}

	// High-risk exec actions are gated behind web.allow_exec_actions (default false).
	execResp := authReq(http.MethodPost, "/api/action", strings.NewReader(`{"action":"shell.run","args":{"command":"echo hi"}}`), "application/json")
	execBody, _ := io.ReadAll(execResp.Body)
	_ = execResp.Body.Close()
	if execResp.StatusCode != http.StatusForbidden || !strings.Contains(string(execBody), SettingWebAllowExecActions) {
		t.Fatalf("expected 403 naming %s for shell.run, got %d: %s", SettingWebAllowExecActions, execResp.StatusCode, string(execBody))
	}

	// 3. POST /api/action -> create task + create custom page
	postAction := func(action string, args map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"action": action, "args": args})
		r := authReq(http.MethodPost, "/api/action", bytes.NewReader(b), "application/json")
		defer func() {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
		}()
		var out map[string]any
		_ = json.NewDecoder(r.Body).Decode(&out)
		if r.StatusCode != 200 {
			t.Fatalf("action %s failed (%d): %+v", action, r.StatusCode, out)
		}
		return out
	}

	today := time.Now().Format("2006-01-02")
	postAction("task.create", map[string]any{"title": "Web UI Task", "priority": "p1", "todayDate": today})
	postAction("page.create", map[string]any{"title": "Web Audit Page", "slug": "web-audit", "kind": "markdown", "body": "# Hello Web"})

	// 4. GET /api/overview reflects both records
	ovResp := authReq(http.MethodGet, "/api/overview", nil, "")
	var ov map[string]any
	_ = json.NewDecoder(ovResp.Body).Decode(&ov)
	_, _ = io.Copy(io.Discard, ovResp.Body)
	_ = ovResp.Body.Close()
	if ov["openTaskCount"].(float64) < 1 || ov["todayTaskCount"].(float64) < 1 || ov["pageCount"].(float64) < 1 {
		t.Fatalf("unexpected overview counts: %+v", ov)
	}

	// 5. GET /api/records?kind=task&today=1 returns our Today task
	recResp := authReq(http.MethodGet, "/api/records?kind=task&today=1", nil, "")
	rawRecs, _ := io.ReadAll(recResp.Body)
	_ = recResp.Body.Close()
	if !strings.Contains(string(rawRecs), "Web UI Task") {
		t.Fatalf("expected Web UI Task in today records, got %s", string(rawRecs))
	}

	// 6. GET /api/record/page/web-audit returns full record
	detResp := authReq(http.MethodGet, "/api/record/page/web-audit", nil, "")
	rawDet, _ := io.ReadAll(detResp.Body)
	_ = detResp.Body.Close()
	if detResp.StatusCode != 200 || !strings.Contains(string(rawDet), "Hello Web") {
		t.Fatalf("unexpected page detail (%d): %s", detResp.StatusCode, string(rawDet))
	}

	// 7. GET /page/<slug> serves the dedicated single-pane Web UI page route
	pageResp, err := http.Get(baseURL + "/page/web-audit")
	if err != nil {
		t.Fatalf("GET /page/web-audit: %v", err)
	}
	pageHTML, _ := io.ReadAll(pageResp.Body)
	_ = pageResp.Body.Close()
	body := string(pageHTML)
	if pageResp.StatusCode != 200 || !strings.Contains(body, "renderPageDetail") || !strings.Contains(body, "renderInlineMarkdown") || !strings.Contains(body, "md-table") {
		t.Fatalf("unexpected GET /page/web-audit: status=%d", pageResp.StatusCode)
	}
}

func TestWebServerMDWebRoutes(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "1")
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

	srv := NewServer(st, cat, m, disp, "127.0.0.1:0")
	if srv.mdWeb == nil {
		t.Fatal("expected mdWeb handler to be initialized")
	}
	if got := srv.mdWeb.Index().Path(); got != "" {
		t.Fatalf("expected :memory: store to use in-memory mdweb index, got %q", got)
	}
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start web server: %v", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Stop(shutCtx); err != nil {
			t.Errorf("stop web server: %v", err)
		}
	}()

	dir := t.TempDir()
	mdPath := filepath.Join(dir, "sample.md")
	if err := os.WriteFile(mdPath, []byte("# Bright MDWeb Test\n\nHello **markdown** world.\n"), 0o644); err != nil {
		t.Fatalf("write sample.md: %v", err)
	}
	absMD, err := filepath.Abs(mdPath)
	if err != nil {
		t.Fatalf("abs sample.md: %v", err)
	}

	authGet := func(client *http.Client, targetURL string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, targetURL, nil)
		if err != nil {
			t.Fatalf("new req %s: %v", targetURL, err)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthToken())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", targetURL, err)
		}
		return resp
	}

	// 0. Unauthenticated /md/... returns 401; authenticated outside project dir returns 403 by default.
	mdURL := baseURL + mdweb.PathURL("/md", absMD, false)
	unauthResp, err := http.Get(mdURL)
	if err != nil {
		t.Fatalf("unauth GET %s: %v", mdURL, err)
	}
	_, _ = io.Copy(io.Discard, unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated %s, got %d", mdURL, unauthResp.StatusCode)
	}

	blockedResp := authGet(http.DefaultClient, mdURL)
	blockedBody, _ := io.ReadAll(blockedResp.Body)
	_ = blockedResp.Body.Close()
	if blockedResp.StatusCode != http.StatusForbidden || !strings.Contains(string(blockedBody), SettingWebAllowAnyLocalFile) {
		t.Fatalf("expected 403 naming %s outside project dir, got %d: %s", SettingWebAllowAnyLocalFile, blockedResp.StatusCode, string(blockedBody))
	}

	// Register dir as a project root so /md/ serves it while web.allow_any_local_file stays false.
	if _, err := st.Create(ctx, "project", "proj-md-test", map[string]any{"title": "MD Test", "cwd": dir}); err != nil {
		t.Fatalf("create project: %v", err)
	}

	// 1. Markdown file via mdweb.PathURL renders HTML containing the markdown content.
	resp := authGet(http.DefaultClient, mdURL)
	mdHTML, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status=%d body=%s", mdURL, resp.StatusCode, string(mdHTML))
	}
	if !strings.Contains(string(mdHTML), "Bright MDWeb Test") || !strings.Contains(string(mdHTML), "markdown") {
		t.Fatalf("expected rendered markdown HTML, got: %s", string(mdHTML))
	}

	// 2. Temp directory via mdweb.PathURL renders the directory listing.
	dirURL := baseURL + mdweb.PathURL("/md", dir, true)
	dirResp := authGet(http.DefaultClient, dirURL)
	dirHTML, _ := io.ReadAll(dirResp.Body)
	_ = dirResp.Body.Close()
	if dirResp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status=%d body=%s", dirURL, dirResp.StatusCode, string(dirHTML))
	}
	if !strings.Contains(string(dirHTML), "sample.md") {
		t.Fatalf("expected directory index to list sample.md, got: %s", string(dirHTML))
	}

	// 3. /files/... redirects with 307 to /md/files/... preserving query (when path is allowed).
	noFollow := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	redirResp := authGet(noFollow, baseURL+"/files"+filepath.ToSlash(absMD)+"?sort=name")
	_, _ = io.Copy(io.Discard, redirResp.Body)
	_ = redirResp.Body.Close()
	if redirResp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected 307 for /files/..., got %d", redirResp.StatusCode)
	}
	wantLoc := "/md/files" + filepath.ToSlash(absMD) + "?sort=name"
	if loc := redirResp.Header.Get("Location"); loc != wantLoc {
		t.Fatalf("expected redirect to %s, got %q", wantLoc, loc)
	}

	// 4. /md redirects with 301 to /md/.
	mdRootResp := authGet(noFollow, baseURL+"/md")
	_, _ = io.Copy(io.Discard, mdRootResp.Body)
	_ = mdRootResp.Body.Close()
	if mdRootResp.StatusCode != http.StatusMovedPermanently || mdRootResp.Header.Get("Location") != "/md/" {
		t.Fatalf("expected 301 -> /md/, got %d -> %q", mdRootResp.StatusCode, mdRootResp.Header.Get("Location"))
	}

	// 5. Existing / and authenticated /api/overview still return 200.
	idxResp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_, _ = io.Copy(io.Discard, idxResp.Body)
	_ = idxResp.Body.Close()
	if idxResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", idxResp.StatusCode)
	}
	ovResp := authGet(http.DefaultClient, baseURL+"/api/overview")
	_, _ = io.Copy(io.Discard, ovResp.Body)
	_ = ovResp.Body.Close()
	if ovResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /api/overview, got %d", ovResp.StatusCode)
	}
}

func TestWebServerFileStoreIndexPath(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "1")
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "bright.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open file store: %v", err)
	}
	defer st.Close()

	srv := NewServer(st, nil, nil, nil, "127.0.0.1:0")
	if _, err := srv.Start(); err != nil {
		t.Fatalf("start web server: %v", err)
	}

	want := filepath.Join(dir, "mdweb-index.json")
	if got := srv.mdWeb.Index().Path(); got != want {
		t.Fatalf("mdWeb index path = %q, want %q", got, want)
	}
	tokPath := AuthTokenPath(dbPath)
	if got := ReadAuthToken(dbPath); got == "" || got != srv.AuthToken() {
		t.Fatalf("ReadAuthToken = %q, want %q", got, srv.AuthToken())
	}
	if fi, err := os.Stat(tokPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file perms = %v (err=%v), want 0600", fi, err)
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Stop(shutCtx); err != nil {
		t.Errorf("stop web server: %v", err)
	}
	if _, err := os.Stat(tokPath); !os.IsNotExist(err) {
		t.Fatalf("expected token file removed on Stop, err=%v", err)
	}
}

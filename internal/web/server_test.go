package web

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"

	mdweb "github.com/ofamtools/o-mdweb"
)

func TestWebServerEndpointsAndActions(t *testing.T) {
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
	if sc := bootResp.Header.Get("Set-Cookie"); !strings.Contains(sc, authCookieName+"=") || !strings.Contains(sc, "HttpOnly") || !strings.Contains(sc, "SameSite=Lax") {
		t.Fatalf("expected HttpOnly SameSite=Lax auth cookie, got %q", sc)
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
	if err := os.WriteFile(mdPath, []byte("# Mabuchii MDWeb Test\n\nHello **markdown** world.\n"), 0o644); err != nil {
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
	if !strings.Contains(string(mdHTML), "Mabuchii MDWeb Test") || !strings.Contains(string(mdHTML), "markdown") {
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
	t.Setenv("MABUCHII_NO_EXEC", "1")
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
	// By default (web.persist_auth_token=true), the token file persists across restarts
	// so browser cookies and open doc tabs stay authenticated across daemon upgrades.
	firstToken := srv.AuthToken()
	if got := ReadAuthToken(dbPath); got != firstToken {
		t.Fatalf("expected token persisted on Stop, got %q want %q", got, firstToken)
	}
	srv2 := NewServer(st, nil, nil, nil, "127.0.0.1:0")
	if _, err := srv2.Start(); err != nil {
		t.Fatalf("start second web server: %v", err)
	}
	if srv2.AuthToken() != firstToken {
		t.Fatalf("second server rotated token = %q, want persisted %q", srv2.AuthToken(), firstToken)
	}
	// Turning web.persist_auth_token off restores per-boot token removal on Stop.
	if _, err := st.Create(context.Background(), "setting", SettingWebPersistAuthToken, map[string]any{"title": "Persist Web Auth Token", "value": false}); err != nil {
		t.Fatalf("disable persist_auth_token: %v", err)
	}
	if err := srv2.Stop(shutCtx); err != nil {
		t.Errorf("stop second web server: %v", err)
	}
	if _, err := os.Stat(tokPath); !os.IsNotExist(err) {
		t.Fatalf("expected token file removed on Stop when persist_auth_token=false, err=%v", err)
	}
}

func TestWebAuthLoginFormAndPasswordSession(t *testing.T) {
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
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingWebPassword}, "value", "lan-secret-42"); err != nil {
		t.Fatalf("set web.password: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	disp := dispatch.New(st, cat, m, pipeline.NewEngine(st, m, nil))
	srv := NewServer(st, cat, m, disp, "127.0.0.1:0")
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Stop(context.Background())

	// Browser Accept: text/html hitting /md/... gets styled Mabu Web Login HTML preserving next.
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/md/files/tmp/demo.md?sort=name", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /md as browser: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	body := string(bodyBytes)
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("expected 401 HTML login page, got status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(body, "Mabu Web Login") || !strings.Contains(body, "/md/files/tmp/demo.md?sort=name") {
		t.Fatalf("login HTML missing title or preserved next path: %s", body)
	}

	// POST /api/auth/session with configured web.password sets cookie and unlocks /api/overview.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	badRes, err := client.Post(baseURL+"/api/auth/session", "application/json", strings.NewReader(`{"password":"wrong"}`))
	if err != nil {
		t.Fatalf("bad password post: %v", err)
	}
	_ = badRes.Body.Close()
	if badRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", badRes.StatusCode)
	}

	okRes, err := client.Post(baseURL+"/api/auth/session", "application/json", strings.NewReader(`{"password":"lan-secret-42"}`))
	if err != nil {
		t.Fatalf("password session post: %v", err)
	}
	_ = okRes.Body.Close()
	if okRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid web.password, got %d", okRes.StatusCode)
	}

	ovRes, err := client.Get(baseURL + "/api/overview")
	if err != nil {
		t.Fatalf("cookie GET /api/overview: %v", err)
	}
	_ = ovRes.Body.Close()
	if ovRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with session cookie, got %d", ovRes.StatusCode)
	}
}

func TestWebAllowedLocalRootsIncludesSavedDocumentsAndAttachments(t *testing.T) {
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
	disp := dispatch.New(st, cat, m, pipeline.NewEngine(st, m, nil))
	srv := NewServer(st, cat, m, disp, "127.0.0.1:0")
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Stop(context.Background())

	galleryDir := t.TempDir()
	nestedDir := filepath.Join(galleryDir, "astra", "web")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	indexHTML := filepath.Join(galleryDir, "index.html")
	siblingHTML := filepath.Join(galleryDir, "mockup-2.html")
	nestedHTML := filepath.Join(nestedDir, "mockup-1.html")
	_ = os.WriteFile(indexHTML, []byte("<h1>Gallery Index</h1>"), 0o644)
	_ = os.WriteFile(siblingHTML, []byte("<h1>Mockup 2</h1>"), 0o644)
	_ = os.WriteFile(nestedHTML, []byte("<h1>Nested Mockup 1</h1>"), 0o644)

	authGet := func(absFile string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, baseURL+"/md/files"+filepath.ToSlash(absFile), nil)
		req.Header.Set("Authorization", "Bearer "+srv.AuthToken())
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", absFile, err)
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		return r.StatusCode, string(b)
	}

	// Before registering the document, access outside project roots is 403.
	if code, _ := authGet(indexHTML); code != http.StatusForbidden {
		t.Fatalf("expected 403 before document record exists, got %d", code)
	}

	// Register saved document record pointing to index.html.
	if _, err := st.Create(ctx, "document", "doc-gallery", map[string]any{"title": "Dashboard Gallery", "path": indexHTML}); err != nil {
		t.Fatalf("create document: %v", err)
	}

	for _, tc := range []struct {
		file string
		want string
	}{
		{indexHTML, "Gallery Index"},
		{siblingHTML, "Mockup 2"},
		{nestedHTML, "Nested Mockup 1"},
	} {
		code, body := authGet(tc.file)
		if code != http.StatusOK || !strings.Contains(body, tc.want) {
			t.Fatalf("GET %s: status=%d body=%q (want %q)", tc.file, code, body, tc.want)
		}
	}
}

func TestWebUploadAndBidirectionalDownloadShelf(t *testing.T) {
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
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingWebUploadPassword}, "value", "drop-pass-99"); err != nil {
		t.Fatalf("set upload password: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	disp := dispatch.New(st, cat, m, pipeline.NewEngine(st, m, nil))
	srv := NewServer(st, cat, m, disp, "127.0.0.1:0")
	attDir := t.TempDir()
	srv.SetAttachmentsDir(attDir)
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Stop(context.Background())

	// GET /upload with upload password configured renders the unlockable file drop HTML page.
	pageRes, err := http.Get(baseURL + "/upload")
	if err != nil {
		t.Fatalf("GET /upload: %v", err)
	}
	pageBody, _ := io.ReadAll(pageRes.Body)
	_ = pageRes.Body.Close()
	if pageRes.StatusCode != http.StatusOK || !strings.Contains(string(pageBody), "Mabu File Transfer") {
		t.Fatalf("unexpected GET /upload: status=%d", pageRes.StatusCode)
	}

	uploadFile := func(password, headerPW, name, content string) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if password != "" {
			_ = mw.WriteField("password", password)
		}
		fw, _ := mw.CreateFormFile("file", name)
		_, _ = io.WriteString(fw, content)
		_ = mw.Close()
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/upload", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if headerPW != "" {
			req.Header.Set("X-Upload-Password", headerPW)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /api/upload: %v", err)
		}
		return r
	}

	// Unauthenticated upload rejected with 401.
	unauth := uploadFile("", "", "secret.txt", "nope")
	_ = unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated upload, got %d", unauth.StatusCode)
	}

	// Authenticated upload via X-Upload-Password sanitizes traversal name and creates attachment record.
	okUp := uploadFile("", "drop-pass-99", "../../hello world.txt", "hello from phone!")
	var upJSON map[string]any
	_ = json.NewDecoder(okUp.Body).Decode(&upJSON)
	_ = okUp.Body.Close()
	if okUp.StatusCode != http.StatusOK || upJSON["ok"] != true {
		t.Fatalf("upload failed (%d): %+v", okUp.StatusCode, upJSON)
	}
	savedPath, _ := upJSON["path"].(string)
	if !strings.HasPrefix(savedPath, attDir) || strings.Contains(filepath.Base(savedPath), "..") {
		t.Fatalf("unsafe saved path %q (want inside %q)", savedPath, attDir)
	}
	dlURL, _ := upJSON["url"].(string)
	if !strings.HasPrefix(dlURL, "/api/upload/download/") {
		t.Fatalf("unexpected download url %q", dlURL)
	}

	// GET /api/upload/files lists the uploaded file and GET /api/upload/download/<id> streams exact bytes.
	listReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/upload/files", nil)
	listReq.Header.Set("X-Upload-Password", "drop-pass-99")
	listRes, err := http.DefaultClient.Do(listReq)
	if err != nil {
		t.Fatalf("GET /api/upload/files: %v", err)
	}
	listRaw, _ := io.ReadAll(listRes.Body)
	_ = listRes.Body.Close()
	if listRes.StatusCode != http.StatusOK || !strings.Contains(string(listRaw), "hello-world.txt") {
		t.Fatalf("unexpected files list (%d): %s", listRes.StatusCode, string(listRaw))
	}

	dlReq, _ := http.NewRequest(http.MethodGet, baseURL+dlURL, nil)
	dlReq.Header.Set("X-Upload-Password", "drop-pass-99")
	dlRes, err := http.DefaultClient.Do(dlReq)
	if err != nil {
		t.Fatalf("GET %s: %v", dlURL, err)
	}
	dlBytes, _ := io.ReadAll(dlRes.Body)
	_ = dlRes.Body.Close()
	if dlRes.StatusCode != http.StatusOK || string(dlBytes) != "hello from phone!" {
		t.Fatalf("download mismatch (%d): %q", dlRes.StatusCode, string(dlBytes))
	}

	// Ephemeral share session also unlocks uploads/downloads with its transfer password, and revokes on stop.
	shareSt, err := srv.StartShare(ctx, 5, "", "lan")
	if err != nil || !shareSt.Active || shareSt.Password == "" {
		t.Fatalf("StartShare failed: st=%+v err=%v", shareSt, err)
	}
	shareUp := uploadFile(shareSt.Password, "", "from-share.txt", "ephemeral transfer")
	_ = shareUp.Body.Close()
	if shareUp.StatusCode != http.StatusOK {
		t.Fatalf("upload with share password failed: %d", shareUp.StatusCode)
	}
	srv.StopShare()
	afterStop := uploadFile(shareSt.Password, "", "after-stop.txt", "blocked")
	_ = afterStop.Body.Close()
	if afterStop.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after StopShare, got %d", afterStop.StatusCode)
	}
}

func TestWebSelfSignedTLSAndLANHostOrigin(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "bright.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open file store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingWebTLSEnabled}, "value", true); err != nil {
		t.Fatalf("enable web.tls_enabled: %v", err)
	}

	srv := NewServer(st, nil, nil, nil, "0.0.0.0:0")
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start tls web server: %v", err)
	}
	defer srv.Stop(context.Background())

	if !strings.HasPrefix(baseURL, "https://") || !srv.TLSEnabled() {
		t.Fatalf("expected https URL and TLSEnabled=true, got %q (tls=%v)", baseURL, srv.TLSEnabled())
	}
	certPath := filepath.Join(dir, "web-tls.crt")
	keyPath := filepath.Join(dir, "web-tls.key")
	for _, p := range []string{certPath, keyPath} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s perms=%v err=%v, want 0600", p, fi, err)
		}
	}
	certRaw, _ := os.ReadFile(certPath)
	blk, _ := pem.Decode(certRaw)
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}
	if !slices.Contains(cert.DNSNames, "localhost") {
		t.Fatalf("cert missing localhost SAN: %v", cert.DNSNames)
	}

	tlsClient := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	bootResp, err := tlsClient.Get(baseURL + "/?token=" + srv.AuthToken())
	if err != nil {
		t.Fatalf("HTTPS GET /?token=: %v", err)
	}
	_ = bootResp.Body.Close()
	if sc := bootResp.Header.Get("Set-Cookie"); !strings.Contains(sc, "Secure") || !strings.Contains(sc, "SameSite=Lax") {
		t.Fatalf("expected Secure + SameSite=Lax cookie over TLS, got %q", sc)
	}

	// Bound to 0.0.0.0: same-origin LAN Host+Origin allowed; cross-origin Origin rejected with 403.
	sameOriginReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/nouns", nil)
	sameOriginReq.Host = "192.168.1.42:7420"
	sameOriginReq.Header.Set("Origin", "https://192.168.1.42:7420")
	sameOriginReq.Header.Set("Authorization", "Bearer "+srv.AuthToken())
	okLAN, err := tlsClient.Do(sameOriginReq)
	if err != nil {
		t.Fatalf("LAN same-origin request: %v", err)
	}
	_ = okLAN.Body.Close()
	if okLAN.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for same-origin LAN request, got %d", okLAN.StatusCode)
	}

	crossOriginReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/nouns", nil)
	crossOriginReq.Host = "192.168.1.42:7420"
	crossOriginReq.Header.Set("Origin", "https://evil.example")
	crossOriginReq.Header.Set("Authorization", "Bearer "+srv.AuthToken())
	badLAN, err := tlsClient.Do(crossOriginReq)
	if err != nil {
		t.Fatalf("LAN cross-origin request: %v", err)
	}
	_ = badLAN.Body.Close()
	if badLAN.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin LAN request, got %d", badLAN.StatusCode)
	}
}

func TestWebSecondaryServerPreservesExistingAuthToken(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "bright.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open file store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	// Even with web.persist_auth_token=false, a secondary server must never clobber
	// or delete a live primary server's web-auth.token on disk.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingWebPersistAuthToken}, "value", false); err != nil {
		t.Fatalf("disable persist_auth_token: %v", err)
	}

	primary := NewServer(st, nil, nil, nil, "127.0.0.1:0")
	if _, err := primary.Start(); err != nil {
		t.Fatalf("start primary: %v", err)
	}
	defer primary.Stop(ctx)
	wantTok := primary.AuthToken()

	secondary := NewServer(st, nil, nil, nil, "127.0.0.1:0")
	secondary.SetPreserveToken(true)
	if _, err := secondary.Start(); err != nil {
		t.Fatalf("start secondary: %v", err)
	}
	if got := secondary.AuthToken(); got != wantTok {
		t.Fatalf("secondary token = %q, want primary token %q", got, wantTok)
	}
	if got := ReadAuthToken(dbPath); got != wantTok {
		t.Fatalf("token file after secondary Start = %q, want %q", got, wantTok)
	}
	if err := secondary.Stop(ctx); err != nil {
		t.Fatalf("stop secondary: %v", err)
	}
	if got := ReadAuthToken(dbPath); got != wantTok {
		t.Fatalf("token file after secondary Stop = %q, want primary token %q preserved", got, wantTok)
	}
}

func TestWebQueryTokenSupersedesStaleCookieOnMDPath(t *testing.T) {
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
	dir := t.TempDir()
	mdFile := filepath.Join(dir, "guide.md")
	if err := os.WriteFile(mdFile, []byte("# Stale Cookie Recovery\n\nIt works!\n"), 0o644); err != nil {
		t.Fatalf("write guide.md: %v", err)
	}
	if _, err := st.Create(ctx, "project", "proj-stale-cookie", map[string]any{"title": "Stale Cookie", "cwd": dir}); err != nil {
		t.Fatalf("create project: %v", err)
	}

	srv := NewServer(st, catalog.NewDefault(), nil, nil, "127.0.0.1:0")
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer srv.Stop(ctx)

	mdPath := mdweb.PathURL("/md", mdFile, false)
	noFollow := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// Browser navigation carrying a stale cookie AND a fresh valid ?token= must
	// accept ?token=, overwrite the stale cookie, and 303-redirect to the clean path.
	req, _ := http.NewRequest(http.MethodGet, WithAuthToken(baseURL+mdPath, srv.AuthToken()), nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.AddCookie(&http.Cookie{Name: authCookieName, Value: "stale-token-from-previous-daemon"})
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatalf("GET md with stale cookie + valid token: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != mdPath {
		t.Fatalf("expected 303 -> %q, got %d -> %q", mdPath, resp.StatusCode, resp.Header.Get("Location"))
	}
	if sc := resp.Header.Get("Set-Cookie"); !strings.Contains(sc, authCookieName+"="+srv.AuthToken()) {
		t.Fatalf("expected Set-Cookie with fresh token, got %q", sc)
	}

	// Invalid ?token= with stale cookie must still reject with 401 and strip token from next.
	badReq, _ := http.NewRequest(http.MethodGet, WithAuthToken(baseURL+mdPath, "wrong-token"), nil)
	badReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	badReq.AddCookie(&http.Cookie{Name: authCookieName, Value: "stale-token-from-previous-daemon"})
	badResp, err := noFollow.Do(badReq)
	if err != nil {
		t.Fatalf("GET md with invalid token: %v", err)
	}
	badBody, _ := io.ReadAll(badResp.Body)
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized || strings.Contains(string(badBody), "wrong-token") {
		t.Fatalf("expected 401 without leaking invalid token in login form, got status=%d", badResp.StatusCode)
	}
}

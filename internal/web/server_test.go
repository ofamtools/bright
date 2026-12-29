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

	// 1. Index HTML
	resp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(htmlBytes), "mabuchii") {
		t.Fatalf("unexpected GET /: status=%d", resp.StatusCode)
	}

	// 2. POST /api/action -> create task + create custom page
	postAction := func(action string, args map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"action": action, "args": args})
		r, err := http.Post(baseURL+"/api/action", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatalf("POST /api/action %s: %v", action, err)
		}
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

	// 3. GET /api/overview reflects both records
	ovResp, err := http.Get(baseURL + "/api/overview")
	if err != nil {
		t.Fatalf("GET /api/overview: %v", err)
	}
	var ov map[string]any
	_ = json.NewDecoder(ovResp.Body).Decode(&ov)
	_, _ = io.Copy(io.Discard, ovResp.Body)
	_ = ovResp.Body.Close()
	if ov["openTaskCount"].(float64) < 1 || ov["todayTaskCount"].(float64) < 1 || ov["pageCount"].(float64) < 1 {
		t.Fatalf("unexpected overview counts: %+v", ov)
	}

	// 4. GET /api/records?kind=task&today=1 returns our Today task
	recResp, err := http.Get(baseURL + "/api/records?kind=task&today=1")
	if err != nil {
		t.Fatalf("GET /api/records: %v", err)
	}
	rawRecs, _ := io.ReadAll(recResp.Body)
	_ = recResp.Body.Close()
	if !strings.Contains(string(rawRecs), "Web UI Task") {
		t.Fatalf("expected Web UI Task in today records, got %s", string(rawRecs))
	}

	// 5. GET /api/record/page/web-audit returns full record
	detResp, err := http.Get(baseURL + "/api/record/page/web-audit")
	if err != nil {
		t.Fatalf("GET /api/record/page/web-audit: %v", err)
	}
	rawDet, _ := io.ReadAll(detResp.Body)
	_ = detResp.Body.Close()
	if detResp.StatusCode != 200 || !strings.Contains(string(rawDet), "Hello Web") {
		t.Fatalf("unexpected page detail (%d): %s", detResp.StatusCode, string(rawDet))
	}

	// 6. GET /page/<slug> serves the dedicated single-pane Web UI page route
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

	// 1. Markdown file via mdweb.PathURL renders HTML containing the markdown content.
	mdURL := baseURL + mdweb.PathURL("/md", absMD, false)
	resp, err := http.Get(mdURL)
	if err != nil {
		t.Fatalf("GET %s: %v", mdURL, err)
	}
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
	dirResp, err := http.Get(dirURL)
	if err != nil {
		t.Fatalf("GET %s: %v", dirURL, err)
	}
	dirHTML, _ := io.ReadAll(dirResp.Body)
	_ = dirResp.Body.Close()
	if dirResp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status=%d body=%s", dirURL, dirResp.StatusCode, string(dirHTML))
	}
	if !strings.Contains(string(dirHTML), "sample.md") {
		t.Fatalf("expected directory index to list sample.md, got: %s", string(dirHTML))
	}

	// 3. /files/... redirects with 307 to /md/files/... preserving query.
	noFollow := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	redirResp, err := noFollow.Get(baseURL + "/files/tmp/foo.txt?sort=name")
	if err != nil {
		t.Fatalf("GET /files/...: %v", err)
	}
	_, _ = io.Copy(io.Discard, redirResp.Body)
	_ = redirResp.Body.Close()
	if redirResp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected 307 for /files/..., got %d", redirResp.StatusCode)
	}
	if loc := redirResp.Header.Get("Location"); loc != "/md/files/tmp/foo.txt?sort=name" {
		t.Fatalf("expected redirect to /md/files/tmp/foo.txt?sort=name, got %q", loc)
	}

	// 4. /md redirects with 301 to /md/.
	mdRootResp, err := noFollow.Get(baseURL + "/md")
	if err != nil {
		t.Fatalf("GET /md: %v", err)
	}
	_, _ = io.Copy(io.Discard, mdRootResp.Body)
	_ = mdRootResp.Body.Close()
	if mdRootResp.StatusCode != http.StatusMovedPermanently || mdRootResp.Header.Get("Location") != "/md/" {
		t.Fatalf("expected 301 -> /md/, got %d -> %q", mdRootResp.StatusCode, mdRootResp.Header.Get("Location"))
	}

	// 5. Existing / and /api/overview still return 200.
	idxResp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_, _ = io.Copy(io.Discard, idxResp.Body)
	_ = idxResp.Body.Close()
	if idxResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", idxResp.StatusCode)
	}
	ovResp, err := http.Get(baseURL + "/api/overview")
	if err != nil {
		t.Fatalf("GET /api/overview: %v", err)
	}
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
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Stop(shutCtx); err != nil {
			t.Errorf("stop web server: %v", err)
		}
	}()

	want := filepath.Join(dir, "mdweb-index.json")
	if got := srv.mdWeb.Index().Path(); got != want {
		t.Fatalf("mdWeb index path = %q, want %q", got, want)
	}
}

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/store"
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
		_ = srv.Stop(shutCtx)
	}()

	// 1. Index HTML
	resp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(htmlBytes), "bright") {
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
		defer r.Body.Close()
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

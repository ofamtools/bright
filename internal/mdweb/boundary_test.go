package mdweb

import (
	"context"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestZeroBrightInternalImports(t *testing.T) {
	fset := token.NewFileSet()
	seen := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != "." && (d.Name() == "assets" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		seen++
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			imp, _ := strconv.Unquote(spec.Path.Value)
			if strings.HasPrefix(imp, "bright/") {
				t.Errorf("%s imports %s; o-mdweb must have zero Bright internal imports", path, imp)
			}
		}
		return nil
	})
	if err != nil || seen == 0 {
		t.Fatalf("checked %d files: %v", seen, err)
	}
}

func TestServiceFacadeHasExactSevenMethods(t *testing.T) {
	if reflect.TypeFor[Facade]() != reflect.TypeFor[Service]() {
		t.Fatal("Facade must be an alias for Service")
	}
	typ := reflect.TypeFor[Service]()
	want := []string{"Close", "Handler", "Open", "Render", "Save", "Serve", "Watch"}
	got := make([]string, 0, typ.NumMethod())
	for i := range typ.NumMethod() {
		got = append(got, typ.Method(i).Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("Service methods = %v, want exact 7-method facade %v", got, want)
	}
}

func TestFacadePathTraversalProtectionStaysInsideRoot(t *testing.T) {
	outer := t.TempDir()
	root := filepath.Join(outer, "allowed")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(outer, "secret.md")
	if err := os.WriteFile(secretPath, []byte("# Secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowedPath := filepath.Join(root, "doc.md")
	if err := os.WriteFile(allowedPath, []byte("# Allowed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkFile := filepath.Join(root, "link-secret.md")
	if err := os.Symlink(secretPath, symlinkFile); err != nil {
		t.Fatal(err)
	}
	symlinkDir := filepath.Join(root, "link-out")
	if err := os.Symlink(outer, symlinkDir); err != nil {
		t.Fatal(err)
	}

	svc := New(Config{RootDir: root, IndexPath: "memory"})
	defer func() { _ = svc.Close() }()

	if doc, err := svc.Open("doc.md"); err != nil || doc.Title != "Allowed" {
		t.Fatalf("Open allowed file: doc=%+v err=%v", doc, err)
	}

	badPaths := []string{
		"../secret.md",
		"sub/../../secret.md",
		secretPath,
		"/etc/passwd",
		"doc.md\x00.txt",
		"link-secret.md",
		"link-out/secret.md",
		"link-out/new-escape.md",
	}
	for _, p := range badPaths {
		if _, err := svc.Open(p); err == nil {
			t.Errorf("Open(%q) succeeded; expected jail error", p)
		}
		if _, err := svc.Save(p, "# Overwritten\n"); err == nil {
			t.Errorf("Save(%q) succeeded; expected jail error", p)
		}
		if _, err := svc.Watch(context.Background(), p); err == nil {
			t.Errorf("Watch(%q) succeeded; expected jail error", p)
		}
	}

	// Verify HTTP handler enforces the same jail boundary.
	req := httptest.NewRequest(http.MethodGet, "/api/doc?file=../secret.md", nil)
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("GET /api/doc?file=../secret.md status = %d, want %d", rec.Code, http.StatusForbidden)
	}

	// Verify secret file was never altered and escaped file was never created.
	gotSecret, err := os.ReadFile(secretPath)
	if err != nil || string(gotSecret) != "# Secret\n" {
		t.Fatalf("secret file mutated: %q (%v)", string(gotSecret), err)
	}
	if _, err := os.Stat(filepath.Join(outer, "new-escape.md")); !os.IsNotExist(err) {
		t.Fatalf("escaped file was created outside root")
	}
}

func TestFacadeAtomicSaveLeavesNoPartialFiles(t *testing.T) {
	root := t.TempDir()
	docPath := filepath.Join(root, "notes.md")
	initial := "# Initial\n\n- [ ] task one\n"
	if err := os.WriteFile(docPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := New(Config{RootDir: root, IndexPath: "memory"})
	defer func() { _ = svc.Close() }()

	updated := "# Updated\n\n- [x] task one\n"
	saved, err := svc.Save("notes.md", updated)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Source != updated || saved.Title != "Updated" || saved.Revision == "" {
		t.Fatalf("unexpected saved doc: %+v", saved)
	}
	info, err := os.Stat(docPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("Save changed file permissions to %o, want 0600", info.Mode().Perm())
	}

	// Failed save into missing directory must not leave any temp files or corrupt notes.md.
	if _, err := svc.Save("missing-dir/file.md", "partial"); err == nil {
		t.Fatal("expected Save into missing directory to fail")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".mdweb-") || strings.HasSuffix(ent.Name(), ".tmp") {
			t.Errorf("stray temporary file left behind: %s", ent.Name())
		}
	}
	got, err := os.ReadFile(docPath)
	if err != nil || string(got) != updated {
		t.Fatalf("notes.md content = %q (%v), want %q", string(got), err, updated)
	}
}

func TestFacadeServeRenderAndWatchLifecycle(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "demo.md"), []byte("# Hello\n\nWorld\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := New(Config{RootDir: root, IndexPath: "memory"})
	defer func() { _ = svc.Close() }()

	doc, err := svc.Open("demo.md")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rendered, err := svc.Render(doc)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(rendered.BodyHTML, "Hello") || !strings.Contains(rendered.FullHTML, "World") {
		t.Fatalf("Render output missing expected HTML: body=%q", rendered.BodyHTML)
	}

	watchCtx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()
	events, err := svc.Watch(watchCtx, "demo.md")
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	saved, err := svc.Save("demo.md", "# Hello\n\nUpdated body\n")
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	select {
	case ev := <-events:
		if ev.Path != "demo.md" || ev.Revision != saved.Revision {
			t.Fatalf("WatchEvent = %+v, want path=demo.md rev=%s", ev, saved.Revision)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WatchEvent after Save")
	}

	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()
	baseURL, err := svc.Serve(serveCtx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}
	resp, err := http.Get(baseURL + "/view?file=demo.md")
	if err != nil {
		t.Fatalf("GET /view: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Updated body") {
		t.Fatalf("GET /view status=%d body missing updated content", resp.StatusCode)
	}

	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := svc.Serve(context.Background(), "127.0.0.1:0"); err == nil {
		t.Fatal("Serve after Close must return an error")
	}
}

// openEventStream connects an SSE client and returns once the stream is live.
func openEventStream(t *testing.T, baseURL string) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(baseURL + "/api/events?file=demo.md")
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if _, err := resp.Body.Read(make([]byte, 1)); err != nil {
		t.Fatalf("read first event: %v", err)
	}
}

func newDemoService(t *testing.T) Service {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "demo.md"), []byte("# Hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(Config{RootDir: root, IndexPath: "memory"})
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestFacadeCloseEndsEventStreamsWithoutWaiting(t *testing.T) {
	svc := newDemoService(t)
	baseURL, err := svc.Serve(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	openEventStream(t, baseURL)
	start := time.Now()
	if err := svc.Close(); err != nil {
		t.Fatalf("Close with an open event stream: %v", err)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("Close took %s with an open event stream", took)
	}
}

func TestFacadeServesAgainAfterContextCancel(t *testing.T) {
	svc := newDemoService(t)
	ctx, cancel := context.WithCancel(context.Background())
	first, err := svc.Serve(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	openEventStream(t, first)
	cancel()
	if _, err := svc.Serve(ctx, ""); err != context.Canceled {
		t.Fatalf("Serve with a cancelled context: err = %v, want %v", err, context.Canceled)
	}

	// The old server stops in the background; after that Serve binds anew.
	second := first
	for deadline := time.Now().Add(5 * time.Second); second == first && time.Now().Before(deadline); {
		if second, err = svc.Serve(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if second == first {
		t.Fatal("Serve still returns the URL of the stopped server")
	}
	resp, err := http.Get(second + "/view?file=demo.md")
	if err != nil {
		t.Fatalf("GET from the second server: %v", err)
	}
	_ = resp.Body.Close()
}

func TestFacadeWatchDuringCloseLeavesNothingRunning(t *testing.T) {
	for range 50 {
		svc := newDemoService(t)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				<-start
				events, err := svc.Watch(context.Background(), "demo.md")
				if err != nil {
					if err != ErrServiceClosed {
						t.Errorf("Watch during Close: %v", err)
					}
					return
				}
				for range events {
				}
			})
		}
		close(start)
		if err := svc.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		h := svc.(*service).handler
		h.mu.Lock()
		left := len(h.pollers)
		h.mu.Unlock()
		if left != 0 {
			t.Fatalf("%d file pollers left after Close", left)
		}
		wg.Wait()
	}
}

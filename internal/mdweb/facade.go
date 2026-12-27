package mdweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrServiceClosed is returned when Serve is called after Close.
var ErrServiceClosed = errors.New("mdweb service is closed")

// Document is a value snapshot of a loaded Markdown or Mermaid document.
type Document struct {
	Path     string
	AbsPath  string
	Revision string
	Title    string
	Source   string
	IR       *DocumentIR
}

// RenderedDocument holds the deterministic HTML outputs produced by Render.
type RenderedDocument struct {
	Path     string
	Revision string
	Title    string
	BodyHTML string
	TOCHTML  string
	FullHTML string
}

// WatchEvent reports a file revision change observed by Watch.
type WatchEvent struct {
	Path     string
	Revision string
}

// Service is the narrow 7-method o-mdweb facade for serving, opening,
// saving, watching, and rendering Markdown/Mermaid documents.
type Service interface {
	Serve(ctx context.Context, addr string) (string, error)
	Handler() http.Handler
	Open(path string) (Document, error)
	Save(path, content string) (Document, error)
	Watch(ctx context.Context, path string) (<-chan WatchEvent, error)
	Render(doc Document) (RenderedDocument, error)
	Close() error
}

// Facade is an alias for Service.
type Facade = Service

var _ Service = (*service)(nil)

type service struct {
	handler  *Handler
	mu       sync.Mutex
	listener net.Listener
	httpSrv  *http.Server
	url      string
	closed   bool
	stopCh   chan struct{}
	stopOnce sync.Once
	watchWg  sync.WaitGroup
	serveWg  sync.WaitGroup
}

// New constructs a standalone o-mdweb Service configured by cfg.
func New(cfg Config) Service {
	return &service{
		handler: NewHandler(cfg),
		stopCh:  make(chan struct{}),
	}
}

// Handler returns the underlying HTTP handler for mounting inside an existing server.
func (s *service) Handler() http.Handler {
	return s.handler
}

// Serve binds addr (defaulting to "127.0.0.1:0") and serves the mdweb UI and APIs
// until ctx is cancelled or Close is called. It returns the bound http:// URL.
func (s *service) Serve(ctx context.Context, addr string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", ErrServiceClosed
	}
	if s.listener != nil {
		u := s.url
		s.mu.Unlock()
		return u, nil
	}
	s.mu.Unlock()

	if strings.TrimSpace(addr) == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", fmt.Errorf("mdweb listen %s: %w", addr, err)
	}

	httpSrv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	u := "http://" + ln.Addr().String()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return "", ErrServiceClosed
	}
	if s.listener != nil {
		existing := s.url
		s.mu.Unlock()
		_ = ln.Close()
		return existing, nil
	}
	s.listener = ln
	s.httpSrv = httpSrv
	s.url = u
	serveDone := make(chan struct{})
	s.serveWg.Add(2)
	s.mu.Unlock()

	go func() {
		defer s.serveWg.Done()
		defer close(serveDone)
		defer s.forgetServer(httpSrv)
		_ = httpSrv.Serve(ln)
	}()
	go func() {
		defer s.serveWg.Done()
		select {
		case <-ctx.Done():
			_ = stopServer(httpSrv)
		case <-s.stopCh:
		case <-serveDone:
		}
	}()
	return u, nil
}

// forgetServer clears the bound address of a stopped server, so that a later
// Serve binds anew. A server that was started since then is left alone.
func (s *service) forgetServer(httpSrv *http.Server) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.httpSrv != httpSrv {
		return
	}
	s.httpSrv = nil
	s.listener = nil
	s.url = ""
}

// stopServer shuts httpSrv down gracefully and cuts the connections that are
// still open after two seconds.
func stopServer(httpSrv *http.Server) error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		return httpSrv.Close()
	}
	return nil
}

// Open reads and parses a document inside the configured root boundary.
func (s *service) Open(path string) (Document, error) {
	return s.handler.openDocument(path)
}

// Save atomically writes content to path inside the configured root boundary,
// notifies active watchers, and returns the freshly parsed Document.
func (s *service) Save(path, content string) (Document, error) {
	return s.handler.saveDocument(path, content)
}

// Watch subscribes to revision updates for path until ctx is cancelled or Close is called.
func (s *service) Watch(ctx context.Context, path string) (<-chan WatchEvent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrServiceClosed
	}
	// Counted before subscribing, so that Close waits for this call before it
	// closes the handler.
	s.watchWg.Add(1)
	s.mu.Unlock()

	displayFile, rawCh, unsub, handlerDone, err := s.handler.subscribeWatch(path)
	if err != nil {
		s.watchWg.Done()
		return nil, err
	}

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		unsub()
		s.watchWg.Done()
		return nil, ErrServiceClosed
	}

	out := make(chan WatchEvent, 16)
	go func() {
		defer s.watchWg.Done()
		defer unsub()
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopCh:
				return
			case <-handlerDone:
				return
			case msg := <-rawCh:
				ev, ok := parseWatchSSE(msg, displayFile)
				if !ok {
					continue
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				case <-s.stopCh:
					return
				case <-handlerDone:
					return
				}
			}
		}
	}()
	return out, nil
}

// Render turns doc into deterministic body, TOC, and full-page HTML.
func (s *service) Render(doc Document) (RenderedDocument, error) {
	return s.handler.renderDocument(doc)
}

// Close shuts down any active HTTP server, stops watchers, and releases resources.
func (s *service) Close() error {
	var shutdownErr error
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.mu.Lock()
		s.closed = true
		srv := s.httpSrv
		s.httpSrv = nil
		s.listener = nil
		s.url = ""
		s.mu.Unlock()

		s.watchWg.Wait()
		// The handler ends its SSE streams, which Shutdown would wait for.
		s.handler.Close()
		if srv != nil {
			shutdownErr = stopServer(srv)
		}
		s.serveWg.Wait()
	})
	return shutdownErr
}

func (h *Handler) openDocument(path string) (Document, error) {
	doc, err := h.loadDocument(path)
	if err != nil {
		return Document{}, err
	}
	return Document{
		Path:     doc.displayFile,
		AbsPath:  doc.absPath,
		Revision: doc.ir.Revision,
		Title:    doc.ir.Title,
		Source:   doc.source,
		IR:       doc.ir,
	}, nil
}

func (h *Handler) checkAncestorJailed(target string) error {
	if !containsPath(h.rootDir, target) {
		return &httpError{http.StatusForbidden, "path escapes served root directory"}
	}
	cur := filepath.Clean(target)
	for {
		eval, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if !containsPath(h.evalRoot, filepath.Clean(eval)) {
				return &httpError{http.StatusForbidden, "path escapes served root directory"}
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return &httpError{http.StatusForbidden, "path escapes served root directory"}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return &httpError{http.StatusForbidden, "path escapes served root directory"}
		}
		cur = parent
	}
}

func (h *Handler) resolveSavePath(fileParam string) (string, string, error) {
	if strings.ContainsRune(fileParam, 0) {
		return "", "", &httpError{http.StatusBadRequest, "invalid file path"}
	}
	if !h.cfg.AllowAnyLocalFile {
		if abs, display, ok := h.resolveIndexedDocPath(fileParam); ok {
			return abs, display, nil
		}
		abs, display, err := h.resolveJailedPath(fileParam)
		if err != nil {
			return "", "", err
		}
		if err := h.checkAncestorJailed(abs); err != nil {
			return "", "", err
		}
		return abs, display, nil
	}
	return h.resolveDocPath(fileParam)
}

func (h *Handler) saveDocument(path, content string) (Document, error) {
	absPath, displayFile, err := h.resolveSavePath(path)
	if err != nil {
		return Document{}, err
	}
	lock := h.fileLock(displayFile)
	lock.Lock()
	defer lock.Unlock()

	if info, err := os.Stat(absPath); err == nil && info.IsDir() {
		return Document{}, &httpError{http.StatusBadRequest, "path is a directory: " + displayFile}
	}
	if err := atomicWriteFile(absPath, content); err != nil {
		return Document{}, err
	}
	nextDoc, err := h.loadDocument(displayFile)
	if err != nil {
		return Document{}, err
	}
	h.broadcastDocUpdate(displayFile, nextDoc.ir.Revision)
	return Document{
		Path:     nextDoc.displayFile,
		AbsPath:  nextDoc.absPath,
		Revision: nextDoc.ir.Revision,
		Title:    nextDoc.ir.Title,
		Source:   nextDoc.source,
		IR:       nextDoc.ir,
	}, nil
}

func (h *Handler) subscribeWatch(path string) (string, <-chan string, func(), <-chan struct{}, error) {
	doc, err := h.loadDocument(path)
	if err != nil {
		return "", nil, nil, nil, err
	}
	rawCh, unsub := h.subscribeDoc(doc.displayFile, doc.absPath, doc.ir.Revision)
	return doc.displayFile, rawCh, unsub, h.done, nil
}

func parseWatchSSE(msg, fallbackPath string) (WatchEvent, bool) {
	for line := range strings.SplitSeq(msg, "\n") {
		payload, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var data struct {
			File     string `json:"file"`
			Revision string `json:"revision"`
		}
		if err := json.Unmarshal([]byte(payload), &data); err != nil || data.Revision == "" {
			continue
		}
		if data.File == "" {
			data.File = fallbackPath
		}
		return WatchEvent{Path: data.File, Revision: data.Revision}, true
	}
	return WatchEvent{}, false
}

func (h *Handler) renderDocument(doc Document) (RenderedDocument, error) {
	ir := doc.IR
	docFile := doc.Path
	if ir == nil {
		ir = ParseMarkdown(doc.Source, ParseOptions{File: docFile})
	}
	if docFile == "" {
		docFile = ir.File
	}
	bodyHTML, tocHTML := RenderDocumentHTML(ir, h.basePath, docFile)
	query, custom := h.assetPageOptions()
	var files []string
	if docFile != "" {
		files = []string{docFile}
	}
	fullHTML := RenderFullPage(PageRenderOptions{
		IR:                        ir,
		Source:                    doc.Source,
		Files:                     files,
		RootLabel:                 h.rootLabel(),
		BasePath:                  h.basePath,
		AbsolutePath:              doc.AbsPath,
		AssetQuery:                query,
		CustomStylesheet:          custom,
		PairedHTML:                h.pairedHTMLForDoc(doc.AbsPath),
		DisableSideBySide:         h.cfg.DisableSideBySide,
		DisableSideBySideProxy:    h.cfg.DisableSideBySideProxy,
		DisableSideBySideProxyBar: h.cfg.DisableSideBySideProxyBar,
		SideBySideProxyMode:       h.cfg.SideBySideProxyMode,
	})
	return RenderedDocument{
		Path:     docFile,
		Revision: ir.Revision,
		Title:    ir.Title,
		BodyHTML: bodyHTML,
		TOCHTML:  tocHTML,
		FullHTML: fullHTML,
	}, nil
}

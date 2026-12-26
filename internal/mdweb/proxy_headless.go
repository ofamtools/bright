package mdweb

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	proxySnapshotTTL = time.Minute
	proxyCaptureTime = 35 * time.Second
)

// HeadlessOptions describes the viewport used to hydrate and capture a page.
type HeadlessOptions struct {
	Width, Height     int
	DeviceScaleFactor float64
}

// HeadlessRenderer captures a fresh browser page. Header rules are keyed by
// host pattern and must be matched separately for every browser request.
type HeadlessRenderer interface {
	RenderDOM(ctx context.Context, targetURL string, headers map[string]map[string]string, opts HeadlessOptions) ([]byte, error)
	Screenshot(ctx context.Context, targetURL string, headers map[string]map[string]string, opts HeadlessOptions) ([]byte, error)
}

// ErrHeadlessUnavailable indicates that no Chrome renderer could be started.
var ErrHeadlessUnavailable = errors.New("headless Chrome unavailable")

type proxySnapshot struct {
	body  []byte
	final string
	at    time.Time
}

type proxySnapshotCache struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]proxySnapshot
	active  chan struct{}
}

func (cache *proxySnapshotCache) load(key [sha256.Size]byte) (proxySnapshot, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry, ok := cache.entries[key]
	return entry, ok && time.Since(entry.at) < proxySnapshotTTL
}

func (cache *proxySnapshotCache) store(key [sha256.Size]byte, entry proxySnapshot) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries == nil {
		cache.entries = make(map[[sha256.Size]byte]proxySnapshot)
	}
	var oldest [sha256.Size]byte
	var earliest time.Time
	for key, current := range cache.entries {
		if time.Since(current.at) >= proxySnapshotTTL {
			delete(cache.entries, key)
		} else if earliest.IsZero() || current.at.Before(earliest) {
			oldest, earliest = key, current.at
		}
	}
	if len(cache.entries) >= 8 {
		delete(cache.entries, oldest)
	}
	cache.entries[key] = entry
}

func (cache *proxySnapshotCache) captureSlot() chan struct{} {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.active == nil {
		cache.active = make(chan struct{}, 2)
	}
	return cache.active
}

func proxySnapshotOptions(query url.Values) (HeadlessOptions, bool) {
	opts := HeadlessOptions{Width: 1280, Height: 900, DeviceScaleFactor: 1}
	for _, dimension := range []struct {
		name string
		dest *int
	}{{"w", &opts.Width}, {"h", &opts.Height}} {
		if value := query.Get(dimension.name); value != "" {
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > 4096 {
				return opts, false
			}
			*dimension.dest = n
		}
	}
	if value := query.Get("dpr"); value != "" {
		n, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(n) || n < 1 || n > 3 {
			return opts, false
		}
		opts.DeviceScaleFactor = n
	}
	return opts, true
}

func (h *Handler) handleProxySnapshot(w http.ResponseWriter, r *http.Request, target *url.URL, rules map[string]map[string]string, strategy string, image bool) {
	query := r.URL.Query()
	opts, ok := proxySnapshotOptions(query)
	w.Header().Set("Cache-Control", "no-store")
	if !ok {
		http.Error(w, "invalid headless viewport", http.StatusBadRequest)
		return
	}
	entry, err := h.captureProxySnapshot(r, target, rules, strategy, opts, query.Get("fresh") == "1")
	if err != nil {
		var auth *proxyChromeAuthError
		switch {
		case errors.As(err, &auth):
			authTarget := auth.targetURL()
			writeProxyDiagnostics(w.Header(), strategy, authTarget, rules)
			writeProxyUnauthorized(w, authTarget, proxyHeadersForHost(rules, authTarget.Hostname()) != nil)
		case errors.Is(err, ErrHeadlessUnavailable):
			writeProxyHTML(w, http.StatusServiceUnavailable, "<!doctype html><meta charset=utf-8><title>Chrome unavailable</title><h1>Headless Chrome unavailable</h1><p>Install Chromium or configure HeadlessChromePath or BRIGHT_CHROME_PATH.</p>")
		default:
			writeProxyFetchError(w, err)
		}
		return
	}
	if final, err := parseProxyTarget(entry.final); err == nil {
		target = final
	}
	writeProxyDiagnostics(w.Header(), strategy, target, rules)
	if image {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", strconv.Itoa(len(entry.body)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(entry.body)
		}
		return
	}
	w.Header().Add("Content-Security-Policy", frozenProxyCSP)
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		return
	}
	_, endpoint := proxySelfURLs(r, h.basePath)
	if strategy == "render" {
		body := freezeProxyHTML(entry.body, target, endpoint+"/static", rules)
		writeProxyHTML(w, http.StatusOK, string(body))
		return
	}
	query.Del("fresh")
	source := endpoint + "/shot.img?" + query.Encode()
	writeProxyHTML(w, http.StatusOK, `<!doctype html><meta charset=utf-8><title>Page screenshot</title><style>body{margin:0}img{display:block;width:100%;height:auto}</style><img alt="Full-page screenshot" src="`+
		html.EscapeString(source)+`">`+proxyScriptElement(string(ProxyShimJS)))
}

func (h *Handler) captureProxySnapshot(r *http.Request, target *url.URL, rules map[string]map[string]string, strategy string, opts HeadlessOptions, fresh bool) (proxySnapshot, error) {
	config, _ := json.Marshal([]any{target.String(), strategy, opts, rules})
	key := sha256.Sum256(config)
	if entry, ok := h.proxySnapshots.load(key); ok && !fresh {
		return entry, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), proxyCaptureTime)
	defer cancel()
	slots := h.proxySnapshots.captureSlot()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return proxySnapshot{}, ctx.Err()
	case <-h.done:
		return proxySnapshot{}, http.ErrServerClosed
	}
	if entry, ok := h.proxySnapshots.load(key); ok && !fresh {
		return entry, nil
	}
	entry := proxySnapshot{final: target.String()}
	renderer := h.cfg.HeadlessRenderer
	if renderer == nil {
		renderer = chromeProxyRenderer{path: h.cfg.HeadlessChromePath, final: &entry.final, blocked: func(upstream *url.URL) bool {
			return proxyIsCurrentServer(r, upstream)
		}}
	}
	var err error
	if strategy == "render" {
		entry.body, err = renderer.RenderDOM(ctx, target.String(), rules, opts)
	} else {
		entry.body, err = renderer.Screenshot(ctx, target.String(), rules, opts)
	}
	if err == nil && len(entry.body) > proxyMaxBody {
		err = errors.New("headless snapshot exceeds the response size limit")
	}
	if err == nil {
		entry.at = time.Now()
		h.proxySnapshots.store(key, entry)
	}
	return entry, err
}

type chromeProxyRenderer struct {
	path    string
	blocked func(*url.URL) bool
	final   *string
}

func (renderer chromeProxyRenderer) RenderDOM(ctx context.Context, targetURL string, headers map[string]map[string]string, opts HeadlessOptions) ([]byte, error) {
	return renderer.capture(ctx, targetURL, headers, opts, false)
}

func (renderer chromeProxyRenderer) Screenshot(ctx context.Context, targetURL string, headers map[string]map[string]string, opts HeadlessOptions) ([]byte, error) {
	return renderer.capture(ctx, targetURL, headers, opts, true)
}

func (renderer chromeProxyRenderer) executable() (string, error) {
	for _, candidate := range []string{renderer.path, os.Getenv("BRIGHT_CHROME_PATH")} {
		if candidate != "" {
			if path, err := exec.LookPath(candidate); err == nil {
				return path, nil
			}
			return "", ErrHeadlessUnavailable
		}
	}
	for _, candidate := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium"} {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", ErrHeadlessUnavailable
}

func (renderer chromeProxyRenderer) capture(ctx context.Context, target string, headers map[string]map[string]string, opts HeadlessOptions, screenshot bool) ([]byte, error) {
	binary, err := renderer.executable()
	if err != nil {
		return nil, err
	}
	cdp, closeChrome, err := startProxyChrome(ctx, binary)
	if err != nil {
		return nil, err
	}
	defer closeChrome()
	cdp.configure(headers, renderer.blocked)
	if err := cdp.navigate(target, opts); err != nil {
		return nil, err
	}
	if renderer.final != nil {
		if final := cdp.finalURL(); final != "" {
			*renderer.final = final
		}
	}
	if screenshot {
		return cdp.screenshot(opts)
	}
	var value string
	err = cdp.evaluate(proxyDOMSnapshotJS, &value)
	return []byte(value), err
}

type proxyCDPArgs map[string]any

type proxyCDPMessage struct {
	ID      int             `json:"id,omitempty"`
	Session string          `json:"sessionId,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

type proxyCDP struct {
	ctx      context.Context
	write    io.Writer
	incoming <-chan proxyCDPMessage
	nextID   int
	session  string
	rules    map[string]map[string]string
	blocked  func(*url.URL) bool
	frame    string
	loader   string
	final    string
	auth     *proxyChromeAuthError
	loads    map[string]proxyPageLoad
}

type proxyPageLoad struct{ loaded, idle bool }

type proxyChromeAuthError struct{ target *url.URL }

func (*proxyChromeAuthError) Error() string         { return "upstream authentication required" }
func (e *proxyChromeAuthError) targetURL() *url.URL { return e.target }

func (cdp *proxyCDP) configure(rules map[string]map[string]string, blocked func(*url.URL) bool) {
	cdp.rules, cdp.blocked = rules, blocked
}

func (cdp *proxyCDP) finalURL() string { return cdp.final }

func startProxyChrome(ctx context.Context, binary string) (*proxyCDP, func(), error) {
	profile, err := os.MkdirTemp("", "bright-md-chrome-")
	if err != nil {
		return nil, nil, ErrHeadlessUnavailable
	}
	toChrome, write, err := os.Pipe()
	if err != nil {
		_ = os.RemoveAll(profile)
		return nil, nil, ErrHeadlessUnavailable
	}
	read, fromChrome, err := os.Pipe()
	if err != nil {
		_ = toChrome.Close()
		_ = write.Close()
		_ = os.RemoveAll(profile)
		return nil, nil, ErrHeadlessUnavailable
	}
	// Chromium exchanges NUL-terminated CDP JSON over inherited FDs 3 and 4.
	cmd := exec.CommandContext(ctx, binary, "--headless=new", "--remote-debugging-pipe", "--user-data-dir="+profile,
		"--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--disable-extensions", "about:blank")
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	err = cmd.Start()
	_ = toChrome.Close()
	_ = fromChrome.Close()
	if err != nil {
		_ = read.Close()
		_ = write.Close()
		_ = os.RemoveAll(profile)
		return nil, nil, ErrHeadlessUnavailable
	}
	incoming := make(chan proxyCDPMessage, 32)
	stop := make(chan struct{})
	go readProxyCDP(read, incoming, stop)
	closeChrome := func() {
		close(stop)
		_ = write.Close()
		_ = read.Close()
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			_ = cmd.Process.Kill()
			<-done
		}
		_ = os.RemoveAll(profile)
	}
	return &proxyCDP{ctx: ctx, write: write, incoming: incoming}, closeChrome, nil
}

func readProxyCDP(read io.Reader, incoming chan<- proxyCDPMessage, stop <-chan struct{}) {
	defer close(incoming)
	scanner := bufio.NewScanner(read)
	scanner.Buffer(make([]byte, 64<<10), 2*proxyMaxBody)
	scanner.Split(func(data []byte, eof bool) (int, []byte, error) {
		for i, b := range data {
			if b == 0 {
				return i + 1, data[:i], nil
			}
		}
		if eof && len(data) > 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	})
	for scanner.Scan() {
		var message proxyCDPMessage
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			return
		}
		select {
		case incoming <- message:
		case <-stop:
			return
		}
	}
}

func (cdp *proxyCDP) send(session, method string, args proxyCDPArgs) (int, error) {
	cdp.nextID++
	var params json.RawMessage
	if args != nil {
		var err error
		params, err = json.Marshal(args)
		if err != nil {
			return 0, err
		}
	}
	message, err := json.Marshal(proxyCDPMessage{ID: cdp.nextID, Session: session, Method: method, Params: params})
	if err != nil {
		return 0, err
	}
	_, err = cdp.write.Write(append(message, 0))
	return cdp.nextID, err
}

func (cdp *proxyCDP) call(session, method string, args proxyCDPArgs, result any) error {
	id, err := cdp.send(session, method, args)
	if err != nil {
		return err
	}
	for {
		select {
		case <-cdp.ctx.Done():
			return cdp.ctx.Err()
		case message, ok := <-cdp.incoming:
			if !ok {
				return io.ErrUnexpectedEOF
			}
			if message.ID == id {
				if len(message.Error) > 0 {
					return errors.New("Chrome rejected " + method)
				}
				if result != nil {
					return json.Unmarshal(message.Result, result)
				}
				return nil
			}
			if err := cdp.event(message); err != nil {
				return err
			}
		}
	}
}

func (cdp *proxyCDP) browserEventCommand(session, method string, args proxyCDPArgs) error {
	_, err := cdp.send(session, method, args)
	return err
}

var proxyCDPAutoAttach = proxyCDPArgs{"autoAttach": true, "flatten": true, "waitForDebuggerOnStart": true}

func (cdp *proxyCDP) navigate(target string, opts HeadlessOptions) error {
	var page struct{ TargetID string }
	if err := cdp.call("", "Target.createTarget", proxyCDPArgs{"url": "about:blank"}, &page); err != nil {
		return ErrHeadlessUnavailable
	}
	var attached struct{ SessionID string }
	if err := cdp.call("", "Target.attachToTarget", proxyCDPArgs{"targetId": page.TargetID, "flatten": true}, &attached); err != nil {
		return err
	}
	cdp.session = attached.SessionID
	for _, command := range []struct {
		method string
		params proxyCDPArgs
	}{
		{"Page.enable", nil},
		{"Page.setLifecycleEventsEnabled", proxyCDPArgs{"enabled": true}},
		{"Network.enable", nil},
		{"Network.setBypassServiceWorker", proxyCDPArgs{"bypass": true}},
		{"Fetch.enable", proxyCDPArgs{"handleAuthRequests": true}},
		{"Target.setAutoAttach", proxyCDPAutoAttach},
		{"Emulation.setDeviceMetricsOverride", proxyCDPArgs{"width": opts.Width, "height": opts.Height, "deviceScaleFactor": opts.DeviceScaleFactor, "mobile": false}},
	} {
		if err := cdp.call(cdp.session, command.method, command.params, nil); err != nil {
			return err
		}
	}
	var tree struct {
		FrameTree struct{ Frame struct{ ID string } }
	}
	if err := cdp.call(cdp.session, "Page.getFrameTree", nil, &tree); err != nil {
		return err
	}
	cdp.frame = tree.FrameTree.Frame.ID
	cdp.loads = make(map[string]proxyPageLoad)
	var navigation struct{ FrameID, LoaderID, ErrorText string }
	err := cdp.call(cdp.session, "Page.navigate", proxyCDPArgs{"url": target}, &navigation)
	if cdp.auth != nil {
		return cdp.auth
	}
	if err != nil {
		return err
	}
	if navigation.ErrorText != "" {
		return errors.New("Chrome could not navigate to the upstream page")
	}
	cdp.frame, cdp.loader = navigation.FrameID, navigation.LoaderID
	return cdp.waitForPage()
}

func (cdp *proxyCDP) waitForPage() error {
	var fallback <-chan time.Time
	for {
		if cdp.auth != nil {
			return cdp.auth
		}
		load := cdp.loads[cdp.loader]
		if load.loaded && load.idle {
			return nil
		}
		if load.loaded && fallback == nil {
			timer := time.NewTimer(4 * time.Second)
			defer timer.Stop()
			fallback = timer.C
		}
		select {
		case <-fallback:
			return nil
		case <-cdp.ctx.Done():
			return cdp.ctx.Err()
		case event, ok := <-cdp.incoming:
			if !ok {
				return io.ErrUnexpectedEOF
			}
			if err := cdp.event(event); err != nil {
				return err
			}
		}
	}
}

func (cdp *proxyCDP) event(event proxyCDPMessage) error {
	switch event.Method {
	case "Fetch.requestPaused":
		return cdp.continueRequest(event)
	case "Fetch.authRequired":
		var auth struct {
			RequestID    string
			FrameID      string
			ResourceType string
			Request      struct{ URL string }
		}
		if err := json.Unmarshal(event.Params, &auth); err != nil {
			return err
		}
		if event.Session == cdp.session && auth.ResourceType == "Document" && (cdp.frame == "" || auth.FrameID == cdp.frame) {
			if target, err := parseProxyTarget(auth.Request.URL); err == nil {
				cdp.auth = &proxyChromeAuthError{target}
			}
		}
		return cdp.browserEventCommand(event.Session, "Fetch.continueWithAuth",
			proxyCDPArgs{"requestId": auth.RequestID, "authChallengeResponse": proxyCDPArgs{"response": "CancelAuth"}})
	case "Target.attachedToTarget":
		var child struct {
			SessionID          string
			WaitingForDebugger bool
		}
		if err := json.Unmarshal(event.Params, &child); err != nil || !child.WaitingForDebugger {
			return err
		}
		for _, command := range []struct {
			method string
			params proxyCDPArgs
		}{
			{"Fetch.enable", proxyCDPArgs{"handleAuthRequests": true}},
			{"Target.setAutoAttach", proxyCDPAutoAttach},
			{"Runtime.runIfWaitingForDebugger", nil},
		} {
			if err := cdp.browserEventCommand(child.SessionID, command.method, command.params); err != nil {
				return err
			}
		}
	case "Page.lifecycleEvent":
		var life struct{ FrameID, LoaderID, Name string }
		if err := json.Unmarshal(event.Params, &life); err != nil {
			return err
		}
		if event.Session == cdp.session && cdp.loads != nil && life.FrameID == cdp.frame {
			load := cdp.loads[life.LoaderID]
			load.loaded = load.loaded || life.Name == "load"
			load.idle = load.idle || life.Name == "networkIdle"
			cdp.loads[life.LoaderID] = load
		}
	case "Network.responseReceived":
		var received struct {
			Type     string
			FrameID  string
			Response struct {
				URL      string
				MimeType string
				Status   int
			}
		}
		if err := json.Unmarshal(event.Params, &received); err != nil {
			return err
		}
		if event.Session == cdp.session && received.Type == "Document" && (cdp.frame == "" || received.FrameID == cdp.frame) {
			if target, err := parseProxyTarget(received.Response.URL); err == nil {
				cdp.final = target.String()
				if received.Response.Status == http.StatusUnauthorized && isHTMLContentType(received.Response.MimeType) {
					cdp.auth = &proxyChromeAuthError{target}
				}
			}
		}
	}
	return nil
}

func (cdp *proxyCDP) continueRequest(event proxyCDPMessage) error {
	var paused struct {
		RequestID string
		Request   struct {
			URL     string
			Headers map[string]string
		}
	}
	if err := json.Unmarshal(event.Params, &paused); err != nil {
		return err
	}
	params := proxyCDPArgs{"requestId": paused.RequestID}
	target, err := url.Parse(paused.Request.URL)
	if err == nil && cdp.blocked != nil && cdp.blocked(target) {
		params["errorReason"] = "BlockedByClient"
		return cdp.browserEventCommand(event.Session, "Fetch.failRequest", params)
	}
	if err == nil && checkProxyURL(target) == nil {
		if rules := proxyHeadersForHost(cdp.rules, target.Hostname()); len(rules) > 0 {
			type header struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			}
			merged := make([]header, 0, len(paused.Request.Headers)+len(rules))
			for name, value := range paused.Request.Headers {
				if _, replaced := rules[http.CanonicalHeaderKey(name)]; !replaced {
					merged = append(merged, header{name, value})
				}
			}
			for name, values := range rules {
				for _, value := range values {
					merged = append(merged, header{name, value})
				}
			}
			slices.SortFunc(merged, func(a, b header) int { return strings.Compare(a.Name, b.Name) })
			params["headers"] = merged
		}
	}
	return cdp.browserEventCommand(event.Session, "Fetch.continueRequest", params)
}

func (cdp *proxyCDP) evaluate(script string, dest any) error {
	var evaluation struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails json.RawMessage
	}
	if err := cdp.call(cdp.session, "Runtime.evaluate", proxyCDPArgs{"expression": script, "returnByValue": true, "awaitPromise": true}, &evaluation); err != nil {
		return err
	}
	if len(evaluation.ExceptionDetails) != 0 {
		return errors.New("Chrome could not evaluate the snapshot script")
	}
	return json.Unmarshal(evaluation.Result.Value, dest)
}

func (cdp *proxyCDP) screenshot(opts HeadlessOptions) ([]byte, error) {
	var metrics struct {
		CSSContentSize struct{ Width, Height float64 }
	}
	if err := cdp.call(cdp.session, "Page.getLayoutMetrics", nil, &metrics); err != nil {
		return nil, err
	}
	width, height := math.Ceil(metrics.CSSContentSize.Width), math.Ceil(metrics.CSSContentSize.Height)
	if width < 1 || height < 1 || width*height*opts.DeviceScaleFactor*opts.DeviceScaleFactor > 40_000_000 {
		return nil, errors.New("Chrome screenshot exceeds the pixel limit")
	}
	var screenshot struct{ Data string }
	err := cdp.call(cdp.session, "Page.captureScreenshot", proxyCDPArgs{
		"format": "png", "captureBeyondViewport": true,
		"clip": proxyCDPArgs{"x": 0, "y": 0, "width": width, "height": height, "scale": 1},
	}, &screenshot)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(screenshot.Data)
}

const proxyDOMSnapshotJS = `(async () => {
  if (document.fonts) await Promise.race([document.fonts.ready, new Promise(resolve => setTimeout(resolve, 1000))]);
  const root = document.documentElement.cloneNode(true);
  const cssText = sheet => {
    try { return Array.from(sheet.cssRules, rule => rule.cssText).join('\n').replace(/<\/style/gi, '\\3c /style'); }
    catch (_) { return ''; }
  };
  const styles = root.querySelectorAll('style');
  document.querySelectorAll('style').forEach((style, i) => {
    if (style.sheet) styles[i].textContent = cssText(style.sheet) || style.textContent;
  });
  for (const sheet of document.adoptedStyleSheets || []) {
    const style = document.createElement('style');
    style.textContent = cssText(sheet);
    root.querySelector('head')?.append(style);
  }
  return '<!doctype html>' + root.outerHTML;
})()`

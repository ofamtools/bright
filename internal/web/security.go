package web

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Setting IDs controlling local Web UI security policy (backed by builtin_records/hardening.json).
const (
	SettingWebAllowAnyLocalFile = "web.allow_any_local_file"
	SettingWebAllowExecActions  = "web.allow_exec_actions"
	SettingWebMaxBodyBytes      = "web.max_body_bytes"
)

const (
	defaultMaxBodyBytes int64 = 1 << 20
	authCookieName            = "mab_web_token"
	authHeaderName            = "X-Mab-Token"
	tokenFileName             = "web-auth.token"
)

var execActions = map[string]bool{
	"shell.output": true, "shell.run": true,
	"command.run": true, "cli_action.run": true,
	"extension.run": true, "verb.run": true, "verb.create": true,
	"pipeline.run": true, "schedule.create": true,
	"file.write": true, "file.replace": true, "file.set_value": true, "file.add_texts": true, "file.edit": true,
	"pane.spawn": true, "pane.spawn_shell": true, "pane.spawn_editor": true, "pane.run_shell": true,
	"pane.send": true, "pane.send_prompt": true, "pane.broadcast": true, "pane.restart": true,
	"pane.resume_new": true, "pane.interrupt": true,
	"turn.reply": true, "turn.compare_agent": true,
	"prompt.send": true, "prompt.send_many": true, "prompt.send_running": true, "prompt.fill_and_send": true,
	"message.send":        true,
	"task.dispatch_agent": true, "task.send_prompt": true, "task.run_pipeline": true,
	"task.split_subtasks": true, "task.create_worktree": true,
	"checklist.dispatch_agent": true,
	"lane.start_agent":         true, "lane.ask_progress": true,
	"question.ask_back":    true,
	"document.open_editor": true, "document.ask_agent": true,
	"page.export_markdown": true, "page.comment_and_send": true, "page.ask_update": true,
	"branch.push": true, "branch.merge_set": true, "branch.bring_in": true,
	"system.stop": true, "system.free": true, "system.trim": true,
}

var execActionPrefixes = []string{"shell.", "command.", "worktree.", "release.", "queue."}

func isWebSecuritySettingMutation(action string, args map[string]any) bool {
	a := strings.TrimSpace(action)
	if a != "record.set" && a != "record.create" && a != "record.delete" && a != "record.patch" && a != "setting.set" {
		return false
	}
	kind, _ := args["kind"].(string)
	id, _ := args["id"].(string)
	if a == "setting.set" {
		kind = "setting"
	}
	return strings.TrimSpace(kind) == "setting" && strings.HasPrefix(strings.TrimSpace(id), "web.")
}

// AuthTokenPath returns the 0600 token file path beside a file-backed DB or socket, or "".
func AuthTokenPath(dbOrSockPath string) string {
	p := strings.TrimSpace(dbOrSockPath)
	if p == "" || p == ":memory:" || strings.HasPrefix(p, "file:") {
		return ""
	}
	return filepath.Join(filepath.Dir(p), tokenFileName)
}

// ReadAuthToken reads the per-boot local Web API auth token from beside dbOrSockPath.
func ReadAuthToken(dbOrSockPath string) string {
	if p := AuthTokenPath(dbOrSockPath); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			return strings.TrimSpace(string(raw))
		}
	}
	return ""
}

// WithAuthToken appends the local auth token as ?token=... for browser handoff.
func WithAuthToken(targetURL, token string) string {
	token = strings.TrimSpace(token)
	u, err := url.Parse(targetURL)
	if targetURL == "" || token == "" || err != nil {
		return targetURL
	}
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()
	return u.String()
}

func generateAuthToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate web auth token: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func writeTokenFile(path, token string) error {
	if path == "" || token == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp-%d", path, os.Getpid())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(token + "\n")
	if err := cmp.Or(werr, f.Chmod(0o600), f.Close()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func removeTokenFileIfMatch(path, token string) {
	if path == "" || token == "" {
		return
	}
	if raw, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(raw)) == token {
		_ = os.Remove(path)
	}
}

// SetTokenPath overrides where Start writes the 0600 auth token file.
func (s *Server) SetTokenPath(path string) {
	s.mu.Lock()
	s.tokenPath = strings.TrimSpace(path)
	s.mu.Unlock()
}

// AuthToken returns the active per-boot authentication token for this server.
func (s *Server) AuthToken() string {
	s.mu.RLock()
	tok := s.token
	s.mu.RUnlock()
	return tok
}

func (s *Server) validToken(got string) bool {
	want := s.AuthToken()
	return want != "" && got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (s *Server) settingBool(ctx context.Context, id string, fallback bool) bool {
	if s.store != nil {
		if rec, err := s.store.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil && rec.Props["value"] != nil {
			return rec.BoolProp("value")
		}
	}
	return fallback
}

func (s *Server) maxBodyBytes(ctx context.Context) int64 {
	if s.store != nil {
		if rec, err := s.store.Get(ctx, domain.Ref{Kind: "setting", ID: SettingWebMaxBodyBytes}); err == nil && rec.Props["value"] != nil {
			if n := int64(rec.IntProp("value")); n > 0 {
				return n
			}
		}
	}
	return defaultMaxBodyBytes
}

func (s *Server) allowExecActions(ctx context.Context) bool {
	return s.settingBool(ctx, SettingWebAllowExecActions, false)
}

func isExecAction(action string) bool {
	a := strings.TrimSpace(action)
	if execActions[a] {
		return true
	}
	for _, p := range execActionPrefixes {
		if strings.HasPrefix(a, p) {
			return true
		}
	}
	return false
}

func (s *Server) listenHostPort() (host, port string) {
	s.mu.RLock()
	ln, addr := s.listener, s.wantAddr
	s.mu.RUnlock()
	if ln != nil {
		addr = ln.Addr().String()
	}
	return hostWithoutPort(addr)
}

func (s *Server) isLoopbackBound() bool {
	host, _ := s.listenHostPort()
	return host == "" || isLoopbackHost(host)
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	ip := net.ParseIP(h)
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || (ip != nil && ip.IsLoopback())
}

func hostWithoutPort(hostport string) (host, port string) {
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return h, p
	}
	return strings.Trim(hostport, "[]"), ""
}

func (s *Server) checkHostAndOrigin(r *http.Request) error {
	loopback := s.isLoopbackBound()
	if loopback {
		if h, _ := hostWithoutPort(r.Host); !isLoopbackHost(h) {
			return fmt.Errorf("rejected non-loopback Host header %q", r.Host)
		}
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("rejected invalid Origin %q", origin)
	}
	if !loopback {
		if !strings.EqualFold(u.Host, r.Host) {
			return fmt.Errorf("rejected cross-origin Origin %q", origin)
		}
		return nil
	}
	if !isLoopbackHost(u.Hostname()) {
		return fmt.Errorf("rejected non-loopback Origin %q", origin)
	}
	_, listenPort := s.listenHostPort()
	if listenPort == "" || listenPort == "0" {
		_, listenPort = hostWithoutPort(r.Host)
	}
	if listenPort != "" && u.Port() != listenPort {
		return fmt.Errorf("rejected Origin %q with mismatched port", origin)
	}
	return nil
}

func extractRequestToken(r *http.Request) (tok string, fromQuery bool) {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		if v := strings.TrimSpace(auth[7:]); v != "" {
			return v, false
		}
	}
	if v := strings.TrimSpace(r.Header.Get(authHeaderName)); v != "" {
		return v, false
	}
	if c, err := r.Cookie(authCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return strings.TrimSpace(c.Value), false
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if v := strings.TrimSpace(r.URL.Query().Get("token")); v != "" {
			return v, true
		}
	}
	return "", false
}

func setAuthCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: authCookieName, Value: token, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func stripTokenQuery(u *url.URL) string {
	clone := *u
	q := clone.Query()
	q.Del("token")
	clone.RawQuery = q.Encode()
	return clone.RequestURI()
}

func hasJSONContentType(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(r.Header.Get("Content-Type")))
	return err == nil && strings.EqualFold(mt, "application/json")
}

func isMDPath(path string) bool {
	return path == "/md" || strings.HasPrefix(path, "/md/") || path == "/files" || strings.HasPrefix(path, "/files/")
}

func isMutatingMethod(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch || m == http.MethodDelete
}

func (s *Server) withSecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.checkHostAndOrigin(r); err != nil {
			writeErr(w, http.StatusForbidden, err)
			return
		}
		path := r.URL.Path
		if path == "/api/events" {
			next.ServeHTTP(w, r)
			return
		}
		if path == "/api/auth/session" {
			s.handleAuthSession(w, r)
			return
		}
		if (path == "/" || strings.HasPrefix(path, "/page/")) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			if qtok := strings.TrimSpace(r.URL.Query().Get("token")); qtok != "" {
				if !s.validToken(qtok) {
					writeErr(w, http.StatusUnauthorized, errors.New("invalid authentication token"))
					return
				}
				setAuthCookie(w, qtok)
				http.Redirect(w, r, stripTokenQuery(r.URL), http.StatusSeeOther)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(path, "/api/") || isMDPath(path) {
			tok, fromQuery := extractRequestToken(r)
			if !s.validToken(tok) {
				writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
				return
			}
			if fromQuery {
				setAuthCookie(w, tok)
				if r.Header.Get("Sec-Fetch-Mode") == "navigate" {
					http.Redirect(w, r, stripTokenQuery(r.URL), http.StatusSeeOther)
					return
				}
			}
			if isMutatingMethod(r.Method) {
				if strings.HasPrefix(path, "/api/") && !hasJSONContentType(r) {
					writeErr(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes(r.Context()))
			}
			if isMDPath(path) {
				if code, err := s.checkMDPathScope(r); err != nil {
					writeErr(w, code, err)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	if !hasJSONContentType(r) {
		writeErr(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
		return
	}
	tok, _ := extractRequestToken(r)
	if !s.validToken(tok) {
		writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
		return
	}
	setAuthCookie(w, tok)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) checkMDPathScope(r *http.Request) (int, error) {
	if s.settingBool(r.Context(), SettingWebAllowAnyLocalFile, false) {
		return 0, nil
	}
	target, hasTarget, err := extractMDTargetPath(r)
	if err != nil {
		return decodeErrorStatus(err), err
	}
	if !hasTarget {
		return 0, nil
	}
	resolved := resolvePathForScope(target)
	for _, root := range s.allowedLocalRoots(r.Context()) {
		if pathWithinRoot(resolved, root) {
			return 0, nil
		}
	}
	return http.StatusForbidden, fmt.Errorf("path %q is outside registered project and data directories; enable setting %q to allow any local file", target, SettingWebAllowAnyLocalFile)
}

func extractMDTargetPath(r *http.Request) (string, bool, error) {
	p := r.URL.Path
	for _, prefix := range []string{"/md/files/", "/files/"} {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			return filepath.Clean("/" + rest), true, nil
		}
	}
	if p == "/md/files" || p == "/files" {
		return "/", true, nil
	}
	for _, key := range []string{"file", "path"} {
		if raw := strings.TrimSpace(r.URL.Query().Get(key)); raw != "" {
			return absOrRaw(raw), true, nil
		}
	}
	if isMutatingMethod(r.Method) && (p == "/md/api/mutate" || p == "/md/api/mermaid/flip") {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return "", false, err
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var body struct {
			File string `json:"file"`
		}
		if json.Unmarshal(raw, &body) == nil && strings.TrimSpace(body.File) != "" {
			return absOrRaw(strings.TrimSpace(body.File)), true, nil
		}
	}
	return "", false, nil
}

func absOrRaw(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func (s *Server) allowedLocalRoots(ctx context.Context) []string {
	var roots []string
	home, _ := os.UserHomeDir()
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		if strings.HasPrefix(dir, "~/") && home != "" {
			dir = filepath.Join(home, dir[2:])
		}
		if abs, err := filepath.Abs(dir); err == nil {
			roots = append(roots, resolvePathForScope(abs))
		}
	}
	if s.store == nil {
		return roots
	}
	if p := s.store.Path(); p != "" && p != ":memory:" && !strings.HasPrefix(p, "file:") {
		add(filepath.Dir(p))
	}
	for _, spec := range []struct {
		kind  string
		props []string
	}{
		{"project", []string{"cwd", "path"}}, {"dir", []string{"path"}},
		{"repo", []string{"path", "cwd"}}, {"worktree", []string{"path"}},
	} {
		recs, _ := s.store.List(ctx, domain.Query{Kind: spec.kind, Limit: 500})
		for _, rec := range recs {
			if !rec.BoolProp("archived") {
				for _, prop := range spec.props {
					add(rec.StringProp(prop))
				}
			}
		}
	}
	return roots
}

func resolvePathForScope(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	cur, tail := clean, []string(nil)
	for parent := filepath.Dir(cur); parent != cur; cur, parent = parent, filepath.Dir(parent) {
		tail = append(tail, filepath.Base(cur))
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
	}
	return clean
}

func pathWithinRoot(target, root string) bool {
	if target == "" || root == "" {
		return false
	}
	return target == root || strings.HasPrefix(target, strings.TrimRight(root, string(os.PathSeparator))+string(os.PathSeparator))
}

func decodeErrorStatus(err error) int {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ofamtools/o-mdweb/webauth"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

// Setting IDs controlling local Web UI security, LAN, TLS, upload, and share policy.
const (
	SettingWebAllowAnyLocalFile = "web.allow_any_local_file"
	SettingWebAllowExecActions  = "web.allow_exec_actions"
	SettingWebMaxBodyBytes      = "web.max_body_bytes"
	SettingWebListenLAN         = "web.listen_lan"
	SettingWebPassword          = "web.password"
	SettingWebUploadPassword    = "web.upload_password"
	SettingWebUploadMaxMB       = "web.upload_max_mb"
	SettingWebTLSEnabled        = "web.tls_enabled"
	SettingWebShareTTLMin       = "web.share_ttl_min"
	SettingWebPersistAuthToken  = "web.persist_auth_token"
)

const (
	defaultMaxBodyBytes int64 = 1 << 20
	authCookieName            = "mab_web_token"
	authHeaderName            = "X-Mab-Token"
)

var (
	mabuchiiTokenOpts = webauth.TokenExtractOptions{
		HeaderName: authHeaderName,
		CookieName: authCookieName,
	}
	mabuchiiLoginOpts = webauth.LoginPageOptions{
		Title:        "Mabu Web Login",
		Badge:        "M",
		CLITokenHint: "mabu web token --copy",
		TUITokenHint: ":web.copy_token",
	}
	defaultActionCatalog = sync.OnceValue(catalog.NewDefault)
	defaultActionPolicy  = sync.OnceValue(func() *webauth.ActionPolicy {
		return buildActionPolicy(defaultActionCatalog())
	})
)

func buildActionPolicy(cat *catalog.Catalog) *webauth.ActionPolicy {
	if cat == nil {
		cat = defaultActionCatalog()
	}
	return webauth.NewActionPolicy(webauth.ActionPolicyOptions{
		ProtectedSettingPrefix: "web.",
		ExecActions:            cat.ExecActionIDs(),
	})
}

func extractRequestToken(r *http.Request) (string, bool) {
	return webauth.ExtractRequestTokenWithOptions(r, mabuchiiTokenOpts)
}

// AuthTokenPath returns the 0600 token file path beside a file-backed DB or socket, or "".
func AuthTokenPath(dbOrSockPath string) string { return webauth.AuthTokenPath(dbOrSockPath) }

// ReadAuthToken reads the per-boot local Web API auth token from beside dbOrSockPath.
func ReadAuthToken(dbOrSockPath string) string { return webauth.ReadAuthToken(dbOrSockPath) }

// WithAuthToken appends the local auth token as ?token=... for browser handoff.
func WithAuthToken(targetURL, token string) string { return webauth.WithAuthToken(targetURL, token) }

// AuthenticateLocalURL retargets stale loopback Mabuchii web URLs to activeWebURL
// and appends ?token=<token> only when targeting the running local Mabuchii Web server.
func AuthenticateLocalURL(targetURL, activeWebURL, token string) string {
	return dispatch.AuthenticateLocalWebURL(targetURL, activeWebURL, token)
}

func isWebSecuritySettingMutation(action string, args map[string]any) bool {
	return defaultActionPolicy().IsProtectedSettingMutation(action, args)
}

func isExecAction(action string) bool {
	return isExecActionForCatalog(defaultActionCatalog(), defaultActionPolicy(), action)
}

func isExecActionForCatalog(cat *catalog.Catalog, policy *webauth.ActionPolicy, action string) bool {
	a := strings.TrimSpace(action)
	if a == "" {
		return false
	}
	if policy != nil && policy.IsExecAction(a) {
		return true
	}
	if cat == nil {
		cat = defaultActionCatalog()
	}
	spec, ok := cat.Get(a)
	if !ok {
		// Fail closed: unregistered actions (including live dynamic composed verbs)
		// require exec permission over HTTP.
		return true
	}
	return spec.IsExec()
}

func (s *Server) isWebSecuritySettingMutation(action string, args map[string]any) bool {
	if s != nil && s.actionPolicy != nil {
		return s.actionPolicy.IsProtectedSettingMutation(action, args)
	}
	return isWebSecuritySettingMutation(action, args)
}

func (s *Server) isExecAction(action string) bool {
	if s == nil {
		return isExecAction(action)
	}
	cat := s.catalog
	policy := s.actionPolicy
	if cat == nil {
		cat = defaultActionCatalog()
	}
	if policy == nil {
		policy = defaultActionPolicy()
	}
	return isExecActionForCatalog(cat, policy, action)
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

func (s *Server) validToken(got string) bool { return webauth.ConstantTimeEqual(got, s.AuthToken()) }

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

func (s *Server) listenHostPort() (host, port string) {
	s.mu.RLock()
	ln, addr := s.listener, s.wantAddr
	s.mu.RUnlock()
	if ln != nil {
		addr = ln.Addr().String()
	}
	return webauth.HostWithoutPort(addr)
}

func (s *Server) isLoopbackBound() bool {
	host, _ := s.listenHostPort()
	return host != "" && webauth.IsLoopbackHost(host)
}

func (s *Server) isActiveShareHost(hostport string) bool {
	return s.share != nil && s.share.MatchesHost(hostport)
}

func (s *Server) checkHostAndOrigin(r *http.Request) error {
	shareHost := s.isActiveShareHost(r.Host)
	loopback := s.isLoopbackBound()
	if loopback && !shareHost {
		if h, _ := webauth.HostWithoutPort(r.Host); !webauth.IsLoopbackHost(h) {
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
	if !loopback || shareHost {
		if !strings.EqualFold(u.Host, r.Host) {
			return fmt.Errorf("rejected cross-origin Origin %q", origin)
		}
		return nil
	}
	if !webauth.IsLoopbackHost(u.Hostname()) {
		return fmt.Errorf("rejected non-loopback Origin %q", origin)
	}
	_, listenPort := s.listenHostPort()
	if listenPort == "" || listenPort == "0" {
		_, listenPort = webauth.HostWithoutPort(r.Host)
	}
	if listenPort != "" && u.Port() != listenPort {
		return fmt.Errorf("rejected Origin %q with mismatched port", origin)
	}
	return nil
}

func (s *Server) setAuthCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: authCookieName, Value: token, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.TLSEnabled(),
	})
}

func (s *Server) withSecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.checkHostAndOrigin(r); err != nil {
			writeErr(w, http.StatusForbidden, err)
			return
		}
		path := r.URL.Path
		if path == "/api/events" || webauth.IsUploadRoute(path) {
			next.ServeHTTP(w, r)
			return
		}
		if path == "/api/auth/session" {
			s.handleAuthSession(w, r)
			return
		}
		if path == "/login" {
			s.handleLogin(w, r)
			return
		}
		if (path == "/" || strings.HasPrefix(path, "/page/")) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			if qtok := strings.TrimSpace(r.URL.Query().Get("token")); qtok != "" {
				if !s.validToken(qtok) {
					if webauth.WantsHTML(r) {
						s.serveLoginPage(w, r, http.StatusUnauthorized, webauth.StripTokenQuery(r.URL), "Invalid authentication token")
						return
					}
					writeErr(w, http.StatusUnauthorized, errors.New("invalid authentication token"))
					return
				}
				s.setAuthCookie(w, qtok)
				http.Redirect(w, r, webauth.StripTokenQuery(r.URL), http.StatusSeeOther)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(path, "/api/") || webauth.IsMDPath(path) {
			tok, fromQuery := extractRequestToken(r)
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				if qtok := strings.TrimSpace(r.URL.Query().Get("token")); qtok != "" {
					if s.validToken(qtok) {
						// A valid ?token= handoff must always supersede a stale session cookie
						// and strip ?token= from browser navigation URLs.
						tok, fromQuery = qtok, true
					} else if !s.validToken(tok) {
						if webauth.IsMDPath(path) && webauth.WantsHTML(r) {
							s.serveLoginPage(w, r, http.StatusUnauthorized, webauth.StripTokenQuery(r.URL), "Invalid authentication token")
							return
						}
						writeErr(w, http.StatusUnauthorized, errors.New("invalid authentication token"))
						return
					}
				}
			}
			if !s.validToken(tok) {
				if webauth.IsMDPath(path) && webauth.WantsHTML(r) {
					s.serveLoginPage(w, r, http.StatusUnauthorized, webauth.StripTokenQuery(r.URL), "")
					return
				}
				writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
				return
			}
			if fromQuery {
				s.setAuthCookie(w, tok)
				if r.Header.Get("Sec-Fetch-Mode") == "navigate" || webauth.WantsHTML(r) {
					http.Redirect(w, r, webauth.StripTokenQuery(r.URL), http.StatusSeeOther)
					return
				}
			}
			if webauth.IsMutatingMethod(r.Method) {
				if strings.HasPrefix(path, "/api/") && !webauth.HasJSONContentType(r) {
					writeErr(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes(r.Context()))
			}
			if webauth.IsMDPath(path) {
				if code, err := s.checkMDPathScope(r); err != nil {
					writeErr(w, code, err)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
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
	resolved := webauth.ResolvePathForScope(target)
	for _, root := range s.allowedLocalRoots(r.Context()) {
		if webauth.PathWithinRoot(resolved, root) {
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
	if webauth.IsMutatingMethod(r.Method) && (p == "/md/api/mutate" || p == "/md/api/mermaid/flip") {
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
	expand := func(raw string) (string, bool) {
		p := strings.TrimSpace(raw)
		if p == "" || strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			return "", false
		}
		if strings.HasPrefix(p, "~/") && home != "" {
			p = filepath.Join(home, p[2:])
		}
		abs, err := filepath.Abs(p)
		return abs, err == nil
	}
	if s.store == nil {
		return roots
	}
	if p := s.store.Path(); p != "" && p != ":memory:" && !strings.HasPrefix(p, "file:") {
		if abs, ok := expand(filepath.Dir(p)); ok {
			roots = append(roots, webauth.ResolvePathForScope(abs))
		}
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
					if abs, ok := expand(rec.StringProp(prop)); ok {
						roots = append(roots, webauth.ResolvePathForScope(abs))
					}
				}
			}
		}
	}
	for _, kind := range []string{"document", "attachment"} {
		recs, _ := s.store.List(ctx, domain.Query{Kind: kind, Limit: 500})
		for _, rec := range recs {
			if rec.BoolProp("archived") {
				continue
			}
			if abs, ok := expand(rec.StringProp("path")); ok {
				if fi, serr := os.Stat(abs); serr == nil && fi.IsDir() {
					roots = append(roots, webauth.ResolvePathForScope(abs))
				} else {
					roots = append(roots, webauth.ResolvePathForScope(filepath.Dir(abs)))
				}
			}
		}
	}
	return roots
}

func decodeErrorStatus(err error) int {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

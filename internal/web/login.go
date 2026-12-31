package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/ofamtools/o-mdweb/webauth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/web/webupload"
)

func (s *Server) settingString(ctx context.Context, id string) string {
	if s.store != nil {
		if rec, err := s.store.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil {
			return strings.TrimSpace(rec.StringProp("value"))
		}
	}
	return ""
}

func (s *Server) settingInt(ctx context.Context, id string, fallback int) int {
	if s.store != nil {
		if rec, err := s.store.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil && rec.Props["value"] != nil {
			if n := rec.IntProp("value"); n > 0 {
				return n
			}
		}
	}
	return fallback
}

func (s *Server) validWebCredential(ctx context.Context, token, password string) bool {
	if s.validToken(token) || s.validToken(password) {
		return true
	}
	wantPW := s.settingString(ctx, SettingWebPassword)
	return webauth.ConstantTimeEqual(password, wantPW) || webauth.ConstantTimeEqual(token, wantPW)
}

func (s *Server) validUploadPassword(ctx context.Context, pw string) bool {
	pw = strings.TrimSpace(pw)
	if pw == "" {
		return false
	}
	if s.share != nil && s.share.MatchesPassword(pw) {
		return true
	}
	if upw := s.settingString(ctx, SettingWebUploadPassword); upw != "" {
		return webauth.ConstantTimeEqual(pw, upw)
	}
	return webauth.ConstantTimeEqual(pw, s.settingString(ctx, SettingWebPassword))
}

func (s *Server) hasUploadPasswordMode(ctx context.Context) bool {
	if s.share != nil && s.share.Status().Active {
		return true
	}
	return s.settingString(ctx, SettingWebUploadPassword) != "" || s.settingString(ctx, SettingWebPassword) != ""
}

func (s *Server) newUploadHandler() *webupload.Handler {
	return webupload.New(webupload.Deps{
		Store:            s.store,
		AuthToken:        s.AuthToken,
		TLSEnabled:       s.TLSEnabled,
		MaxBodyBytes:     s.maxBodyBytes,
		MaxUploadMB:      func(ctx context.Context) int { return s.settingInt(ctx, SettingWebUploadMaxMB, 100) },
		AttachmentsDir:   func() string { s.mu.RLock(); defer s.mu.RUnlock(); return s.attachmentsDir },
		AllowedRoots:     s.allowedLocalRoots,
		ValidToken:       s.validToken,
		ExtractToken:     extractRequestToken,
		ValidUploadPass:  s.validUploadPassword,
		HasUploadPass:    s.hasUploadPasswordMode,
		HasWebPass:       func(ctx context.Context) bool { return s.settingString(ctx, SettingWebPassword) != "" },
		LoginPageOptions: mabuchiiLoginOpts,
	})
}

// SetAttachmentsDir overrides where POST /api/upload saves uploaded files.
func (s *Server) SetAttachmentsDir(dir string) {
	s.mu.Lock()
	s.attachmentsDir = strings.TrimSpace(dir)
	s.mu.Unlock()
}

func (s *Server) serveLoginPage(w http.ResponseWriter, r *http.Request, status int, nextPath, errMsg string) {
	webauth.ServeLoginPage(w, status, nextPath, errMsg, s.settingString(r.Context(), SettingWebPassword) != "", mabuchiiLoginOpts)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	nextPath := webauth.SafeNextPath(r.URL.Query().Get("next"))
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if tok, _ := extractRequestToken(r); s.validToken(tok) {
			http.Redirect(w, r, nextPath, http.StatusSeeOther)
			return
		}
		s.serveLoginPage(w, r, http.StatusOK, nextPath, "")
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("GET or POST required"))
		return
	}
	_ = r.ParseForm()
	if n := r.FormValue("next"); n != "" {
		nextPath = webauth.SafeNextPath(n)
	}
	cred := strings.TrimSpace(r.FormValue("credential"))
	if cred == "" {
		cred = strings.TrimSpace(r.FormValue("password"))
	}
	if !s.validWebCredential(r.Context(), cred, cred) {
		s.serveLoginPage(w, r, http.StatusUnauthorized, nextPath, "Invalid token or password")
		return
	}
	s.setAuthCookie(w, s.AuthToken())
	http.Redirect(w, r, nextPath, http.StatusSeeOther)
}

func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	if !webauth.HasJSONContentType(r) {
		writeErr(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes(r.Context()))
	var body struct {
		Token      string `json:"token"`
		Password   string `json:"password"`
		Credential string `json:"credential"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	hdrTok, _ := extractRequestToken(r)
	tok := strings.TrimSpace(body.Token)
	if tok == "" {
		tok = hdrTok
	}
	pw := strings.TrimSpace(body.Password)
	if pw == "" {
		pw = strings.TrimSpace(body.Credential)
	}
	if !s.validWebCredential(r.Context(), tok, pw) {
		writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
		return
	}
	s.setAuthCookie(w, s.AuthToken())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

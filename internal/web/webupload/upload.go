package webupload

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ofamtools/o-mdweb/webauth"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

//go:embed upload.html
var uploadHTML string

var uploadTmpl = template.Must(template.New("upload").Parse(uploadHTML))

const (
	uploadCookieName   = "mab_upload_auth"
	uploadHeaderName   = "X-Upload-Password"
	defaultUploadMaxMB = 100
)

// Deps supplies store and security hooks from the owning web.Server.
type Deps struct {
	Store            *store.Store
	AuthToken        func() string
	TLSEnabled       func() bool
	MaxBodyBytes     func(context.Context) int64
	MaxUploadMB      func(context.Context) int
	AttachmentsDir   func() string
	AllowedRoots     func(context.Context) []string
	ValidToken       func(string) bool
	ExtractToken     func(*http.Request) (string, bool)
	ValidUploadPass  func(context.Context, string) bool
	HasUploadPass    func(context.Context) bool
	HasWebPass       func(context.Context) bool
	LoginPageOptions webauth.LoginPageOptions
}

// Handler serves /upload and /api/upload* for password/session-protected
// bidirectional file upload and download. Strictly encapsulated: zero exported fields.
type Handler struct {
	deps Deps
}

// New creates a new bidirectional upload/download shelf handler.
func New(deps Deps) *Handler { return &Handler{deps: deps} }

func (h *Handler) maxMB(ctx context.Context) int {
	if h.deps.MaxUploadMB != nil {
		if n := h.deps.MaxUploadMB(ctx); n > 0 {
			return n
		}
	}
	return defaultUploadMaxMB
}

func (h *Handler) uploadCookieValue() string {
	tok := ""
	if h.deps.AuthToken != nil {
		tok = h.deps.AuthToken()
	}
	mac := hmac.New(sha256.New, []byte(tok))
	mac.Write([]byte("mab-upload-session"))
	return hex.EncodeToString(mac.Sum(nil))
}

func (h *Handler) isAuthorized(r *http.Request, formPassword string) bool {
	if h.deps.ExtractToken != nil && h.deps.ValidToken != nil {
		if tok, _ := h.deps.ExtractToken(r); h.deps.ValidToken(tok) {
			return true
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if qtok := strings.TrimSpace(r.URL.Query().Get("token")); h.deps.ValidToken(qtok) {
				return true
			}
		}
	}
	if c, err := r.Cookie(uploadCookieName); err == nil && webauth.ConstantTimeEqual(strings.TrimSpace(c.Value), h.uploadCookieValue()) {
		return true
	}
	if h.deps.ValidUploadPass != nil {
		for _, cand := range []string{r.Header.Get(uploadHeaderName), r.Header.Get("X-Mab-Password"), formPassword, r.URL.Query().Get("password")} {
			if h.deps.ValidUploadPass(r.Context(), cand) {
				return true
			}
		}
	}
	return false
}

func (h *Handler) attachmentsFolder() (string, error) {
	if h.deps.AttachmentsDir != nil {
		if override := strings.TrimSpace(h.deps.AttachmentsDir()); override != "" {
			return override, nil
		}
	}
	if h.deps.Store != nil {
		if p := strings.TrimSpace(h.deps.Store.Path()); p != "" && p != ":memory:" && !strings.HasPrefix(p, "file:") {
			return filepath.Join(filepath.Dir(p), "attachments"), nil
		}
	}
	return dispatch.AttachmentDir()
}

// ServePage renders GET /upload (or the Mabu Web Login page when unauthenticated without upload password mode).
func (h *Handler) ServePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("GET required"))
		return
	}
	unlocked := h.isAuthorized(r, "")
	hasPassMode := h.deps.HasUploadPass != nil && h.deps.HasUploadPass(r.Context())
	if !unlocked && !hasPassMode {
		if webauth.WantsHTML(r) {
			hasWebPW := h.deps.HasWebPass != nil && h.deps.HasWebPass(r.Context())
			webauth.ServeLoginPage(w, http.StatusUnauthorized, r.URL.RequestURI(), "", hasWebPW, h.deps.LoginPageOptions)
			return
		}
		writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = uploadTmpl.Execute(w, struct {
		Unlocked bool
		MaxMB    int
	}{Unlocked: unlocked, MaxMB: h.maxMB(r.Context())})
}

// ServeAuth handles POST /api/upload/auth to unlock upload/download cookies with a transfer password.
func (h *Handler) ServeAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "application/json") {
		writeErr(w, http.StatusUnsupportedMediaType, errors.New("Content-Type must be application/json"))
		return
	}
	if h.deps.MaxBodyBytes != nil {
		r.Body = http.MaxBytesReader(w, r.Body, h.deps.MaxBodyBytes(r.Context()))
	}
	var body struct {
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	okPass := h.deps.ValidUploadPass != nil && h.deps.ValidUploadPass(r.Context(), body.Password)
	okTok := h.deps.ValidToken != nil && h.deps.ValidToken(body.Password)
	if !okPass && !okTok {
		writeErr(w, http.StatusUnauthorized, errors.New("invalid upload password"))
		return
	}
	secure := h.deps.TLSEnabled != nil && h.deps.TLSEnabled()
	http.SetCookie(w, &http.Cookie{
		Name: uploadCookieName, Value: h.uploadCookieValue(), Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ServeUpload handles POST /api/upload (multipart/form-data file drop).
func (h *Handler) ServeUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	maxBytes := int64(h.maxMB(r.Context())) << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(1<<20))
	if err := r.ParseMultipartForm(min(maxBytes, 32<<20)); err != nil {
		writeErr(w, errStatus(err), fmt.Errorf("parse upload: %w", err))
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	if !h.isAuthorized(r, r.FormValue("password")) {
		writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("multipart field 'file' is required"))
		return
	}
	defer file.Close()

	dir, err := h.attachmentsFolder()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	saved, err := webauth.SaveUploadedFile(dir, hdr.Filename, file, maxBytes)
	if err != nil {
		writeErr(w, errStatus(err), err)
		return
	}
	rec, err := h.deps.Store.Create(r.Context(), "attachment", "", map[string]any{
		"title":     saved.SafeName,
		"filename":  filepath.Base(saved.SavedPath),
		"path":      saved.SavedPath,
		"mimeType":  saved.MimeType,
		"sizeBytes": saved.Size,
		"source":    "web_upload",
		"sha256":    saved.SHA256,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "id": rec.ID, "name": saved.SafeName,
		"path": saved.SavedPath, "size": saved.Size, "url": "/api/upload/download/" + rec.ID,
	})
}

// ServeFiles lists uploaded/shared attachments for bidirectional transfer.
func (h *Handler) ServeFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("GET required"))
		return
	}
	if !h.isAuthorized(r, "") {
		writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
		return
	}
	recs, err := h.deps.Store.List(r.Context(), domain.Query{Kind: "attachment", Limit: 200})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	slices.SortFunc(recs, func(a, b domain.Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
	files := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		p := rec.StringProp("path")
		if p == "" {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			continue
		}
		files = append(files, map[string]any{
			"id": rec.ID, "name": cmp.Or(rec.Title(), filepath.Base(p)),
			"size": fi.Size(), "mimeType": rec.StringProp("mimeType"),
			"source": rec.StringProp("source"), "createdAt": rec.CreatedAt,
			"url": "/api/upload/download/" + rec.ID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "files": files})
}

// ServeDownload streams a shared attachment file for download.
func (h *Handler) ServeDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("GET required"))
		return
	}
	if !h.isAuthorized(r, "") {
		writeErr(w, http.StatusUnauthorized, errors.New("authentication required"))
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/upload/download/")
	if id == "" || strings.Contains(id, "/") {
		writeErr(w, http.StatusBadRequest, errors.New("invalid attachment id"))
		return
	}
	rec, err := h.deps.Store.Get(r.Context(), domain.Ref{Kind: "attachment", ID: id})
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	p := rec.StringProp("path")
	if p == "" {
		writeErr(w, http.StatusNotFound, errors.New("attachment has no file path"))
		return
	}
	resolved := webauth.ResolvePathForScope(p)
	allowed := false
	if attDir, err := h.attachmentsFolder(); err == nil && webauth.PathWithinRoot(resolved, webauth.ResolvePathForScope(attDir)) {
		allowed = true
	}
	if !allowed && h.deps.AllowedRoots != nil {
		for _, root := range h.deps.AllowedRoots(r.Context()) {
			if webauth.PathWithinRoot(resolved, root) {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		writeErr(w, http.StatusForbidden, errors.New("attachment path is outside allowed folders"))
		return
	}
	name := webauth.SanitizeUploadFilename(cmp.Or(rec.Title(), filepath.Base(p)))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, resolved)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func errStatus(err error) int {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

package mdweb

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed assets/app.css
var AppCSS []byte

//go:embed assets/app.js
var AppJS []byte

//go:embed assets/side_by_side.js
var SideBySideJS []byte

//go:embed assets/index.js
var IndexJS []byte

//go:embed assets/index_picker.js
var IndexPickerJS []byte

//go:embed assets/beautiful-mermaid.js
var BeautifulMermaidJS []byte

type staticAsset struct {
	data         []byte
	contentType  string
	etag         string
	cacheControl string
	diskOverride bool
}

const customStylesheet = "custom.css"

var staticAssets map[string]staticAsset

func init() {
	staticAssets = map[string]staticAsset{
		"app.css": {
			data:         AppCSS,
			contentType:  "text/css; charset=utf-8",
			etag:         computeETag(AppCSS),
			cacheControl: "public, max-age=300, must-revalidate",
			diskOverride: true,
		},
		"app.js": {
			data:         AppJS,
			contentType:  "application/javascript; charset=utf-8",
			etag:         computeETag(AppJS),
			cacheControl: "public, max-age=300, must-revalidate",
			diskOverride: true,
		},
		"side_by_side.js": {
			data:         SideBySideJS,
			contentType:  "application/javascript; charset=utf-8",
			etag:         computeETag(SideBySideJS),
			cacheControl: "public, max-age=300, must-revalidate",
			diskOverride: true,
		},
		"index.js": {
			data:         IndexJS,
			contentType:  "application/javascript; charset=utf-8",
			etag:         computeETag(IndexJS),
			cacheControl: "public, max-age=300, must-revalidate",
			diskOverride: true,
		},
		"index_picker.js": {
			data:         IndexPickerJS,
			contentType:  "application/javascript; charset=utf-8",
			etag:         computeETag(IndexPickerJS),
			cacheControl: "public, max-age=300, must-revalidate",
			diskOverride: true,
		},
		"beautiful-mermaid.js": {
			data:         BeautifulMermaidJS,
			contentType:  "application/javascript; charset=utf-8",
			etag:         computeETag(BeautifulMermaidJS),
			cacheControl: "public, max-age=3600, must-revalidate",
		},
		customStylesheet: {
			contentType:  "text/css; charset=utf-8",
			diskOverride: true,
		},
	}
}

func resolveAssetsDir(dir string) string {
	if dir != "" {
		return dir
	}
	if dir := os.Getenv("BRIGHT_MDWEB_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "bright", "mdweb")
}

func assetOverridePath(dir, name string) string {
	if dir == "" {
		return ""
	}
	path := filepath.Join(dir, name)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}

// assetPageOptions changes asset URLs when a disk override appears, bypassing
// any fresh cached copies of the embedded defaults.
func (h *Handler) assetPageOptions() (query string, custom bool) {
	var overrides []string
	for name, asset := range staticAssets {
		if asset.diskOverride && assetOverridePath(h.cfg.AssetsDir, name) != "" {
			overrides = append(overrides, name)
			custom = custom || name == customStylesheet
		}
	}
	if len(overrides) > 0 {
		slices.Sort(overrides)
		query = "overrides=" + strings.Join(overrides, ",")
	}
	return query, custom
}

func computeETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func (h *Handler) serveStaticAsset(w http.ResponseWriter, r *http.Request, name string) bool {
	asset, ok := staticAssets[name]
	if !ok {
		return false
	}
	if asset.diskOverride {
		if path := assetOverridePath(h.cfg.AssetsDir, name); path != "" {
			if data, err := os.ReadFile(path); err == nil {
				asset.data = data
				asset.etag = computeETag(data)
				asset.cacheControl = "no-cache"
			}
		}
		// The override may have disappeared between the page and asset
		// requests. Keep the fallback revalidatable at the override URL.
		if slices.Contains(strings.Split(r.URL.Query().Get("overrides"), ","), name) {
			asset.cacheControl = "no-cache"
		}
	}
	if asset.etag == "" {
		w.Header().Set("Cache-Control", "no-cache")
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("ETag", asset.etag)
	w.Header().Set("Cache-Control", asset.cacheControl)
	if r.Header.Get("If-None-Match") == asset.etag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return true
	}
	_, _ = w.Write(asset.data)
	return true
}

func (h *Handler) handleAssets(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	src := r.URL.Query().Get("src")
	fileParam := r.URL.Query().Get("file")
	var docAbs string
	if fileParam != "" {
		abs, _, err := h.resolveDocPath(fileParam)
		if err != nil {
			writeHTTPError(w, err)
			return
		}
		docAbs = abs
	} else if h.cfg.AllowAnyLocalFile {
		writeJSONError(w, http.StatusBadRequest, "missing file parameter")
		return
	}
	target, err := h.resolveRelativeAsset(docAbs, src, false)
	if err != nil {
		writeHTTPError(w, err)
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if mime, ok := mimeByExt[strings.ToLower(filepath.Ext(target))]; ok {
		w.Header().Set("Content-Type", mime)
	}
	http.ServeContent(w, r, filepath.Base(target), info.ModTime(), f)
}

package mdweb

import (
	"fmt"
	"html/template"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Directory listing sort modes.
const (
	DirSortName         = "name"
	DirSortCreatedDesc  = "created-desc"
	DirSortModifiedDesc = "modified-desc"
)

// ParseDirSort normalizes a directory sort order name. Empty input defaults
// to "name". Accepted values: "name", "created-desc" (alias "created"),
// "modified-desc" (alias "modified").
func ParseDirSort(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", DirSortName:
		return DirSortName, nil
	case DirSortCreatedDesc, "created":
		return DirSortCreatedDesc, nil
	case DirSortModifiedDesc, "modified":
		return DirSortModifiedDesc, nil
	default:
		return "", fmt.Errorf("invalid sort %q (expected name, created-desc, or modified-desc)", raw)
	}
}

// fileMimeByExt names the content type of the files a browser should show
// in place. Extensions it does not list fall back to mime.TypeByExtension and
// then to content sniffing, so no file type is refused.
var fileMimeByExt = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".css": "text/css; charset=utf-8",
	".js":  "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".json": "application/json; charset=utf-8", ".map": "application/json; charset=utf-8",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp",
	".ico": "image/x-icon", ".pdf": "application/pdf", ".wasm": "application/wasm",
	".xml": "application/xml; charset=utf-8", ".csv": "text/csv; charset=utf-8",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".wav": "audio/wav",
	// Plain text, so the browser shows the source instead of downloading it.
	".txt": "text/plain; charset=utf-8", ".log": "text/plain; charset=utf-8",
	".md": "text/plain; charset=utf-8", ".markdown": "text/plain; charset=utf-8",
	".mmd": "text/plain; charset=utf-8", ".mermaid": "text/plain; charset=utf-8",
	".yaml": "text/plain; charset=utf-8", ".yml": "text/plain; charset=utf-8",
	".toml": "text/plain; charset=utf-8", ".ini": "text/plain; charset=utf-8",
	".go": "text/plain; charset=utf-8", ".py": "text/plain; charset=utf-8",
	".rb": "text/plain; charset=utf-8", ".sh": "text/plain; charset=utf-8",
	".ts": "text/plain; charset=utf-8", ".tsx": "text/plain; charset=utf-8",
	".jsx": "text/plain; charset=utf-8", ".rs": "text/plain; charset=utf-8",
	".c": "text/plain; charset=utf-8", ".h": "text/plain; charset=utf-8",
	".sql": "text/plain; charset=utf-8", ".diff": "text/plain; charset=utf-8",
	".patch": "text/plain; charset=utf-8", ".jsonl": "text/plain; charset=utf-8",
}

// fileContentType is the content type served for name, or "" to let the
// content be sniffed.
func fileContentType(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if ct, ok := fileMimeByExt[ext]; ok {
		return ct
	}
	return mime.TypeByExtension(ext)
}

// fileServerPath reports whether path (already stripped of the base path)
// belongs to the file server, and returns what follows "/files".
func fileServerPath(path string) (string, bool) {
	if path == "/files" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(path, "/files/"); ok {
		return "/" + rest, true
	}
	return "", false
}

// defaultFilesURL is where the start page goes when the viewer has nothing
// to render there: to the default file when it is not Markdown or Mermaid
// (`bright web serve page.html`), to the directory browser when the served root
// holds no document the viewer found. It is "" when the viewer should answer:
// def (the picked default document) renders, or any local file is served.
func (h *Handler) defaultFilesURL(def string) string {
	if h.cfg.AllowAnyLocalFile {
		return ""
	}
	if def == "" {
		return FilesURL(h.basePath, ".", true)
	}
	if isRenderableFile(def) {
		return ""
	}
	return FilesURL(h.basePath, def, false)
}

// resolveFileTreePath maps the part of the URL after "/files" to a path on
// disk and to the display path links are built from: the absolute path when
// any local file may be served, the path relative to the root otherwise.
func (h *Handler) resolveFileTreePath(rest string) (abs, display string, err error) {
	if strings.ContainsRune(rest, 0) {
		return "", "", &httpError{http.StatusBadRequest, "invalid file path"}
	}
	if h.cfg.AllowAnyLocalFile {
		abs = filepath.Clean("/" + filepath.FromSlash(rest))
		return abs, abs, nil
	}
	rel := strings.Trim(rest, "/")
	if rel == "" {
		return h.rootDir, ".", nil
	}
	return h.resolveJailedPath(rel)
}

// serveFileTree serves /files/<path>: a file with its content type, or a
// directory as a browsable page. The URL is hierarchical, so the relative
// links and assets of a served HTML page resolve in the browser.
func (h *Handler) serveFileTree(w http.ResponseWriter, r *http.Request, rest string) {
	if !requireMethod(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	abs, display, err := h.resolveFileTreePath(rest)
	if err != nil {
		writeHTTPError(w, err)
		return
	}
	info, err := os.Stat(abs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// A directory URL ends with "/" and a file URL does not; otherwise the
	// relative links of the page would resolve against the wrong folder.
	if slash := strings.HasSuffix(rest, "/"); info.IsDir() != slash {
		target := FilesURL(h.basePath, display, info.IsDir())
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
		return
	}
	if info.IsDir() {
		h.serveDirListing(w, r, abs, display)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if ct := fileContentType(abs); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, filepath.Base(abs), info.ModTime(), f)
}

type dirCrumb struct {
	Name string
	Href template.URL
}

type dirEntry struct {
	Name      string
	Href      template.URL
	Icon      string
	IsDir     bool
	Size      string
	Modified  string
	modTime   time.Time
	birthTime time.Time
}

type dirButton struct {
	Label string
	Href  template.URL
}

type dirSortLink struct {
	Label  string
	Href   template.URL
	Active bool
}

type dirListing struct {
	Title     string
	Crumbs    []dirCrumb
	Current   string
	Parent    template.URL
	Buttons   []dirButton
	SortLinks []dirSortLink
	Entries   []dirEntry
	Error     string
}

// entryHref is where a directory entry leads: the viewer for a Markdown or
// Mermaid file, the file server for everything else.
func entryHref(basePath, display string, dir bool) template.URL {
	return template.URL(PathURL(basePath, display, dir))
}

func appendSortQuery(href, querySort string) template.URL {
	if querySort == "" {
		return template.URL(href)
	}
	return template.URL(href + "?sort=" + querySort)
}

// buildDirListing projects one directory into the value the page draws.
// display is the directory's display path ("." is the served root).
func buildDirListing(basePath, rootLabel, display, sortOrder, querySort string, entries []os.DirEntry, statDir func(name string) (os.FileInfo, error)) dirListing {
	if norm, err := ParseDirSort(sortOrder); err == nil {
		sortOrder = norm
	} else {
		sortOrder = DirSortName
	}
	display = filepath.ToSlash(display)
	abs := strings.HasPrefix(display, "/")
	segs := strings.FieldsFunc(display, func(r rune) bool { return r == '/' })
	if display == "." {
		segs = nil
	}
	join := func(n int) string {
		p := strings.Join(segs[:n], "/")
		if abs {
			return "/" + p
		}
		if p == "" {
			return "."
		}
		return p
	}
	var out dirListing
	root := rootLabel
	if abs || root == "" {
		root = "/"
	}
	out.Crumbs = append(out.Crumbs, dirCrumb{Name: root, Href: appendSortQuery(FilesURL(basePath, join(0), true), querySort)})
	for i, seg := range segs {
		out.Crumbs = append(out.Crumbs, dirCrumb{Name: seg, Href: appendSortQuery(FilesURL(basePath, join(i+1), true), querySort)})
	}
	last := out.Crumbs[len(out.Crumbs)-1]
	out.Current, out.Crumbs = last.Name, out.Crumbs[:len(out.Crumbs)-1]
	out.Title = out.Current
	if len(segs) > 0 {
		out.Parent = appendSortQuery(FilesURL(basePath, join(len(segs)-1), true), querySort)
	}
	out.SortLinks = []dirSortLink{
		{Label: "Name", Href: "?sort=" + DirSortName, Active: sortOrder == DirSortName},
		{Label: "Created", Href: "?sort=" + DirSortCreatedDesc, Active: sortOrder == DirSortCreatedDesc},
		{Label: "Modified", Href: "?sort=" + DirSortModifiedDesc, Active: sortOrder == DirSortModifiedDesc},
	}

	child := func(name string) string {
		if display == "." {
			return name
		}
		return strings.TrimRight(display, "/") + "/" + name
	}
	var index, readme string
	for _, ent := range entries {
		name := ent.Name()
		info, err := statDir(name)
		if err != nil {
			// A broken symlink: list it by what the entry itself says.
			if info, err = ent.Info(); err != nil {
				continue
			}
		}
		href := entryHref(basePath, child(name), info.IsDir())
		if info.IsDir() {
			href = appendSortQuery(string(href), querySort)
		}
		birth := fileBirthTime(info)
		mod := info.ModTime()
		ts := mod
		if sortOrder == DirSortCreatedDesc {
			ts = birth.Local()
		}
		e := dirEntry{
			Name:      name,
			IsDir:     info.IsDir(),
			Href:      href,
			Icon:      entryIcon(name, info.IsDir()),
			Modified:  ts.Format("2006-01-02 15:04"),
			modTime:   mod,
			birthTime: birth,
		}
		if e.IsDir {
			e.Name += "/"
		} else {
			e.Size = humanSize(info.Size())
			switch strings.ToLower(name) {
			case "index.html", "index.htm":
				if index == "" {
					index = name
				}
			case "readme.md", "readme.markdown":
				if readme == "" {
					readme = name
				}
			}
		}
		out.Entries = append(out.Entries, e)
	}
	sort.SliceStable(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		switch sortOrder {
		case DirSortCreatedDesc:
			if !a.birthTime.Equal(b.birthTime) {
				return a.birthTime.After(b.birthTime)
			}
			if !a.modTime.Equal(b.modTime) {
				return a.modTime.After(b.modTime)
			}
		case DirSortModifiedDesc:
			if !a.modTime.Equal(b.modTime) {
				return a.modTime.After(b.modTime)
			}
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	if index != "" {
		out.Buttons = append(out.Buttons, dirButton{"Open " + index, entryHref(basePath, child(index), false)})
	}
	if readme != "" {
		out.Buttons = append(out.Buttons, dirButton{"View " + readme, entryHref(basePath, child(readme), false)})
	}
	return out
}

func entryIcon(name string, dir bool) string {
	if dir {
		return "📁"
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case isImage(name):
		return "🖼️"
	case isRenderableFile(name):
		return "📝"
	case ext == ".html" || ext == ".htm":
		return "🌐"
	case ext == ".pdf":
		return "📕"
	case ext == ".json" || ext == ".yaml" || ext == ".yml" || ext == ".toml":
		return "🧾"
	}
	return "📄"
}

// humanSize formats a byte count with binary units ("1.5 MB").
func humanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	v := float64(n) / 1024
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func (h *Handler) serveDirListing(w http.ResponseWriter, r *http.Request, abs, display string) {
	entries, err := os.ReadDir(abs)
	sortOrder, _ := ParseDirSort(h.cfg.DirSort)
	querySort := ""
	if raw := strings.TrimSpace(r.URL.Query().Get("sort")); raw != "" {
		if norm, parseErr := ParseDirSort(raw); parseErr == nil {
			sortOrder = norm
			querySort = norm
		}
	}
	listing := buildDirListing(h.basePath, filepath.Base(h.rootDir), display, sortOrder, querySort, entries, func(name string) (os.FileInfo, error) {
		return os.Stat(filepath.Join(abs, name))
	})
	if err != nil {
		listing.Error = "This directory cannot be read: " + err.Error()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	_ = dirListingTmpl.Execute(w, listing)
}

var dirListingTmpl = template.Must(template.New("dir").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · files</title>
<style>
:root{--bg:#fbfbfa;--fg:#1f2328;--muted:#6b7280;--line:#e5e7eb;--row:#f3f4f6;--accent:#2563eb;--accent-fg:#fff;--card:#fff}
@media (prefers-color-scheme:dark){:root{--bg:#0f1115;--fg:#e6e8eb;--muted:#9aa3af;--line:#262a33;--row:#1a1d24;--accent:#60a5fa;--accent-fg:#0b1220;--card:#151821}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif}
main{max-width:960px;margin:0 auto;padding:24px 16px 48px}
a{color:var(--accent);text-decoration:none}
a:hover{text-decoration:underline}
nav.crumbs{display:flex;flex-wrap:wrap;align-items:center;gap:4px;color:var(--muted);font-size:14px;overflow-wrap:anywhere}
nav.crumbs .sep{opacity:.6}
.head{display:flex;flex-wrap:wrap;align-items:baseline;justify-content:space-between;gap:8px;margin:8px 0 16px}
h1{margin:0;font-size:22px;overflow-wrap:anywhere}
nav.sort{display:flex;align-items:center;gap:6px;font-size:13px;color:var(--muted)}
nav.sort a{padding:2px 8px;border-radius:6px;color:var(--muted)}
nav.sort a:hover{background:var(--row);text-decoration:none;color:var(--fg)}
nav.sort a[aria-current="true"]{background:var(--row);color:var(--fg);font-weight:600}
.buttons{display:flex;flex-wrap:wrap;gap:8px;margin:0 0 16px}
.btn{display:inline-block;padding:8px 14px;border-radius:8px;background:var(--accent);color:var(--accent-fg);font-weight:600}
.btn:hover{text-decoration:none;filter:brightness(1.08)}
.list{background:var(--card);border:1px solid var(--line);border-radius:10px;overflow:hidden}
.row{display:grid;grid-template-columns:28px minmax(0,1fr) 90px 150px;gap:8px;align-items:center;padding:9px 14px;border-top:1px solid var(--line);color:inherit}
.row:first-child{border-top:0}
a.row:hover{background:var(--row);text-decoration:none}
.name{overflow-wrap:anywhere;color:var(--accent)}
.dir .name{font-weight:600}
.size,.time{color:var(--muted);font-size:13px;text-align:right;white-space:nowrap;font-variant-numeric:tabular-nums}
.empty,.error{padding:18px 14px;color:var(--muted)}
.error{color:#dc2626}
@media (max-width:600px){.row{grid-template-columns:24px minmax(0,1fr) auto}.time{display:none}}
</style>
</head>
<body>
<main>
<nav class="crumbs" aria-label="Breadcrumb">
{{range .Crumbs}}<a href="{{.Href}}">{{.Name}}</a><span class="sep">›</span>{{end}}<span aria-current="page">{{.Current}}</span>
</nav>
<div class="head">
<h1>{{.Title}}</h1>
{{if .SortLinks}}<nav class="sort" aria-label="Sort"><span>Sort:</span>{{range .SortLinks}}<a href="{{.Href}}"{{if .Active}} aria-current="true"{{end}}>{{.Label}}</a>{{end}}</nav>{{end}}
</div>
{{if .Buttons}}<div class="buttons">{{range .Buttons}}<a class="btn" href="{{.Href}}">{{.Label}}</a>{{end}}</div>{{end}}
<div class="list">
{{if .Parent}}<a class="row dir parent" href="{{.Parent}}"><span>↩</span><span class="name">..</span><span class="size"></span><span class="time"></span></a>{{end}}
{{range .Entries}}<a class="row{{if .IsDir}} dir{{end}}" href="{{.Href}}"><span>{{.Icon}}</span><span class="name">{{.Name}}</span><span class="size">{{.Size}}</span><span class="time">{{.Modified}}</span></a>
{{end}}{{if .Error}}<div class="error">{{.Error}}</div>{{else if not .Entries}}<div class="empty">This directory is empty.</div>{{end}}
</div>
</main>
</body>
</html>
`))

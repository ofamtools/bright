package mdweb

import (
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// LinkContext is what the renderer knows about the document whose links it
// rewrites. DocFile is the document's display path: absolute when any local
// file may be served (the daemon), relative to the served root otherwise.
type LinkContext struct {
	BasePath string
	DocFile  string
	// AssetsViaQuery keeps images on the legacy /assets?file=&src= route and
	// leaves non-document links alone. It is set for an indexed document that
	// lives outside the served root, where /files/ cannot reach its siblings.
	AssetsViaQuery bool
	// insideLink is set for the text of a link, which can not hold another link.
	insideLink bool
}

// inLink is lc for the text of a link.
func (lc LinkContext) inLink() LinkContext {
	lc.insideLink = true
	return lc
}

var (
	linkSchemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	imageExts    = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
		".svg": true, ".bmp": true, ".ico": true, ".avif": true,
	}
)

func isImage(name string) bool { return imageExts[strings.ToLower(path.Ext(name))] }

// FilesURL is the file server URL of p under basePath: an absolute p maps to
// <basePath>/files/<abs segments>, a relative p to <basePath>/files/<rel
// segments>. Every segment is URL-escaped; a directory ends with "/".
func FilesURL(basePath, p string, dir bool) string {
	var sb strings.Builder
	sb.WriteString(normalizeBasePath(basePath))
	sb.WriteString("/files")
	n := 0
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == "" || seg == "." {
			continue
		}
		sb.WriteString("/")
		sb.WriteString(url.PathEscape(seg))
		n++
	}
	if dir || n == 0 {
		sb.WriteString("/")
	}
	return sb.String()
}

// ViewURL is the Markdown viewer URL of the document p under basePath.
func ViewURL(basePath, p string) string {
	return normalizeBasePath(basePath) + "/view?file=" + url.QueryEscape(filepath.ToSlash(p))
}

// PathURL is where the path p opens under basePath: the viewer for a Markdown
// or Mermaid file, the directory browser for a directory, the file server
// for any other file.
func PathURL(basePath, p string, dir bool) string {
	if !dir && isRenderableFile(p) {
		return ViewURL(basePath, p)
	}
	return FilesURL(basePath, p, dir)
}

// linkTarget is a relative reference resolved against the document's folder.
type linkTarget struct {
	path     string // slash path: absolute, or relative to the served root
	query    string // "?..." or ""
	fragment string // "#..." or ""
	dir      bool
}

// resolveRelative resolves raw against the folder of lc.DocFile. ok is false
// for anything that is not a relative file reference: an empty reference, a
// pure #fragment, a scheme (http:, mailto:, data:, javascript:, ...), a
// rooted or protocol-relative path, or a path that climbs out of the root.
func (lc LinkContext) resolveRelative(raw string) (linkTarget, bool) {
	ref := strings.TrimSpace(raw)
	if ref == "" || lc.DocFile == "" || strings.ContainsRune(ref, 0) ||
		strings.HasPrefix(ref, "#") || strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, `\`) ||
		linkSchemeRe.MatchString(ref) {
		return linkTarget{}, false
	}
	var t linkTarget
	if i := strings.IndexByte(ref, '#'); i >= 0 {
		ref, t.fragment = ref[:i], ref[i:]
	}
	if i := strings.IndexByte(ref, '?'); i >= 0 {
		ref, t.query = ref[:i], ref[i:]
	}
	if ref == "" {
		return linkTarget{}, false
	}
	if un, err := url.PathUnescape(ref); err == nil {
		ref = un
	}
	if strings.ContainsRune(ref, 0) {
		return linkTarget{}, false
	}
	doc := filepath.ToSlash(lc.DocFile)
	joined := path.Join(path.Dir(doc), ref)
	if !path.IsAbs(doc) && (joined == ".." || strings.HasPrefix(joined, "../")) {
		return linkTarget{}, false
	}
	last := path.Base(ref)
	t.dir = strings.HasSuffix(ref, "/") || last == "." || last == ".." || joined == "." || joined == "/"
	t.path = joined
	return t, true
}

// ResolveLink rewrites the href of a Markdown link so it works from the
// viewer: a Markdown or Mermaid file opens in the viewer, a directory in the
// directory browser, any other file from the file server. Its #fragment is
// kept. A Markdown or Mermaid file by its absolute path (/, ~/ or file://)
// opens in the viewer too. Anything else is returned as is.
func (lc LinkContext) ResolveLink(href string) string {
	if u, ok := lc.resolveAbsoluteDoc(href); ok {
		return u
	}
	t, ok := lc.resolveRelative(href)
	if !ok {
		return href
	}
	switch {
	case !t.dir && isRenderableFile(t.path):
		return ViewURL(lc.BasePath, t.path) + t.fragment
	case lc.AssetsViaQuery:
		return href
	case t.dir:
		return FilesURL(lc.BasePath, t.path, true) + t.fragment
	}
	return FilesURL(lc.BasePath, t.path, false) + t.query + t.fragment
}

// ResolveImage rewrites the src of a Markdown image to the file server, so a
// relative image renders inline. Anything that is not a relative file
// reference is returned as is.
func (lc LinkContext) ResolveImage(src string) string {
	if lc.AssetsViaQuery {
		return rewriteAssetSrc(src, lc.BasePath, lc.DocFile)
	}
	t, ok := lc.resolveRelative(src)
	if !ok {
		return strings.TrimSpace(src)
	}
	return FilesURL(lc.BasePath, t.path, t.dir) + t.query
}

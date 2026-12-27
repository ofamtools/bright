package mdweb

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// docMentionRe finds the path of a Markdown or Mermaid file that is written as
// plain words: absolute, under ~, as a file:// URL, or relative.
var docMentionRe = regexp.MustCompile(`(?i)(?:file://)?(?:~/|/)?[\p{L}\p{N}_.@+-]+(?:/[\p{L}\p{N}_.@+-]+)*\.(?:markdown|md|mermaid|mmd)(?:#[\p{L}\p{N}_-]+)?`)

// localAbsPath is the absolute path that ref names by itself: a rooted path, a
// path under ~, or a file:// URL. ok is false for anything else.
func localAbsPath(ref string) (string, bool) {
	if len(ref) > 7 && strings.EqualFold(ref[:7], "file://") {
		ref = strings.TrimPrefix(ref[7:], "localhost")
	}
	if rest, ok := strings.CutPrefix(ref, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		return filepath.Join(home, rest), true
	}
	if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
		return "", false
	}
	return filepath.Clean(ref), true
}

// opensAbsolutePaths tells whether the viewer opens any local file, as the
// daemon does. A standalone server only opens what is under its root.
func (lc LinkContext) opensAbsolutePaths() bool {
	return !lc.AssetsViaQuery && filepath.IsAbs(lc.DocFile)
}

// resolveAbsoluteDoc is the viewer URL of a link to a Markdown or Mermaid file
// by its absolute path. A link to a route of this server is not one.
func (lc LinkContext) resolveAbsoluteDoc(href string) (string, bool) {
	ref := strings.TrimSpace(href)
	if !lc.opensAbsolutePaths() || strings.ContainsRune(ref, 0) ||
		(lc.BasePath != "" && strings.HasPrefix(ref, lc.BasePath+"/")) {
		return "", false
	}
	ref, fragment, hasFragment := strings.Cut(ref, "#")
	if hasFragment {
		fragment = "#" + fragment
	}
	ref, _, _ = strings.Cut(ref, "?")
	if un, err := url.PathUnescape(ref); err == nil {
		ref = un
	}
	p, ok := localAbsPath(ref)
	if !ok || !isRenderableFile(p) {
		return "", false
	}
	return ViewURL(lc.BasePath, p) + fragment, true
}

// resolveMention is the viewer URL of a path written as plain words. Only a
// file that exists becomes a link. A relative path is looked for in the folder
// of the document, then in each folder above it, up to the top of its repo.
func (lc LinkContext) resolveMention(mention string) (string, bool) {
	ref, fragment, hasFragment := strings.Cut(mention, "#")
	if hasFragment {
		fragment = "#" + fragment
	}
	if !isRenderableFile(ref) {
		return "", false
	}
	if p, ok := localAbsPath(ref); ok {
		return ViewURL(lc.BasePath, p) + fragment, isRegularFile(p)
	}
	for dir := filepath.Dir(lc.DocFile); ; dir = filepath.Dir(dir) {
		if p := filepath.Join(dir, ref); isRegularFile(p) {
			return ViewURL(lc.BasePath, p) + fragment, true
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil || dir == filepath.Dir(dir) {
			return "", false
		}
	}
}

func isRegularFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// renderMentions writes text as HTML, with a link on each path of a Markdown or
// Mermaid file in it. The text itself stays the same.
func (lc LinkContext) renderMentions(sb *strings.Builder, text string) {
	if lc.insideLink || !lc.opensAbsolutePaths() {
		sb.WriteString(escapeHTML(text))
		return
	}
	done := 0
	for _, m := range docMentionRe.FindAllStringIndex(text, -1) {
		if !standsAlone(text, m[0], m[1]) {
			continue
		}
		href, ok := lc.resolveMention(text[m[0]:m[1]])
		if !ok {
			continue
		}
		sb.WriteString(escapeHTML(text[done:m[0]]))
		sb.WriteString(`<a href="` + escapeHTML(href) + `">` + escapeHTML(text[m[0]:m[1]]) + `</a>`)
		done = m[1]
	}
	sb.WriteString(escapeHTML(text[done:]))
}

// standsAlone tells whether text[start:end] is a whole path, and not a piece of
// a web address, of a longer path or of a longer file name.
func standsAlone(text string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	if start > 0 && (isWordRune(before) || strings.ContainsRune("/~\\", before)) {
		return false
	}
	after, size := utf8.DecodeRuneInString(text[end:])
	if end == len(text) {
		return true
	}
	if after == '.' {
		next, _ := utf8.DecodeRuneInString(text[end+size:])
		return !isWordRune(next)
	}
	return !isWordRune(after) && after != '-' && after != '/'
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

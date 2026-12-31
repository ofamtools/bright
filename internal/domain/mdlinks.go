package domain

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	mdweb "github.com/ofamtools/o-mdweb"
)

// walkMarkdownLines visits each line of md with its original line ending and whether
// the line is inside (or starts/ends) a fenced code block (``` or ~~~).
func walkMarkdownLines(md string, fn func(line, eol string, fenced bool)) {
	var fenceChar byte
	var fenceLen int
	for pos := 0; pos < len(md); {
		nl := strings.IndexByte(md[pos:], '\n')
		var line, eol string
		if nl < 0 {
			line, pos = md[pos:], len(md)
		} else {
			line, eol, pos = md[pos:pos+nl], "\n", pos+nl+1
		}
		if strings.HasSuffix(line, "\r") {
			line, eol = line[:len(line)-1], "\r"+eol
		}
		if fc, fl, rest, isFence := parseMarkdownFence(line); isFence {
			if fenceChar == 0 {
				fenceChar, fenceLen = fc, fl
			} else if fc == fenceChar && fl >= fenceLen && strings.TrimSpace(rest) == "" {
				fenceChar, fenceLen = 0, 0
			}
			fn(line, eol, true)
			continue
		}
		fn(line, eol, fenceChar != 0)
	}
}

func parseMarkdownFence(line string) (ch byte, length int, rest string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, "", false
	}
	c, n := trimmed[0], 0
	for n < len(trimmed) && trimmed[n] == c {
		n++
	}
	if n < 3 || (c == '`' && strings.IndexByte(trimmed[n:], '`') >= 0) {
		return 0, 0, "", false
	}
	return c, n, trimmed[n:], true
}

// RewriteMarkdownWebLinks scans Markdown text (skipping fenced code blocks) and
// rewrites local file links and inline backticked absolute paths into canonical
// `mabu web url` loopback URLs under webBaseURL.
func RewriteMarkdownWebLinks(md, webBaseURL string, fileExists func(string) bool) string {
	base := strings.TrimRight(strings.TrimSpace(webBaseURL), "/")
	if base == "" || strings.TrimSpace(md) == "" {
		return md
	}
	checkPath := func(rawPath string) (exists, isDir bool) {
		clean := filepath.Clean(rawPath)
		if fileExists != nil {
			if !fileExists(clean) {
				return false, false
			}
			if strings.HasSuffix(rawPath, "/") && rawPath != "/" {
				return true, true
			}
			if info, err := os.Stat(clean); err == nil {
				return true, info.IsDir()
			}
			return true, false
		}
		info, err := os.Stat(clean)
		return err == nil, err == nil && info.IsDir()
	}

	var out strings.Builder
	out.Grow(len(md))
	walkMarkdownLines(md, func(line, eol string, fenced bool) {
		if fenced {
			out.WriteString(line)
		} else {
			out.WriteString(rewriteMarkdownLine(line, base, checkPath))
		}
		out.WriteString(eol)
	})
	return out.String()
}

func rewriteMarkdownLine(line, base string, checkPath func(string) (bool, bool)) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		switch line[i] {
		case '\\':
			b.WriteByte('\\')
			i++
			if i < len(line) {
				b.WriteByte(line[i])
				i++
			}
		case '`':
			n := countByteRun(line, i, '`')
			closeIdx := findClosingBackticks(line, i+n, n)
			if closeIdx < 0 {
				b.WriteString(line[i : i+n])
				i += n
				continue
			}
			if n == 1 {
				if rewritten, ok := rewriteBacktickAbsPath(line[i+1:closeIdx], base, checkPath); ok {
					b.WriteString(rewritten)
					i = closeIdx + 1
					continue
				}
			}
			b.WriteString(line[i : closeIdx+n])
			i = closeIdx + n
		case '[':
			labelEnd, ok := findLinkLabelEnd(line, i)
			if !ok || labelEnd+1 >= len(line) || line[labelEnd+1] != '(' {
				b.WriteByte(line[i])
				i++
				continue
			}
			destEnd, ok := findLinkDestEnd(line, labelEnd+1)
			if !ok {
				b.WriteByte(line[i])
				i++
				continue
			}
			if newInner, changed := rewriteLinkInner(line[labelEnd+2:destEnd], base, checkPath); changed {
				b.WriteString(line[i : labelEnd+2])
				b.WriteString(newInner)
				b.WriteByte(')')
			} else {
				b.WriteString(line[i : destEnd+1])
			}
			i = destEnd + 1
		default:
			b.WriteByte(line[i])
			i++
		}
	}
	return b.String()
}

func countByteRun(s string, start int, c byte) int {
	n := 0
	for start+n < len(s) && s[start+n] == c {
		n++
	}
	return n
}

func findClosingBackticks(s string, start, n int) int {
	for i := start; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		if run := countByteRun(s, i, '`'); run == n {
			return i
		} else {
			i += run
		}
	}
	return -1
}

func findLinkLabelEnd(s string, start int) (int, bool) {
	depth := 0
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '`':
			n := countByteRun(s, i, '`')
			if closeIdx := findClosingBackticks(s, i+n, n); closeIdx >= 0 {
				i = closeIdx + n - 1
			} else {
				i += n - 1
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return -1, false
}

func findLinkDestEnd(s string, start int) (int, bool) {
	depth, inAngle := 0, false
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			i++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if inAngle {
			if c == '>' {
				inAngle = false
			}
			continue
		}
		switch c {
		case '<':
			if depth == 1 && strings.TrimSpace(s[start+1:i]) == "" {
				inAngle = true
			}
		case '"', '\'':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return -1, false
}

func rewriteLinkInner(rawInner, base string, checkPath func(string) (bool, bool)) (string, bool) {
	trimmed := strings.TrimLeft(rawInner, " \t")
	if trimmed == "" {
		return rawInner, false
	}
	leadWS := rawInner[:len(rawInner)-len(trimmed)]
	var dest, rest string
	if trimmed[0] == '<' {
		end := strings.IndexByte(trimmed[1:], '>')
		if end < 0 {
			return rawInner, false
		}
		dest, rest = trimmed[1:1+end], trimmed[2+end:]
	} else if sep := strings.IndexAny(trimmed, " \t"); sep >= 0 {
		dest, rest = trimmed[:sep], trimmed[sep:]
	} else {
		dest = trimmed
	}
	rewritten, changed := rewriteLinkTarget(dest, base, checkPath)
	if !changed {
		return rawInner, false
	}
	return leadWS + rewritten + rest, true
}

func rewriteLinkTarget(dest, base string, checkPath func(string) (bool, bool)) (string, bool) {
	if strings.HasPrefix(strings.ToLower(dest), "file://") {
		u, err := url.Parse(dest)
		if err != nil || !strings.HasPrefix(u.Path, "/") || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
			return dest, false
		}
		_, isDir := checkPath(u.Path)
		if !isDir && strings.HasSuffix(u.Path, "/") && u.Path != "/" {
			isDir = true
		}
		webURL := base + mdweb.PathURL("/md", filepath.Clean(u.Path), isDir)
		if u.Fragment != "" {
			webURL += "#" + u.Fragment
		}
		return webURL, true
	}
	if !strings.HasPrefix(dest, "/") || strings.HasPrefix(dest, "//") {
		return dest, false
	}
	pathPart, frag, hasFrag := strings.Cut(dest, "#")
	pathOnly, _, _ := strings.Cut(pathPart, "?")
	if !isRewritableAbsPath(pathOnly) {
		return dest, false
	}
	exists, isDir := checkPath(pathOnly)
	if !exists {
		return dest, false
	}
	webURL := base + mdweb.PathURL("/md", filepath.Clean(pathOnly), isDir)
	if hasFrag && frag != "" {
		webURL += "#" + frag
	}
	return webURL, true
}

func rewriteBacktickAbsPath(code, base string, checkPath func(string) (bool, bool)) (string, bool) {
	if !isRewritableAbsPath(code) {
		return "", false
	}
	exists, isDir := checkPath(code)
	if !exists {
		return "", false
	}
	clean := filepath.Clean(code)
	label := filepath.Base(clean)
	if label == "" || label == "." || label == "/" {
		label = clean
	}
	label = strings.NewReplacer("[", "(", "]", ")").Replace(label)
	return "[" + label + "](" + base + mdweb.PathURL("/md", clean, isDir) + ")", true
}

func isRewritableAbsPath(p string) bool {
	if len(p) <= 1 || p[0] != '/' || p[1] == '/' || strings.ContainsAny(p, " \t\r\n") {
		return false
	}
	for _, route := range []string{"/md/", "/files/", "/page/", "/api/"} {
		if strings.HasPrefix(p, route) {
			return false
		}
	}
	return p != "/md" && p != "/files" && p != "/upload"
}

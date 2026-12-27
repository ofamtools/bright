package signals

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ExtractedPR is a normalized GitHub pull request reference extracted from text.
type ExtractedPR struct {
	URL    string
	Repo   string
	Number int
}

// ExtractedLink is a normalized HTTP/HTTPS link extracted from text.
type ExtractedLink struct {
	URL   string
	Title string
}

// ExtractedDoc is a normalized file/document reference extracted from text.
type ExtractedDoc struct {
	Path     string
	Title    string
	Format   string
	Location string // optional :line, :line:col, or #L10-L20 suffix
}

// ExtractedSnippet is a fenced code block extracted from text.
type ExtractedSnippet struct {
	Language string
	Code     string
	Title    string
}

// ExtractedQuestion is a detected question line with speaker direction.
type ExtractedQuestion struct {
	Text      string
	Direction string // "from_agent" or "from_user"
}

// ExtractedService is a detected local dev server / background service.
type ExtractedService struct {
	URL  string
	Port int
}

// lineRef is the place in a file that can follow its path: :12, :12:5, :12-20, #L12, #L12-L20.
const lineRef = `(?::L?\d+(?::\d+|-\d+)?|#L\d+(?:C\d+)?(?:-L?\d+(?:C\d+)?)?)?`

var (
	// ANSI CSI, OSC, DCS, APC, PM, SOS, and 2-byte ESC sequences.
	reANSICSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	reANSIOSC = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	reANSIDCS = regexp.MustCompile(`\x1b[PX^_][^\x1b]*\x1b\\`)
	reANSI2   = regexp.MustCompile(`\x1b[@-Z\\-_]|\x1b[\(\)\*\+][0-9A-Za-z]`)

	rePRURL = regexp.MustCompile(`https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/(\d+)(?:[/#?][^\s<>"'\)\]]*)?`)
	// The target can be in <>, have a pair of parentheses or a title, and a path can have spaces.
	reMarkdownLn = regexp.MustCompile(`\[([^\]\n]{1,140})\]\(\s*(<[^>\n]+>|(?:[^()\s]|\([^()\s]*\))+|(?:~/|/|\.\.?/)[^()\n"]*\.\w+(?:#\w[\w-]*)?)(?:\s+(?:"[^"\n]*"|'[^'\n]*'))?\s*\)`)
	reHTTPURL    = regexp.MustCompile(`https?://[^\s<>"'\x60│┃]+`)
	reWWW        = regexp.MustCompile(`(?:^|[\s(\[{"'\x60<])(www\.[A-Za-z0-9-]+\.[A-Za-z][^\s<>"'\x60│┃]+)`)
	reDiffHead   = regexp.MustCompile(`(?m)^(diff --git |--- |\+\+\+ )(?:[ab]/)([^\s]+)(?: b/([^\s]+))?`)
	reFileURI    = regexp.MustCompile(`file://(?:localhost)?(/[^\s<>"'\)\]\x60]+)`)
	reBareLocal  = regexp.MustCompile(`(?:^|[\s(\[{"'\x60])((?:localhost|127\.0\.0\.1):(\d{2,5})(?:/[^\s<>"'\)\]\x60]*)?)`)
	reLocalSvc   = regexp.MustCompile(`(?i)(?:listening\s+on|serving\s+(?:on|at)|running\s+at|available\s+at|server\s+(?:started|running|listening)\s+(?:on|at)|local:\s*)\s*(https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):(\d+)[^\s<>"'\)\]]*|(?::|localhost:|127\.0\.0\.1:)(\d{2,5}))`)

	reCodeFence = regexp.MustCompile("(?s)```([a-zA-Z0-9_+-]*)\n(.*?)\n```")

	reAgentAsk = regexp.MustCompile(`(?i)(?:should i|would you like|which (?:option|approach|one)|do you want|please confirm|can i proceed|shall i|ready to proceed|approve\?|allow\?|\[y/n\]|\(y/n\))`)
	reUserAsk  = regexp.MustCompile(`(?i)^(?:❯|›|you:|user:|owner:|q:)\s+(.+\?)$`)

	reEmailToken       = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reQuotedDoublePath = regexp.MustCompile(`(?:^|[\s(\[{,;:=@])"((?:~/|/|\.\.?/|[A-Za-z0-9._-]+/)[^"\r\n\t]+?)"`)
	reQuotedSinglePath = regexp.MustCompile(`(?:^|[\s(\[{,;:=@])'((?:~/|/|\.\.?/|[A-Za-z0-9._-]+/)[^'\r\n\t]+?)'`)
	rePathToken        = regexp.MustCompile(`(?:^|[\s(\[{"'\x60,;:=])@?((?:~/|/|\.\.?/|[\p{L}\p{N}._-]+/)(?:[\p{L}\p{N}._/@+\-]|\\ |\[[\w.-]+\])+` + lineRef + `)`)
	reBareFileTok      = regexp.MustCompile(`(?:^|[\s(\[{"'\x60,;:=])@?([\p{L}\p{N}_.\-]+` + lineRef + `)`)
	reLineSuffix       = regexp.MustCompile(`^(.+?)(?::L?(\d+(?::\d+|-\d+)?)|#(L\d+(?:C\d+)?(?:-L?\d+(?:C\d+)?)?))$`)
	reVersionLike      = regexp.MustCompile(`(?i)^v?\d+(?:\.\d+)+$`)
	reIPv4Like         = regexp.MustCompile(`^\d{1,3}(?:\.\d{1,3}){3}$`)
	reShellPrompt      = regexp.MustCompile(`^(?:[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+[:\s][^\s]*\s*[$%#❯›>]|[\w.~/-]+\s*[$%❯›>]|(?:➜|❯|›|\$|%|>)\s*)$`)
	reSpinnerLine      = regexp.MustCompile(`^[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏◐◓◑◒✻✽✶✳✢·•]\s*(?:[A-Za-z]+ing|Brewed|Thought|Worked|Churned|Baked|Cooked|Pondered|Waiting|Running|Loading)[^a-zA-Z0-9]*.*$`)
	reProgressLine     = regexp.MustCompile(`^(?:\[[=\->#\s]{3,}\]|[▓▒░█▉▊▋▌▍▎▏]{3,})\s*\d*%?$`)
)

// recognizedFileExts lists code, doc, config, and media extensions eligible for
// path and bare-filename extraction (deliberately excluding web TLDs like .com/.org/.io/.dev/.ai).
var recognizedFileExts = map[string]bool{
	"go": true, "ts": true, "tsx": true, "js": true, "jsx": true, "mjs": true, "cjs": true,
	"py": true, "rb": true, "rs": true, "java": true, "kt": true, "kts": true, "swift": true,
	"c": true, "h": true, "cc": true, "cpp": true, "cxx": true, "hpp": true, "cs": true,
	"php": true, "lua": true, "zig": true, "ex": true, "exs": true, "erl": true,
	"scala": true, "clj": true, "dart": true, "vue": true, "svelte": true,
	"sql": true, "graphql": true, "gql": true, "proto": true,
	"sh": true, "bash": true, "zsh": true, "fish": true, "ps1": true,
	"md": true, "mdx": true, "txt": true, "rst": true, "adoc": true,
	"html": true, "htm": true, "css": true, "scss": true, "sass": true, "less": true,
	"pdf": true, "png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "svg": true,
	"csv": true, "tsv": true, "docx": true, "xlsx": true, "pptx": true, "ipynb": true,
	"mp4": true, "mov": true, "webm": true, "mp3": true, "wav": true, "zip": true, "patch": true,
	"astro": true, "hs": true, "tmpl": true,
	"json": true, "jsonc": true, "jsonl": true, "yaml": true, "yml": true, "toml": true,
	"xml": true, "ini": true, "cfg": true, "conf": true, "env": true,
	"mod": true, "sum": true, "lock": true, "tf": true, "tfvars": true, "hcl": true,
	"nix": true, "mk": true, "gradle": true, "plist": true, "log": true,
}

// wellKnownFilenames are extensionless (or dotfile) names recognized even as bare filenames.
var wellKnownFilenames = map[string]string{
	"Makefile":      "makefile",
	"GNUmakefile":   "makefile",
	"Dockerfile":    "dockerfile",
	"Containerfile": "dockerfile",
	"Justfile":      "justfile",
	"Procfile":      "procfile",
	"Gemfile":       "ruby",
	"Rakefile":      "ruby",
	"Brewfile":      "ruby",
	"Vagrantfile":   "ruby",
	"Jenkinsfile":   "groovy",
	"Tiltfile":      "starlark",
	"Earthfile":     "dockerfile",
	".env":          "env",
	".env.local":    "env",
	".gitignore":    "gitignore",
	".dockerignore": "dockerignore",
	".editorconfig": "ini",
}

// absFSRoots are absolute path roots accepted even when the leaf has no extension.
var absFSRoots = []string{
	"/Users/", "/home/", "/tmp/", "/var/", "/etc/", "/opt/", "/usr/", "/private/", "/Volumes/",
}

// reStatusBar matches a line that is nothing but a status bar of an agent tool: the context
// meter between rules ("──── ctx 47% ──"), or the editor mode ("-- INSERT --"). A line with
// other words stays, even when it names the meter.
var reStatusBar = regexp.MustCompile(`(?i)^[\s\x{2500}-\x{257F}\-=_|·•]*ctx:?\s*\d+\s*%[\s\x{2500}-\x{257F}\-=_|·•]*$|^--\s*(insert|normal|visual|replace)\s*--$`)

// chromeFragments identify interactive TUI footer/status chrome lines that carry no
// conversational or artifact value.
var chromeFragments = []string{
	"? for shortcuts",
	"shift+tab to cycle",
	"esc to interrupt",
	"esc to cancel",
	"ctrl+c again to exit",
	"ctrl+c to exit",
	"ctrl+o to expand",
	"accept edits on",
	"bypass permissions on",
	"auto-compact",
	"context left",
	"context remaining",
}

// StripANSI removes ANSI/VT100 CSI, OSC, DCS, and ESC control sequences and resolves
// carriage-return line overwrites (such as progress bars).
func StripANSI(s string) string {
	if s == "" {
		return ""
	}
	s = reANSIOSC.ReplaceAllString(s, "")
	s = reANSIDCS.ReplaceAllString(s, "")
	s = reANSICSI.ReplaceAllString(s, "")
	s = reANSI2.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if strings.ContainsRune(s, '\r') {
		lines := strings.Split(s, "\n")
		for i, line := range lines {
			if strings.ContainsRune(line, '\r') {
				parts := strings.Split(line, "\r")
				chosen := ""
				for j := len(parts) - 1; j >= 0; j-- {
					if strings.TrimSpace(parts[j]) != "" {
						chosen = parts[j]
						break
					}
				}
				lines[i] = chosen
			}
		}
		s = strings.Join(lines, "\n")
	}
	return s
}

// CleanTerminalCapture strips ANSI escapes, box-drawing dividers, shell/TUI prompt chrome,
// spinner-only lines, and empty padding, then returns up to maxLines of meaningful content.
// Returns "" if the snapshot contains only prompt/chrome noise.
func CleanTerminalCapture(raw string, maxLines int) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	cleaned := StripANSI(raw)
	rawLines := strings.Split(cleaned, "\n")

	kept := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		t := strings.TrimSpace(line)
		if t == "" || isTerminalChromeLine(t) {
			continue
		}
		kept = append(kept, t)
	}
	if len(kept) == 0 {
		return ""
	}
	if maxLines > 0 && len(kept) > maxLines {
		kept = kept[len(kept)-maxLines:]
	}
	return strings.Join(kept, "\n")
}

// WithoutChrome is a text that was read from a screen without the lines of the agent tool
// itself (rules, status bars, key hints, prompts). Every other line stays as it is, with
// its indent, and the blank lines between them stay too.
func WithoutChrome(raw string) string {
	var kept []string
	for _, line := range strings.Split(StripANSI(raw), "\n") {
		if t := strings.TrimSpace(line); t == "" || !isTerminalChromeLine(t) {
			kept = append(kept, strings.TrimRight(line, " \t\r"))
		}
	}
	return strings.Trim(strings.Join(kept, "\n"), "\n")
}

func isTerminalChromeLine(t string) bool {
	if t == "" {
		return true
	}
	if isDividerOrBoxLine(t) {
		return true
	}
	lower := strings.ToLower(t)
	for _, frag := range chromeFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	if reShellPrompt.MatchString(t) {
		return true
	}
	if reProgressLine.MatchString(t) || reStatusBar.MatchString(t) {
		return true
	}
	if len(t) <= 64 && reSpinnerLine.MatchString(t) {
		return true
	}
	return false
}

func isDividerOrBoxLine(t string) bool {
	hasBox := false
	for _, r := range t {
		if unicode.IsSpace(r) {
			continue
		}
		switch {
		case r >= 0x2500 && r <= 0x257F: // Unicode Box Drawing
			hasBox = true
		case r == '-' || r == '=' || r == '_' || r == '*' || r == '·' || r == '•' || r == '~':
			hasBox = true
		default:
			return false
		}
	}
	return hasBox
}

// cleanURL trims trailing prose punctuation while preserving balanced parentheses
// (e.g. Wikipedia URLs like https://en.wikipedia.org/wiki/Go_(programming_language)).
func cleanURL(raw string) string {
	u := strings.TrimSpace(raw)
	u = strings.TrimLeft(u, "<(\"'`")
	for len(u) > 0 {
		last := u[len(u)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', '"', '\'', '`', '>', '}', '*', '|', '\\':
			u = u[:len(u)-1]
		case ')':
			if strings.Count(u, "(") < strings.Count(u, ")") {
				u = u[:len(u)-1]
			} else {
				return u
			}
		case ']':
			if strings.Count(u, "[") < strings.Count(u, "]") {
				u = u[:len(u)-1]
			} else {
				return u
			}
		default:
			return u
		}
	}
	return u
}

// canonicalPRURL strips /files, /commits, query, or fragment suffixes from a PR URL.
func canonicalPRURL(repo, numStr string) string {
	return "https://github.com/" + repo + "/pull/" + numStr
}

// ExtractPRs returns unique GitHub pull request references found in text.
func ExtractPRs(text string) []ExtractedPR {
	clean := StripANSI(text)
	seen := map[string]bool{}
	var out []ExtractedPR
	for _, m := range rePRURL.FindAllStringSubmatch(clean, -1) {
		repo, numStr := m[1], m[2]
		u := canonicalPRURL(repo, numStr)
		if seen[u] {
			continue
		}
		seen[u] = true
		num, _ := strconv.Atoi(numStr)
		out = append(out, ExtractedPR{URL: u, Repo: repo, Number: num})
	}
	return out
}

// ExtractServices returns unique local dev servers detected from service startup lines.
func ExtractServices(text string) []ExtractedService {
	clean := StripANSI(text)
	seen := map[string]bool{}
	var out []ExtractedService
	for _, m := range reLocalSvc.FindAllStringSubmatch(clean, -1) {
		rawURL := strings.TrimSpace(m[1])
		portStr := m[2]
		if portStr == "" {
			portStr = m[3]
		}
		port, _ := strconv.Atoi(portStr)
		if port <= 0 || port > 65535 {
			continue
		}
		u := rawURL
		if !strings.HasPrefix(strings.ToLower(u), "http://") && !strings.HasPrefix(strings.ToLower(u), "https://") {
			u = "http://localhost:" + strconv.Itoa(port)
		}
		u = cleanURL(u)
		if seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, ExtractedService{URL: u, Port: port})
	}
	return out
}

// ExtractLinks returns unique HTTP/HTTPS links (including query/fragment URLs,
// localhost/port URLs, and markdown links with preserved labels), excluding PR URLs
// and local service startup URLs.
func ExtractLinks(text string) []ExtractedLink {
	clean := StripANSI(text)

	// Exclude local service startup URLs so they stay services, not duplicate links.
	svcURLs := map[string]bool{}
	for _, svc := range ExtractServices(clean) {
		svcURLs[svc.URL] = true
	}

	// Capture markdown link labels first so [Label](url) keeps its human title.
	mdLabels := map[string]string{}
	for _, m := range reMarkdownLn.FindAllStringSubmatch(clean, -1) {
		label := strings.TrimSpace(m[1])
		target := cleanURL(m[2])
		if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
			if label != "" {
				mdLabels[target] = label
			}
		}
	}

	seen := map[string]bool{}
	var out []ExtractedLink
	add := func(raw string) {
		u := cleanURL(raw)
		if u == "" || strings.Contains(u, "…") || rePRURL.MatchString(u) || svcURLs[u] || seen[u] {
			return
		}
		parsed, err := url.Parse(u)
		if err != nil || parsed.Host == "" {
			return
		}
		seen[u] = true
		title := u
		if lbl, ok := mdLabels[u]; ok && lbl != "" {
			title = lbl
		}
		out = append(out, ExtractedLink{URL: u, Title: title})
	}

	for _, rawURL := range reHTTPURL.FindAllString(clean, -1) {
		add(rawURL)
	}

	for _, m := range reWWW.FindAllStringSubmatch(clean, -1) {
		add("https://" + m[1])
	}

	// Standalone localhost:PORT[/path] without explicit scheme (when not already captured).
	masked := reHTTPURL.ReplaceAllString(clean, " ")
	for _, m := range reBareLocal.FindAllStringSubmatch(masked, -1) {
		port, _ := strconv.Atoi(m[2])
		if port <= 0 || port > 65535 {
			continue
		}
		u := "http://" + cleanURL(m[1])
		if svcURLs[u] {
			continue
		}
		add(u)
	}
	return out
}

// ExtractSnippets returns unique fenced code blocks (length >= 8).
func ExtractSnippets(text string) []ExtractedSnippet {
	clean := StripANSI(text)
	seen := map[string]bool{}
	var out []ExtractedSnippet
	for _, m := range reCodeFence.FindAllStringSubmatch(clean, -1) {
		lang := strings.TrimSpace(m[1])
		code := strings.TrimSpace(m[2])
		if len(code) < 8 || seen[code] {
			continue
		}
		seen[code] = true
		firstLine := code
		if nl := strings.IndexByte(firstLine, '\n'); nl > 0 {
			firstLine = firstLine[:nl]
		}
		if len(firstLine) > 60 {
			firstLine = firstLine[:60] + "…"
		}
		if lang == "" {
			lang = "text"
		}
		out = append(out, ExtractedSnippet{
			Language: lang,
			Code:     code,
			Title:    "[" + lang + "] " + firstLine,
		})
	}
	return out
}

// ExtractDocuments returns unique file paths, file:// URIs, relative paths, and bare
// filenames with recognized extensions or well-known build/config filenames, while
// filtering out URLs, emails, version strings, domain names, IPs, floats, and method calls.
func ExtractDocuments(text string) []ExtractedDoc {
	clean := StripANSI(text)
	seen := map[string]int{} // canonical path -> index in out
	var out []ExtractedDoc

	addDoc := func(rawPath, loc, titleOverride string) {
		p := normalizeFilePath(rawPath)
		if p == "" {
			return
		}
		if idx, exists := seen[p]; exists {
			if out[idx].Location == "" && loc != "" {
				out[idx].Location = loc
			}
			return
		}
		format := docFormat(p)
		title := filepath.Base(p)
		if titleOverride != "" {
			title = titleOverride
		}
		seen[p] = len(out)
		out = append(out, ExtractedDoc{
			Path:     p,
			Title:    title,
			Format:   format,
			Location: loc,
		})
	}

	// 1. file:// URIs (decode percent escapes, peel #L10-L20 fragment or :line:col)
	for _, m := range reFileURI.FindAllStringSubmatch(clean, -1) {
		raw := cleanTrailingPathPunct(m[1])
		loc := ""
		if hashIdx := strings.IndexByte(raw, '#'); hashIdx >= 0 {
			loc = raw[hashIdx+1:]
			raw = raw[:hashIdx]
		}
		if unesc, err := url.PathUnescape(raw); err == nil {
			raw = unesc
		}
		raw, lineLoc := splitLineCol(raw)
		if lineLoc != "" && loc == "" {
			loc = lineLoc
		}
		if raw != "" && raw != "/" {
			addDoc(raw, loc, "")
		}
	}

	// 2. Markdown local file links: [label](path/to/file.md)
	for _, m := range reMarkdownLn.FindAllStringSubmatch(clean, -1) {
		target := strings.Trim(strings.TrimSpace(m[2]), "<>")
		if strings.Contains(target, "://") || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "mailto:") {
			continue
		}
		loc := ""
		if hashIdx := strings.IndexByte(target, '#'); hashIdx >= 0 {
			loc = target[hashIdx+1:]
			target = target[:hashIdx]
		}
		if plain, err := url.PathUnescape(target); err == nil {
			target = plain
		}
		target, lineLoc := splitLineCol(target)
		if lineLoc != "" && loc == "" {
			loc = lineLoc
		}
		if isValidFilePath(target) || isValidBareFilename(target) {
			addDoc(target, loc, "")
		}
	}

	// Mask out fenced code blocks, URLs (http/https/file), and email addresses so
	// URL paths, code identifiers, and emails are never mis-parsed as files.
	prose := maskNonFileSpans(clean)

	// 2.5. Quoted file paths (supporting spaces, e.g. "/Users/me/My Notes/spec.md" or '~/My Docs/plan.md').
	// Mask matched quoted path spans before scanning unquoted tokens so trailing segments
	// after spaces (like Notes/spec.md) are never emitted as duplicate bogus paths.
	proseBuf := []byte(prose)
	for _, reQ := range []*regexp.Regexp{reQuotedDoublePath, reQuotedSinglePath} {
		for _, m := range reQ.FindAllStringSubmatchIndex(prose, -1) {
			tokStart, tokEnd := m[2], m[3]
			raw := prose[tokStart:tokEnd]
			pathPart, loc, ok := parseQuotedFilePath(raw)
			if !ok {
				continue
			}
			addDoc(pathPart, loc, "")
			qStart, qEnd := tokStart-1, tokEnd+1
			if qStart < 0 {
				qStart = 0
			}
			if qEnd > len(proseBuf) {
				qEnd = len(proseBuf)
			}
			for i := qStart; i < qEnd; i++ {
				proseBuf[i] = ' '
			}
		}
	}
	prose = string(proseBuf)

	// 3. Paths with slashes: /Users/..., ~/..., ./..., ../..., internal/foo/bar.go[:line[:col]]
	for _, m := range rePathToken.FindAllStringSubmatchIndex(prose, -1) {
		tokStart, tokEnd := m[2], m[3]
		if tokEnd < len(prose) && prose[tokEnd] == '(' {
			continue // method or function call
		}
		tok := cleanTrailingPathPunct(prose[tokStart:tokEnd])
		pathPart, loc := splitLineCol(tok)
		if !isValidFilePath(pathPart) {
			continue
		}
		addDoc(pathPart, loc, "")
	}

	// 4. Bare filenames with recognized extensions or well-known build filenames
	//    (mask out slash-bearing path tokens already scanned above so `docs/README.md`
	//    doesn't also emit a duplicate bare `README.md`).
	bareProse := rePathToken.ReplaceAllString(prose, " ")
	for _, m := range reBareFileTok.FindAllStringSubmatchIndex(bareProse, -1) {
		tokStart, tokEnd := m[2], m[3]
		if tokEnd < len(bareProse) && bareProse[tokEnd] == '(' {
			continue // function/method call like foo.go()
		}
		if tokStart > 0 && bareProse[tokStart-1] == '/' {
			continue
		}
		tok := cleanTrailingPathPunct(bareProse[tokStart:tokEnd])
		namePart, loc := splitLineCol(tok)
		if !isValidBareFilename(namePart) {
			continue
		}
		// Skip if a fuller path with the same basename was already extracted in this text.
		if hasPathWithBase(out, namePart) {
			continue
		}
		addDoc(namePart, loc, "")
	}

	return out
}

// ExtractQuestions detects both agent-asked questions (`from_agent`) and explicitly
// marked owner-asked questions (`from_user`), ignoring fenced code blocks and chrome.
func ExtractQuestions(text string) []ExtractedQuestion {
	clean := StripANSI(text)
	// Do not extract questions from inside fenced code blocks.
	prose := reCodeFence.ReplaceAllString(clean, "\n")

	seen := map[string]bool{}
	var out []ExtractedQuestion
	for _, line := range strings.Split(prose, "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) < 6 || len(trimmed) > 240 || isTerminalChromeLine(trimmed) {
			continue
		}
		if reAgentAsk.MatchString(trimmed) {
			if !seen[trimmed] {
				seen[trimmed] = true
				out = append(out, ExtractedQuestion{Text: trimmed, Direction: "from_agent"})
			}
			continue
		}
		if m := reUserAsk.FindStringSubmatch(trimmed); len(m) == 2 {
			q := strings.TrimSpace(m[1])
			if isLikelyUserQuestion(q) && !seen[q] {
				seen[q] = true
				out = append(out, ExtractedQuestion{Text: q, Direction: "from_user"})
			}
		}
	}
	return out
}

func isLikelyUserQuestion(q string) bool {
	if len(q) < 8 || !strings.HasSuffix(q, "?") {
		return false
	}
	// Reject URLs or shell commands that merely contain '?' as a query separator.
	if strings.Contains(q, "://") {
		return false
	}
	fields := strings.Fields(q)
	return len(fields) >= 2
}

func maskNonFileSpans(s string) string {
	masked := reCodeFence.ReplaceAllString(s, " ")
	masked = reMarkdownLn.ReplaceAllString(masked, " ")
	masked = reHTTPURL.ReplaceAllString(masked, " ")
	masked = reWWW.ReplaceAllString(masked, " ")
	masked = reFileURI.ReplaceAllString(masked, " ")
	masked = reEmailToken.ReplaceAllString(masked, " ")
	masked = reDiffHead.ReplaceAllString(masked, "$1$2 $3") // a/ and b/ are no folders
	return masked
}

func cleanTrailingPathPunct(tok string) string {
	tok = strings.TrimSpace(tok)
	tok = strings.TrimLeft(tok, "([{\"'`")
	for len(tok) > 0 {
		last := tok[len(tok)-1]
		switch last {
		case '.', ',', ';', '!', '?', '"', '\'', '`', ')', ']', '}', '>':
			tok = tok[:len(tok)-1]
		case ':':
			tok = tok[:len(tok)-1]
		default:
			return tok
		}
	}
	return tok
}

func splitLineCol(tok string) (string, string) {
	if m := reLineSuffix.FindStringSubmatch(tok); m != nil {
		return m[1], m[2] + m[3]
	}
	return tok, ""
}

func normalizeFilePath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, `\ `, " "))
	p = strings.TrimRight(p, "/")
	if p == "" || p == "." || p == ".." || p == "~" {
		return ""
	}
	return p
}

func parseQuotedFilePath(raw string) (string, string, bool) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", "", false
	}
	if strings.Contains(raw, "://") || strings.ContainsAny(raw, ",;?!*<>|\r\n\t") {
		return "", "", false
	}
	pathPart, loc := splitLineCol(raw)
	if !isValidFilePath(pathPart) {
		return "", "", false
	}
	return pathPart, loc, true
}

func isValidFilePath(p string) bool {
	if p == "" || !strings.ContainsRune(p, '/') {
		return false
	}
	if strings.HasPrefix(p, "//") || strings.Contains(p, "://") {
		return false
	}
	// Reject domain-like paths (e.g. github.com/foo/bar, example.org/a/b.html).
	firstSeg := p
	if idx := strings.IndexByte(p, '/'); idx > 0 {
		firstSeg = p[:idx]
		if isDomainSegment(firstSeg) {
			return false
		}
	}
	base := filepath.Base(p)
	if base == "" || base == "." || base == ".." {
		return false
	}
	if _, ok := wellKnownFilenames[base]; ok {
		return true
	}
	if hasRecognizedExt(base) {
		return true
	}
	// Accept extensionless paths under explicit home/filesystem roots or ./../ prefixes
	// only when they have a meaningful leaf (e.g., ~/proj/bright/bin/tool or /Users/me/README).
	if strings.HasPrefix(p, "~/") {
		rest := strings.TrimPrefix(p, "~/")
		return strings.ContainsRune(rest, '/') || len(rest) >= 3
	}
	for _, root := range absFSRoots {
		if strings.HasPrefix(p, root) {
			rest := strings.TrimPrefix(p, root)
			return rest != "" && strings.ContainsRune(rest, '/')
		}
	}
	return false
}

func isValidBareFilename(name string) bool {
	if name == "" || strings.ContainsRune(name, '/') {
		return false
	}
	if _, ok := wellKnownFilenames[name]; ok {
		return true
	}
	if strings.HasPrefix(strings.ToLower(name), "www.") {
		return false
	}
	if reVersionLike.MatchString(name) || reIPv4Like.MatchString(name) {
		return false
	}
	if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "..") {
		return false
	}
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot == len(name)-1 {
		return false
	}
	stem := name[:dot]
	if !containsAlphaNum(stem) {
		return false
	}
	// Reject pure-digit stems with numeric or short extensions (e.g. "3.14", "1.go" -> wait 1.go is unlikely; reject pure numeric stems unless ext is known doc/media).
	if isAllDigits(stem) {
		return false
	}
	return hasRecognizedExt(name)
}

func hasRecognizedExt(base string) bool {
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 {
		return false
	}
	ext := strings.ToLower(base[dot+1:])
	return recognizedFileExts[ext]
}

func docFormat(p string) string {
	base := filepath.Base(p)
	if fmtName, ok := wellKnownFilenames[base]; ok {
		return fmtName
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(base), "."))
	if ext != "" {
		return ext
	}
	return "file"
}

func isDomainSegment(seg string) bool {
	lower := strings.ToLower(seg)
	for _, tld := range []string{".com", ".org", ".net", ".io", ".dev", ".ai", ".co", ".app", ".gg", ".edu", ".gov", ".xyz", ".cloud", ".uk", ".de", ".jp"} {
		if strings.HasSuffix(lower, tld) && len(lower) > len(tld) {
			return true
		}
	}
	return false
}

func containsAlphaNum(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func hasPathWithBase(docs []ExtractedDoc, bare string) bool {
	for _, d := range docs {
		if strings.ContainsRune(d.Path, '/') && filepath.Base(d.Path) == bare {
			return true
		}
	}
	return false
}

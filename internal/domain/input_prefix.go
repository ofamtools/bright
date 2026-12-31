package domain

import (
	"bufio"
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// InputPrefixKind identifies one universal special input code/prefix.
type InputPrefixKind string

const (
	PrefixPath    InputPrefixKind = "@" // @path / file / attachment autocomplete
	PrefixCommand InputPrefixKind = "/" // /command / saved prompt / slash action
	PrefixSkill   InputPrefixKind = "$" // $skill autocomplete
	PrefixTag     InputPrefixKind = "#" // #tag autocomplete

	// ReplyTagPrefix is the sigil prefix for replying directly to an agent pane (#re:<agent>).
	ReplyTagPrefix = "#re:"
)

// CutReplyPrefixQuery reports whether a '#' tag prefix query targets #re:<agent> autocomplete
// and returns the query portion typed after "re:".
func CutReplyPrefixQuery(query string) (string, bool) {
	if len(query) >= 3 && strings.EqualFold(query[:3], "re:") {
		return query[3:], true
	}
	return "", false
}

// InputPrefixMatch describes an active prefix token strictly before the caret.
type InputPrefixMatch struct {
	Kind      InputPrefixKind // "@", "/", "$", or "#"
	Query     string          // characters typed after the sigil (e.g. "internal/app")
	TokenLen  int             // rune length of sigil + Query to replace before caret
	StartRune int             // rune offset in the full text where the sigil begins
}

// DetectInputPrefix inspects the text strictly before the caret and reports whether
// the cursor sits inside an active universal prefix token (@, /, $, #).
//
// Rules:
//   - The sigil must start at index 0 or immediately after whitespace, so at the start of
//     a line too. After a bracket, a quote or a backtick it is plain text.
//   - The query cannot contain whitespace (so typing space finishes or dismisses the token).
//   - allowSlash disables `/` detection inside `/` search bars where `/` is literal filter text.
//   - `$` followed solely by digits (e.g. `$50`) is treated as currency, not a skill trigger.
//   - `@` mid-word (e.g. `user@example.com`) is ignored.
func DetectInputPrefix(before string, allowSlash bool) (InputPrefixMatch, bool) {
	runes := []rune(before)
	n := len(runes)
	if n == 0 {
		return InputPrefixMatch{}, false
	}
	// Support two-part `/new <noun>` and `#new <noun>` creation triggers so typing `/new `
	// or `#new ` immediately autocompletes every noun in the live registry.
	if m, ok := detectNewNounPrefix(runes, allowSlash); ok {
		return m, true
	}
	// Walk backward to the start of the current whitespace-delimited token.
	start := n
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
	}
	if start >= n {
		return InputPrefixMatch{}, false
	}
	sigil := runes[start]
	var kind InputPrefixKind
	switch sigil {
	case '@':
		kind = PrefixPath
	case '/':
		if !allowSlash {
			return InputPrefixMatch{}, false
		}
		kind = PrefixCommand
	case '$':
		kind = PrefixSkill
	case '#':
		kind = PrefixTag
	default:
		return InputPrefixMatch{}, false
	}
	query := string(runes[start+1:])
	// Avoid hijacking currency like "$100" or "$25.50".
	if kind == PrefixSkill && query != "" && isCurrencyLiteral(query) {
		return InputPrefixMatch{}, false
	}
	// Avoid hijacking double-slash comments ("//") or Unix root paths when query starts with '/'.
	if kind == PrefixCommand && strings.HasPrefix(query, "/") {
		return InputPrefixMatch{}, false
	}
	// Avoid hijacking markdown headings ("##" or "###").
	if kind == PrefixTag && strings.HasPrefix(query, "#") {
		return InputPrefixMatch{}, false
	}
	return InputPrefixMatch{
		Kind:      kind,
		Query:     query,
		TokenLen:  n - start,
		StartRune: start,
	}, true
}

func detectNewNounPrefix(runes []rune, allowSlash bool) (InputPrefixMatch, bool) {
	n := len(runes)
	lineStart := n
	for lineStart > 0 && runes[lineStart-1] != '\n' {
		lineStart--
	}
	start := lineStart
	for start < n && unicode.IsSpace(runes[start]) {
		start++
	}
	if start >= n {
		return InputPrefixMatch{}, false
	}
	sigil := runes[start]
	var kind InputPrefixKind
	switch sigil {
	case '/':
		if !allowSlash {
			return InputPrefixMatch{}, false
		}
		kind = PrefixCommand
	case '#':
		kind = PrefixTag
	default:
		return InputPrefixMatch{}, false
	}
	rest := string(runes[start+1:])
	low := strings.ToLower(rest)
	if !strings.HasPrefix(low, "new ") {
		return InputPrefixMatch{}, false
	}
	arg := rest[len("new "):]
	if strings.ContainsAny(arg, " \t\r\n") {
		return InputPrefixMatch{}, false
	}
	return InputPrefixMatch{
		Kind:      kind,
		Query:     "new " + arg,
		TokenLen:  n - start,
		StartRune: start,
	}, true
}

func isCurrencyLiteral(s string) bool {
	hasDigit := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			hasDigit = true
			continue
		}
		if r == '.' || r == ',' {
			continue
		}
		return false
	}
	return hasDigit
}

// SkillInfo is a value object describing one discovered AI CLI skill.
type SkillInfo struct {
	Name        string
	Description string
	Path        string
	Source      string
}

var (
	skillsCacheMu sync.Mutex
	skillsCache   struct {
		key   string
		at    time.Time
		items []SkillInfo
	}
)

// DiscoverSkills scans standard installed AI skill directories (~/.gemini/skills,
// ~/.claude/skills, ~/.codex/skills, and optional workspace skill folders) and
// returns deduplicated SkillInfo entries sorted by name. Results are cached for 10s.
func DiscoverSkills(workspaceDirs ...string) []SkillInfo {
	key := strings.Join(workspaceDirs, "\x00")
	skillsCacheMu.Lock()
	if skillsCache.key == key && time.Since(skillsCache.at) < 10*time.Second && skillsCache.items != nil {
		out := slices.Clone(skillsCache.items)
		skillsCacheMu.Unlock()
		return out
	}
	skillsCacheMu.Unlock()

	type rootSpec struct {
		dir    string
		source string
	}
	var roots []rootSpec
	for _, wd := range workspaceDirs {
		wd = strings.TrimSpace(wd)
		if wd == "" {
			continue
		}
		roots = append(roots,
			rootSpec{filepath.Join(wd, ".gemini", "skills"), "workspace"},
			rootSpec{filepath.Join(wd, ".claude", "skills"), "workspace"},
			rootSpec{filepath.Join(wd, ".agents", "skills"), "workspace"},
		)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			rootSpec{filepath.Join(home, ".gemini", "skills"), "gemini"},
			rootSpec{filepath.Join(home, ".claude", "skills"), "claude"},
			rootSpec{filepath.Join(home, ".codex", "skills"), "codex"},
			rootSpec{filepath.Join(home, ".agents", "skills"), "agents"},
		)
	}

	seen := map[string]bool{}
	var out []SkillInfo
	for _, root := range roots {
		entries, err := os.ReadDir(root.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			skillDir := filepath.Join(root.dir, ent.Name())
			skillMD := filepath.Join(skillDir, "SKILL.md")
			info, err := os.Stat(skillMD)
			if err != nil || info.IsDir() {
				continue
			}
			name, desc := parseSkillFrontmatter(skillMD)
			if name == "" {
				name = ent.Name()
			}
			low := strings.ToLower(name)
			if seen[low] {
				continue
			}
			seen[low] = true
			out = append(out, SkillInfo{
				Name:        name,
				Description: desc,
				Path:        skillMD,
				Source:      root.source,
			})
		}
	}

	slices.SortFunc(out, func(a, b SkillInfo) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	skillsCacheMu.Lock()
	skillsCache.key = key
	skillsCache.at = time.Now()
	skillsCache.items = slices.Clone(out)
	skillsCacheMu.Unlock()
	return out
}

func parseSkillFrontmatter(path string) (name, desc string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	inFM := false
	lineNum := 0
	for sc.Scan() && lineNum < 40 {
		lineNum++
		line := strings.TrimSpace(sc.Text())
		if lineNum == 1 {
			if line == "---" {
				inFM = true
				continue
			}
			break
		}
		if !inFM {
			break
		}
		if line == "---" {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "name":
			if name == "" {
				name = v
			}
		case "description":
			if desc == "" {
				desc = v
			}
		}
	}
	return name, desc
}

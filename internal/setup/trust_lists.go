package setup

import (
	"bytes"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

var (
	errNotReadable = errors.New("the file cannot be read as what it should be, so nothing was written")
	errOtherForm   = errors.New("the file says it in a form that Mabuchii does not know, so nothing was written")
	errSaysNo      = errors.New("the program's own list says that this folder is not trusted; that stays")
)

// trustList is the list of trusted folders of one program: a text that these functions read and
// change. They change one entry and leave every other byte.
type trustList interface {
	program() string // the ID of its harness
	binary() string
	// file is where the program keeps the list when it runs with this environment, or "".
	file(env []string) string
	// lock is a folder that the program makes while it writes the file, or "".
	lock(file string) string
	trusts(src []byte, folder string) (yes bool, err error)
	// covers reports whether the program trusts a folder, also because of one above it.
	covers(src []byte, folder, home string) (bool, error)
	add(src []byte, folder string) (next []byte, before string, err error)
	// takeOff undoes add. It leaves the text as it is when the folder is not trusted in it.
	takeOff(src []byte, folder, before string) ([]byte, error)
}

func trustLists() []trustList { return []trustList{claudeTrust{}, codexTrust{}, agyTrust{}} }

func envValue(env []string, name string) string {
	for _, kv := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(kv, name+"="); ok {
			return value
		}
	}
	return ""
}

// inFolder is a file in the folder that a variable names, or else in one under the home folder.
func inFolder(env []string, variable, usual, name string) string {
	dir := ""
	if variable != "" {
		dir = envValue(env, variable)
	}
	if home := envValue(env, "HOME"); dir == "" && home != "" {
		dir = filepath.Join(home, usual)
	}
	if !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, name)
}

// claudeTrust: projects."/folder".hasTrustDialogAccepted in .claude.json.
type claudeTrust struct{}

const claudeTrusted = "hasTrustDialogAccepted"

func (claudeTrust) program() string { return "claude" }
func (claudeTrust) binary() string  { return "claude" }

func (claudeTrust) file(env []string) string {
	// An older file counts more, as long as it is there with something in it.
	if old := inFolder(env, "CLAUDE_CONFIG_DIR", ".claude", ".config.json"); old != "" && !isEmptyFile(old) {
		return old
	}
	return inFolder(env, "CLAUDE_CONFIG_DIR", "", ".claude.json")
}

func (claudeTrust) lock(file string) string { return file + ".lock" }

// entry is the place of a folder in the text. Each is nil when it is not there.
func (claudeTrust) entry(src []byte, folder string) (projects, entry, answer *jsonNode, err error) {
	root, ok := parseJSON(src)
	if !ok || !root.isObject() {
		return nil, nil, nil, errNotReadable
	}
	if projects, _ = root.get("projects"); projects == nil {
		return nil, nil, nil, nil
	}
	if !projects.isObject() {
		return nil, nil, nil, errOtherForm
	}
	if entry, _ = projects.get(folder); entry == nil {
		return projects, nil, nil, nil
	}
	if !entry.isObject() {
		return nil, nil, nil, errOtherForm
	}
	answer, _ = entry.get(claudeTrusted)
	return projects, entry, answer, nil
}

func (l claudeTrust) trusts(src []byte, folder string) (yes bool, err error) {
	_, _, answer, err := l.entry(src, folder)
	return err == nil && answer.decode(src, &yes) && yes, err
}

// covers looks above the folder too, but not at the home folder or above it: Claude Code keeps
// trust in the home folder for one session only.
func (l claudeTrust) covers(src []byte, folder, home string) (bool, error) {
	for dir := folder; dir != filepath.Dir(dir) && !within(home, dir); dir = filepath.Dir(dir) {
		if yes, err := l.trusts(src, dir); yes || err != nil {
			return yes, err
		}
	}
	return false, nil
}

// within reports whether a folder is dir or lies in it.
func within(folder, dir string) bool {
	return folder == dir || strings.HasPrefix(folder, strings.TrimSuffix(dir, "/")+"/")
}

func (l claudeTrust) add(src []byte, folder string) ([]byte, string, error) {
	projects, entry, answer, err := l.entry(src, folder)
	if err != nil || projects == nil {
		return nil, "", cmpErr(err, errOtherForm)
	}
	root, _ := parseJSON(src)
	unit, said := root.indentUnit(src), true
	switch {
	case entry == nil:
		return projects.appendChild(src, unit, folder, map[string]any{claudeTrusted: true}), domain.TrustNoEntry, nil
	case answer == nil:
		return entry.appendChild(src, unit, claudeTrusted, true), domain.TrustNoAnswer, nil
	case !answer.decode(src, &said) || said:
		return nil, "", errOtherForm
	}
	return answer.replace(src, unit, true), domain.TrustNotYet, nil
}

func (l claudeTrust) takeOff(src []byte, folder, before string) ([]byte, error) {
	if yes, err := l.trusts(src, folder); !yes || err != nil {
		return src, err
	}
	_, entry, answer, _ := l.entry(src, folder)
	if before == domain.TrustNotYet {
		return answer.replace(src, "", false), nil
	}
	_, at := entry.get(claudeTrusted)
	src = entry.removeChild(src, at)
	projects, entry, _, err := l.entry(src, folder)
	if err != nil || before != domain.TrustNoEntry || len(entry.items()) > 0 {
		return src, err // the program noted more there since
	}
	_, at = projects.get(folder)
	return projects.removeChild(src, at), nil
}

// agyTrust: the list trustedWorkspaces in settings.json. Only the exact folder counts.
type agyTrust struct{}

func (agyTrust) program() string { return "antigravity" }
func (agyTrust) binary() string  { return "agy" }
func (agyTrust) file(env []string) string {
	return inFolder(env, "", ".gemini/antigravity-cli", "settings.json")
}
func (agyTrust) lock(string) string { return "" }

func (agyTrust) list(src []byte) (*jsonNode, error) {
	root, ok := parseJSON(src)
	if !ok || !root.isObject() {
		return nil, errNotReadable
	}
	list, _ := root.get("trustedWorkspaces")
	if list != nil && !list.isList() {
		return nil, errOtherForm
	}
	return list, nil
}

func (l agyTrust) at(src []byte, folder string) (list *jsonNode, at int, err error) {
	if list, err = l.list(src); err != nil || list == nil {
		return nil, -1, err
	}
	for i, n := range slices.Backward(list.items()) {
		var have string
		if n.decode(src, &have) && have == folder {
			return list, i, nil
		}
	}
	return list, -1, nil
}

func (l agyTrust) trusts(src []byte, folder string) (bool, error) {
	_, at, err := l.at(src, folder)
	return at >= 0, err
}

func (l agyTrust) covers(src []byte, folder, _ string) (bool, error) { return l.trusts(src, folder) }

func (l agyTrust) add(src []byte, folder string) ([]byte, string, error) {
	list, err := l.list(src)
	if err != nil || list == nil {
		return nil, "", cmpErr(err, errOtherForm)
	}
	root, _ := parseJSON(src)
	return list.appendChild(src, root.indentUnit(src), "", folder), domain.TrustNoEntry, nil
}

func (l agyTrust) takeOff(src []byte, folder, _ string) ([]byte, error) {
	list, at, err := l.at(src, folder)
	if err != nil || at < 0 {
		return src, err
	}
	return list.removeChild(src, at), nil
}

// codexTrust: [projects."/folder"] with trust_level = "trusted" in config.toml.
type codexTrust struct{}

const codexLevel = "trust_level"

func (codexTrust) program() string { return "codex" }
func (codexTrust) binary() string  { return "codex" }
func (codexTrust) file(env []string) string {
	return inFolder(env, "CODEX_HOME", ".codex", "config.toml")
}
func (codexTrust) lock(string) string { return "" }

// entry is the header and the answer of a folder, as places in parts, or -1.
func (codexTrust) entry(src []byte, folder string) (parts []tomlPart, header, answer int, err error) {
	parts, ok := parseTOML(src)
	if !ok {
		return nil, -1, -1, errNotReadable
	}
	header, answer = -1, -1
	for i, p := range parts {
		switch {
		case p.isHeader() && p.isList() && p.is("projects"), !p.isHeader() && p.is("projects"), !p.isHeader() && p.is("projects", folder):
			return nil, -1, -1, errOtherForm
		case p.isHeader() && p.is("projects", folder):
			if p.isList() || header >= 0 {
				return nil, -1, -1, errOtherForm
			}
			header = i
		case !p.isHeader() && p.is("projects", folder, codexLevel):
			if answer >= 0 {
				return nil, -1, -1, errOtherForm
			}
			answer = i
		}
	}
	return parts, header, answer, nil
}

func (l codexTrust) trusts(src []byte, folder string) (bool, error) {
	parts, _, answer, err := l.entry(src, folder)
	if err != nil || answer < 0 {
		return false, err
	}
	level, ok := parts[answer].text()
	return ok && level == "trusted", nil
}

func (l codexTrust) covers(src []byte, folder, _ string) (bool, error) { return l.trusts(src, folder) }

func (l codexTrust) add(src []byte, folder string) ([]byte, string, error) {
	parts, header, answer, err := l.entry(src, folder)
	if err != nil {
		return nil, "", err
	}
	if answer >= 0 {
		return nil, "", errSaysNo
	}
	for _, p := range parts { // a table that dotted keys made cannot be opened again
		if !p.isHeader() && p.under("projects") && (p.names()[0] == "projects" || p.under("projects", folder) && header < 0) {
			return nil, "", errOtherForm
		}
	}
	newline := newlineOf(src)
	line := codexLevel + ` = "trusted"` + newline
	at, before := len(src), domain.TrustNoEntry
	if header >= 0 {
		at, before = parts[header].ends(), domain.TrustNoAnswer
	} else {
		line = `[projects.` + render(folder, "", "", "") + `]` + newline + line
	}
	if at > 0 && src[at-1] != '\n' {
		line = newline + line
	}
	if header < 0 && len(src) > 0 {
		line = newline + line // an empty line between
	}
	return splice(src, at, at, line), before, nil
}

func (l codexTrust) takeOff(src []byte, folder, before string) ([]byte, error) {
	if yes, err := l.trusts(src, folder); !yes || err != nil {
		return src, err
	}
	parts, header, answer, _ := l.entry(src, folder)
	from, to := parts[answer].begins(), parts[answer].ends()
	alone := answer == header+1 && header >= 0 && parts[header].ends() == from && (answer+1 == len(parts) || parts[answer+1].isHeader())
	if before == domain.TrustNoEntry && alone {
		from = parts[header].begins()
		empty := newlineOf(src)
		if above := src[:from]; bytes.HasSuffix(above, []byte("\n"+empty)) {
			from -= len(empty)
		}
	}
	return splice(src, from, to, ""), nil
}

func cmpErr(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

package setup

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"ofam.dev/o-agentkit/harnesses"
)

// SettingHooks turns the installation of agent hooks by setup on or off.
const SettingHooks = "agent.hooks"

// The states of Mabuchii's hooks in one tool.
const (
	HooksInstalled  = "installed"
	HooksMissing    = "missing"
	HooksOutdated   = "outdated"
	HooksNotPresent = "not present"
	HooksRefused    = "refused"
)

// HookReport is the state of Mabuchii's hooks in one agent tool.
type HookReport struct {
	Tool    string `json:"tool"`
	File    string `json:"file"`
	State   string `json:"state"`
	Changed bool   `json:"changed,omitempty"`
	Note    string `json:"note,omitempty"`
	Backup  string `json:"backup,omitempty"`
}

// hookTool is where and how a tool keeps its hooks.
type hookTool struct {
	name    string
	cli     string
	file    string // under the home directory
	timeout int    // in the unit of the tool
	events  []string
	named   bool // Antigravity: one object per owner, not groups in a shared "hooks"
}

var hookTools = func() []hookTool {
	var out []hookTool
	for _, h := range harnesses.All() {
		if h.Hooks != nil {
			events := slices.Clone(h.Hooks.Events)
			if !h.Hooks.Named && !slices.Contains(events, "SessionStart") {
				events = append(events, "SessionStart")
			}
			out = append(out, hookTool{name: h.ID, cli: h.Binary, file: h.Hooks.File, timeout: h.Hooks.Timeout, events: events, named: h.Hooks.Named})
		}
	}
	return out
}()

// hookOwner is Mabuchii's own key in the hooks file of Antigravity.
const (
	hookOwner       = "mabuchii"
	legacyHookOwner = "bright"
)

type hookHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type hookGroup struct {
	Hooks []hookHandler `json:"hooks"`
}

type namedHooks struct {
	PreInvocation []hookHandler `json:"PreInvocation"`
	Stop          []hookHandler `json:"Stop"`
}

var ownHook = regexp.MustCompile(`(?:^|[/'"\s])(?:mabu|mab|mabuchii|bright)[\w.-]*['"]? hook (?:claude|codex|gemini|antigravity|omp|pi)\b`)

func (t hookTool) handler(bin string) hookHandler {
	command := shellQuote(bin) + " hook " + t.name
	if t.named {
		command += `; printf '{}\n'` // Antigravity wants a JSON object from every hook
	}
	return hookHandler{Type: "command", Command: command, Timeout: t.timeout}
}

func (t hookTool) path(home string) string { return filepath.Join(home, filepath.FromSlash(t.file)) }

func (t hookTool) present(home string) bool {
	path := t.path(home)
	if _, err := os.Lstat(path); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return false
	}
	_, err := exec.LookPath(t.cli)
	return err == nil
}

func shellQuote(s string) string {
	if strings.IndexFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("/._-+", r)
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// spec names all that setup writes for the tool.
func (t hookTool) spec() string {
	return fmt.Sprintf("|%s %v %v", t.file, t.handler("mabu"), t.events)
}

// hooksHash changes when the hooks that setup would write change.
func hooksHash(opts Options) string {
	raw, _ := json.Marshal([]any{ContentHash(), opts.SkipHooks, opts.hookBin, "agy-auto", hookOwner})
	for _, t := range hookTools {
		raw = append(raw, t.spec()...)
	}
	for _, t := range extHookTools {
		raw = append(raw, t.spec()...)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// installedMabuchii is the path of the installed mabu/mab/mabuchii/bright that this process runs from, or "".
// A build in a worktree or a temporary directory must not end up in the settings of tools.
func installedMabuchii(home string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	self, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	places := []string{filepath.Join(home, "bin"), filepath.Join(home, ".local", "bin"), filepath.Join(home, "go", "bin"), "/opt/homebrew/bin", "/usr/local/bin"}
	for _, name := range []string{"mabu", "mab", "mabuchii", "bright"} {
		for _, dir := range places {
			path := filepath.Join(dir, name)
			if st, err := os.Stat(path); err == nil && os.SameFile(st, self) {
				return path
			}
		}
	}
	return ""
}

// syncHooks installs the hooks of every present tool and says per tool what happened.
func syncHooks(opts Options) []HookReport {
	var out []HookReport
	for _, t := range hookTools {
		out = append(out, t.sync(opts))
	}
	for _, t := range extHookTools {
		out = append(out, t.sync(opts))
	}
	return out
}

func hooksStatus(opts Options) []HookReport {
	var out []HookReport
	for _, t := range hookTools {
		out = append(out, t.status(opts))
	}
	for _, t := range extHookTools {
		out = append(out, t.status(opts))
	}
	return out
}

func purgeHooks(opts Options) []HookReport {
	var out []HookReport
	for _, t := range hookTools {
		out = append(out, t.purge(opts))
	}
	for _, t := range extHookTools {
		out = append(out, t.purge(opts))
	}
	return out
}

// sync writes the hooks into the settings of the tool. A file that it cannot read well is
// left as it is.
func (t hookTool) sync(opts Options) HookReport {
	rep := t.status(opts)
	refused := func(why string) HookReport {
		rep.State, rep.Note = HooksRefused, why
		return rep
	}
	wanted := rep.State == HooksOutdated || rep.State == HooksMissing
	if !wanted || opts.SkipHooks {
		return rep
	}
	if opts.hookBin == "" {
		rep.Note = "this is not the installed mabu; run setup with the installed one"
		return rep
	}
	src, _ := os.ReadFile(rep.File)
	next, ok := t.install(src, t.handler(opts.hookBin))
	if !ok {
		return refused("its hooks are not in the expected form; nothing was changed")
	}
	backup, err := replaceFile(rep.File, src, next, true)
	if err != nil {
		return refused(err.Error())
	}
	rep = t.status(opts)
	rep.Changed, rep.Backup = true, backup
	return rep
}

func (t hookTool) purge(opts Options) HookReport {
	rep := HookReport{Tool: t.name, File: t.path(opts.HomeDir), State: HooksMissing}
	if !t.present(opts.HomeDir) {
		rep.State = HooksNotPresent
	}
	src, err := os.ReadFile(rep.File)
	if err != nil {
		return rep
	}
	next, removed, ok := t.remove(src)
	if !ok {
		rep.State, rep.Note = HooksRefused, "it is not valid JSON; nothing was changed"
		return rep
	}
	if removed {
		err = t.giveBack(rep.File, src, next)
		if rep.Changed = err == nil; err != nil {
			rep.State, rep.Note = HooksRefused, err.Error()
		}
	}
	return rep
}

// giveBack writes a file without Mabuchii's hooks. When nothing else changed since the first
// installation, that is the file as it was, and the backup is not needed any more.
func (t hookTool) giveBack(path string, src, next []byte) error {
	backups := backupsOf(path)
	if len(backups) == 0 && string(bytes.TrimSpace(next)) == "{}" {
		return os.Remove(path) // setup made it
	}
	same := ""
	for _, b := range backups {
		if old, err := os.ReadFile(b); err == nil && t.essence(old) == t.essence(next) {
			next, same = old, b
			break
		}
	}
	if _, err := replaceFile(path, src, next, false); err != nil {
		return err
	}
	if same != "" {
		_ = os.Remove(same)
	}
	return nil
}

// essence is a settings text without white space and without empty lists of hooks.
func (t hookTool) essence(src []byte) string {
	if len(bytes.TrimSpace(src)) == 0 {
		return "{}"
	}
	for !t.named {
		root, ok := parseJSON(src)
		if !ok {
			break
		}
		hooks, at := root.get("hooks")
		if hooks == nil {
			break
		}
		if len(hooks.items()) == 0 {
			src = root.removeChild(src, at)
			break
		}
		empty := slices.IndexFunc(hooks.items(), func(n *jsonNode) bool { return n.isList() && len(n.items()) == 0 })
		if empty < 0 {
			break
		}
		src = hooks.removeChild(src, empty)
	}
	var b bytes.Buffer
	_ = json.Compact(&b, src)
	return b.String()
}

func (t hookTool) status(opts Options) HookReport {
	rep := HookReport{Tool: t.name, File: t.path(opts.HomeDir), State: HooksMissing}
	if !t.present(opts.HomeDir) {
		rep.State = HooksNotPresent
		return rep
	}
	src, err := os.ReadFile(rep.File)
	if err != nil && !os.IsNotExist(err) {
		rep.State, rep.Note = HooksRefused, err.Error()
		return rep
	}
	if len(bytes.TrimSpace(src)) > 0 {
		root, ok := parseJSON(src)
		if !ok || !root.isObject() {
			rep.State, rep.Note = HooksRefused, "it is not a valid JSON object; repair it and run setup again"
			return rep
		}
		found := t.own(src, root)
		// Without the path of the installed mabu, any path is right.
		current := len(found) == len(t.events)
		if t.named {
			if legacy, _ := root.get(legacyHookOwner); legacy != nil {
				current = false
			}
		}
		for _, h := range found {
			want := t.handler(cmp.Or(opts.hookBin, "mabu"))
			if opts.hookBin == "" {
				want.Command = h.handler.Command
			}
			current = current && h.handler == want && slices.Contains(t.events, h.event)
		}
		switch {
		case len(found) > 0 && current:
			rep.State = HooksInstalled
		case len(found) > 0:
			rep.State = HooksOutdated
		}
		if t.name == "codex" && len(found) > 0 && !codexKnows(opts.HomeDir, rep.File, found) {
			rep.Note = "Codex skips them until you approve: run /hooks in Codex and trust Mabuchii's hooks"
		}
	}
	switch {
	case rep.State != HooksMissing:
	case opts.SkipHooks:
		rep.Note = "turned off by the setting " + SettingHooks
	}
	return rep
}

// ownHandler is one of Mabuchii's hooks in a file: its event and its place.
type ownHandler struct {
	event        string
	group, index int
	node         *jsonNode
	handler      hookHandler
}

// own finds Mabuchii's hooks in a settings file (including legacy bright hooks).
func (t hookTool) own(src []byte, root *jsonNode) []ownHandler {
	var out []ownHandler
	collect := func(event string, group int, list *jsonNode) {
		if !list.isList() {
			return
		}
		for i, n := range list.items() {
			var h hookHandler
			if n.isObject() && n.decode(src, &h) && ownHook.MatchString(h.Command) {
				out = append(out, ownHandler{event: event, group: group, index: i, node: n, handler: h})
			}
		}
	}
	if t.named {
		for _, owner := range []string{hookOwner, legacyHookOwner} {
			mine, _ := root.get(owner)
			if mine.isObject() {
				for i, event := range mine.names() {
					collect(event, 0, mine.items()[i])
				}
			}
		}
		return out
	}
	hooks, _ := root.get("hooks")
	if !hooks.isObject() {
		return nil
	}
	for i, event := range hooks.names() {
		if !hooks.items()[i].isList() {
			continue
		}
		for g, group := range hooks.items()[i].items() {
			list, _ := group.get("hooks")
			collect(event, g, list)
		}
	}
	return out
}

// install returns src with Mabuchii's hooks in it. New ones go to the end of the list of
// their event: Codex knows the approved hooks of other tools by their place in the list.
func (t hookTool) install(src []byte, want hookHandler) ([]byte, bool) {
	if len(bytes.TrimSpace(src)) == 0 {
		src = []byte("{}\n")
	}
	root, ok := parseJSON(src)
	if !ok || !root.isObject() {
		return nil, false
	}
	if t.named {
		if legacy, at := root.get(legacyHookOwner); legacy != nil {
			src = root.removeChild(src, at)
			root, ok = parseJSON(src)
			if !ok || !root.isObject() {
				return nil, false
			}
		}
		value := namedHooks{PreInvocation: []hookHandler{want}, Stop: []hookHandler{want}}
		if mine, _ := root.get(hookOwner); mine != nil {
			return mine.replace(src, root.indentUnit(src), value), true
		}
		return root.appendChild(src, root.indentUnit(src), hookOwner, value), true
	}

	// Hooks of an older version: change them where they are, and drop what is not used now.
	seen := map[string]bool{}
	for at := 0; ; {
		root, _ = parseJSON(src)
		found := t.own(src, root)
		if at >= len(found) {
			break
		}
		h := found[at]
		if seen[h.event] || !slices.Contains(t.events, h.event) {
			src = t.drop(src, root, h)
			continue
		}
		seen[h.event] = true
		if h.handler != want {
			src = h.node.replace(src, root.indentUnit(src), want)
		}
		at++
	}

	for _, event := range t.events {
		if seen[event] {
			continue
		}
		group := hookGroup{Hooks: []hookHandler{want}}
		root, _ = parseJSON(src)
		hooks, _ := root.get("hooks")
		if hooks == nil {
			src = root.appendChild(src, root.indentUnit(src), "hooks", map[string][]hookGroup{event: {group}})
			continue
		}
		if !hooks.isObject() {
			return nil, false
		}
		list, _ := hooks.get(event)
		switch {
		case list == nil:
			src = hooks.appendChild(src, root.indentUnit(src), event, []hookGroup{group})
		case !list.isList():
			return nil, false
		default:
			src = list.appendChild(src, root.indentUnit(src), "", group)
		}
	}
	return src, json.Valid(src)
}

// remove returns src without Mabuchii's hooks, and without the lists that only held them.
func (t hookTool) remove(src []byte) (next []byte, removed, ok bool) {
	root, ok := parseJSON(src)
	if !ok {
		return src, false, len(bytes.TrimSpace(src)) == 0
	}
	if t.named {
		for _, owner := range []string{hookOwner, legacyHookOwner} {
			if mine, at := root.get(owner); mine != nil {
				src, removed = root.removeChild(src, at), true
				root, _ = parseJSON(src)
			}
		}
		return src, removed, true
	}
	for {
		found := t.own(src, root)
		if len(found) == 0 {
			return src, removed, true
		}
		src, removed = t.drop(src, root, found[len(found)-1]), true
		root, _ = parseJSON(src)
	}
}

// drop takes out one hook, and what is empty without it.
func (t hookTool) drop(src []byte, root *jsonNode, h ownHandler) []byte {
	hooks, hooksAt := root.get("hooks")
	eventAt := slices.IndexFunc(hooks.items(), func(n *jsonNode) bool { return n.holds(h.node) })
	groups := hooks.items()[eventAt]
	list, _ := groups.items()[h.group].get("hooks")
	switch {
	case len(list.items()) > 1:
		return list.removeChild(src, h.index)
	case len(groups.items()) > 1:
		return groups.removeChild(src, h.group)
	case len(hooks.items()) > 1:
		return hooks.removeChild(src, eventAt)
	}
	return root.removeChild(src, hooksAt)
}

// codexKnows reports whether Codex has a trust entry for every one of the hooks. It keeps
// them by file, event and place. The entries are the person's to give; this only reads.
func codexKnows(home, file string, found []ownHandler) bool {
	raw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		return false
	}
	for _, h := range found {
		key := fmt.Sprintf("%s:%s:%d:%d", file, snake(h.event), h.group, h.index)
		if !bytes.Contains(raw, []byte(key+`"`)) && !bytes.Contains(raw, []byte(key+`'`)) {
			return false
		}
	}
	return true
}

func snake(name string) string {
	var b strings.Builder
	for i, r := range name {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func backupsOf(path string) []string {
	all, _ := os.ReadDir(filepath.Dir(path))
	base := filepath.Base(path)
	var out []string
	for _, e := range all {
		if strings.HasPrefix(e.Name(), base+".mabuchii-backup-") || strings.HasPrefix(e.Name(), base+".bright-backup-") {
			out = append(out, filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
	return out
}

var errFileChanged = errors.New("the file changed while setup was at work; run setup again")

// replaceFile writes next in place of was, in one step, keeping the mode of the file and a
// link to it. It gives up when somebody else changed the file in the meantime.
func replaceFile(path string, was, next []byte, keep bool) (backup string, err error) {
	target, mode := path, os.FileMode(0o600)
	existed := false
	if _, err := os.Lstat(path); err == nil {
		if target, err = filepath.EvalSymlinks(path); err != nil {
			return "", err
		}
		st, err := os.Stat(target)
		if err != nil {
			return "", err
		}
		existed, mode = true, st.Mode().Perm()
	}
	if existed && keep && len(backupsOf(path)) == 0 {
		backup = path + ".mabuchii-backup-" + time.Now().Format("20060102-150405")
		if err := writeSynced(backup, was, mode); err != nil {
			return "", err
		}
	}
	return backup, putInPlace(target, next, mode, func() error {
		if now, err := os.ReadFile(target); existed && (err != nil || !bytes.Equal(now, was)) {
			return errFileChanged
		}
		return nil
	})
}

// replaceExisting is replaceFile for a file that must be there: one that is gone, or that cannot
// be read any more, stays as it is and gives the error.
func replaceExisting(path string, was, next []byte) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(target)
	if err != nil {
		return err
	}
	return putInPlace(target, next, st.Mode().Perm(), func() error {
		now, err := os.ReadFile(target)
		if err == nil && !bytes.Equal(now, was) {
			err = errFileChanged
		}
		return err
	})
}

// putInPlace writes a file beside the target and renames it, if check still agrees right before.
func putInPlace(target string, data []byte, mode os.FileMode, check func() error) error {
	tmp := fmt.Sprintf("%s.mabuchii-tmp-%d", target, os.Getpid())
	err := writeSynced(tmp, data, mode)
	if err == nil {
		err = check()
	}
	if err == nil {
		err = os.Rename(tmp, target)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func writeSynced(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return cmp.Or(err, f.Chmod(mode), f.Sync(), f.Close())
}

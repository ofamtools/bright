package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ofamtools/o-mdweb"
	"github.com/ofamtools/o-mdweb/webauth"
	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/dispatch/cleanup"
	dispatchstage "ofam.dev/mabuchii/internal/dispatch/stagelog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pickerhub"
	"ofam.dev/mabuchii/internal/web/webshare"
	"ofam.dev/mabuchii/internal/workers"
)

type actionHandlerFunc func(d *Dispatcher, ctx context.Context, actionID string, args map[string]any) (Result, error)

// Made here and not in an init: Go runs the inits by file name, and several files add to it.
var routedActions = map[string]actionHandlerFunc{}

func init() {
	add := func(fn actionHandlerFunc, ids ...string) {
		for _, id := range ids {
			routedActions[id] = fn
		}
	}
	add((*Dispatcher).dispatchDotAction, "dot.list", "dot.next", "dot.prev", "dot.open", "dot.clear", "dot.cycle_style")
	add((*Dispatcher).dispatchMessageAction, "message.send", "message.list", "message.approve", "message.wait", "message.drop", "message.edit", "message.move", "message.let_through")
	add((*Dispatcher).dispatchProviderUsageAction, "usage.refresh", "usage.summary", "integration.check")
	add((*Dispatcher).dispatchExtensionAction, "extension.discover", "extension.run", "cli_action.run")
	add((*Dispatcher).DispatchLaneVerb, "lane.create", "lane.sublane", "lane.claim", "lane.status", "lane.attach", "lane.archive_finished")
	add((*Dispatcher).dispatchCleanupAction, "pane.stop_idle", "task.consolidate_whitespace", "checklist.consolidate_whitespace")
	add((*Dispatcher).dispatchCoordination, "coordination.check", "coordination.report", "coordination.done", "coordination.claim_release", "coordination.release_done", "coordination.free_release")
	add((*Dispatcher).dispatchStageLog, "coordination.stage", "coordination.log_issue", "coordination.resolve_issue", "coordination.stages")
	add((*Dispatcher).dispatchTurnOfOne, "coordination.take_turn", "coordination.end_turn", "coordination.free_turn")
	add((*Dispatcher).dispatchQueue, "queue.add", "queue.take", "queue.give_back", "queue.done", "queue.put_back", "queue.use_commit", "queue.close", "queue.hold", "queue.start", "queue.tick_work", "queue.check_stalled")
	add((*Dispatcher).dispatchRelease, "release.open", "release.add_part", "release.drop_part", "release.set_outcome", "release.take_tag", "release.give_up", "record.find_release", "record.why_not_out", "release.start", "release.take_over_old")
	add((*Dispatcher).dispatchBranch, "branch.check_clash", "branch.merge_set", "branch.bring_in", "branch.touches", "branch.next_tag", "branch.push", "branch.find_breaking")
	add((*Dispatcher).dispatchFile, "file.add_texts", "file.replace", "file.write", "file.set_value")
	add((*Dispatcher).dispatchFileEdit, "file.edit", "file.query")
	add((*Dispatcher).dispatchCheckIn, "check_in.answer", "check_in.list", "check_in.go_on", "check_in.fresh_agent")
	add((*Dispatcher).readPipelineFile, "pipeline.read_file")
	add((*Dispatcher).dispatchCommit, "commit.list", "commit.compare")
	add((*Dispatcher).dispatchChangedFile, "changed_file.list", "changed_file.diff")
	add((*Dispatcher).dispatchTopic, "topic.list", "topic.create", "topic.rename", "topic.merge", "topic.move", "topic.link", "topic.unlink", "topic.change", "topic.turns", "topic.sort", "topic.sort_older", "topic.status")
	add((*Dispatcher).dispatchSystem, "system.status", "system.list", "system.history_steps", "system.stop", "system.free", "system.trim", "system.allow", "system.revoke")
	add((*Dispatcher).dispatchAudio, "audio.status", "audio.devices", "audio.set_output", "audio.set_input", "audio.volume", "audio.mute", "media.list", "media.control", "dictation.open", "dictation.status", "dictation.save", "dictation.route", "dictation.transcribe", "file.transcribe", "prompt.send")
	add((*Dispatcher).dispatchHelper, "helper.list", "helper.show", "helper.stop")
	add((*Dispatcher).dispatchBindingGaps, "binding.gaps")
	add((*Dispatcher).dispatchMetaAction, "setting.toggle", "setting.reset", "setting.reset_all", "setting.diff", "setting.for_page", "binding.bind", "binding.unbind", "binding.reset", "binding.conflicts", "binding.where_is", "mode.list", "mode.inspect", "mode.toggle", "mode.audit_overlaps", "noun.add_field", "noun.remove_field", "noun.inspect")
	add((*Dispatcher).dispatchOffLimits, "offlimits.list", "offlimits.add", "offlimits.remove", "record.toggle_off_limits")
	add((*Dispatcher).dispatchConnector, "runlayer.find", "runlayer.run", "connector.sync", "slack.send_reply")
	add((*Dispatcher).dispatchChange, "change.check", "change.mark")
	add(func(d *Dispatcher, ctx context.Context, _ string, args map[string]any) (Result, error) {
		return d.DispatchShellRun(ctx, args)
	}, "shell.run")
	add(func(d *Dispatcher, ctx context.Context, _ string, args map[string]any) (Result, error) {
		return d.dispatchShellOutput(ctx, args)
	}, "shell.output")
	add((*Dispatcher).dispatchWorktreeAction, "pipeline.report_artifact", "worktree.register", "worktree.cleanup", "worktree.cleanup_merged", "worktree.link", "worktree.unlink", "repo.sync", "repo.move_on", "pr.create", "pr.babysit")
	add((*Dispatcher).dispatchVerbAction, "verb.list", "verb.create", "verb.run", "verb.validate")
	add((*Dispatcher).dispatchHistory, "history.list", "history.replay", "history.save_verb", "history.mark")
	add((*Dispatcher).dispatchRuleAction, "rule.create_guided", "rule.test")
	add((*Dispatcher).dispatchTagAction, "tag.create", "tag.add", "tag.remove", "tag.set", "tag.records", "tag.run_action")
	add(func(d *Dispatcher, ctx context.Context, _ string, args map[string]any) (Result, error) {
		return d.customizeTag(ctx, args)
	}, "tag.customize")
	add((*Dispatcher).readFile, "record.read_file")
	add((*Dispatcher).showInFinder, "record.show_in_finder")
	add((*Dispatcher).useView, "view.use")
	add((*Dispatcher).dispatchViewAction, "view.list", "view.slots", "view.set", "view.add_slot", "view.move_slot", "view.remove_slot", "view.reset", "view.export", "view.apply", "view.edit", "view.open")
	add((*Dispatcher).dispatchProjectAction, "project.create", "project.assign", "project.items", "project.add_dir", "project.context", "project.add_context", "project.capture", "context.attach", "project.review_item", "ignore_rule.create", "ignore_rule.list")
	add(func(d *Dispatcher, ctx context.Context, actionID string, args map[string]any) (Result, error) {
		return d.dispatchSummaryAndServiceAction(d.forSender(ctx), actionID, args)
	}, "service.create", "service.stop", "service.ask_stop", "summary.refresh", "summary.toggle_read", "summary.mark_read", "summary.dont_care", "summary.care", "today.sweep")
	add((*Dispatcher).dispatchDailySessions, "report.daily_sessions", "pane.archive_done")
	add((*Dispatcher).dispatchPropTraitAction, "place.copy_path", "place.copy_dirname", "place.open", "place.reveal", "cwd.open_pane", "branch.copy", "commit.copy_sha", "cmd.copy", "cmd.run_in_pane", "pane_ref.open")
}

func (d *Dispatcher) dispatchStageLog(ctx context.Context, id string, args map[string]any) (Result, error) {
	out, err := dispatchstage.Run(ctx, d.store, d.currentStorePaneID(ctx), id, args)
	return Result{ActionID: id, Message: out.Message, Done: out.Done, Data: out.Data, Warnings: out.Warnings}, err
}

func (d *Dispatcher) dispatchCleanupAction(ctx context.Context, id string, args map[string]any) (Result, error) {
	msg, done, err := cleanup.Run(ctx, d.store, d.mux, id, args)
	return Result{ActionID: id, Message: msg, Done: done}, err
}

func (d *Dispatcher) dispatchBuiltin(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if res, handled, err := d.dispatchGenericAction(ctx, actionID, args); handled {
		return res, err
	}
	if fn, ok := routedActions[actionID]; ok {
		return fn(d, ctx, actionID, args)
	}
	for _, group := range []func(context.Context, string, map[string]any) (Result, bool, error){
		d.dispatchScopeAction,
		d.dispatchMarkAndBulkAction,
		d.dispatchDecisionAction,
		d.dispatchCommentAction,
		d.dispatchTasksRenderAction,
		d.dispatchQuestionBatchAction,
		d.dispatchFileAction,
		d.dispatchAttachmentAction,
		d.dispatchRegisterAction,
		d.dispatchQueryAction,
		d.dispatchRecordAction,
		d.dispatchTaskAction,
		d.dispatchPaneAndTurnAction,
		d.dispatchPipelineAction,
		d.dispatchWorkspaceAction,
		d.dispatchElementAction,
	} {
		if res, handled, err := group(ctx, actionID, args); handled {
			return res, err
		}
	}
	switch actionID {
	case "catalog.list":
		all := d.catalog.All()
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d catalog action(s)", len(all)), Data: all}, nil

	case "app.version":
		info := buildinfo.Current()
		return Result{ActionID: actionID, Message: info.VersionLine(), Data: info}, nil

	case "app.about":
		info := buildinfo.Current()
		counts, _ := d.store.CountByKind(ctx)
		totalRecs := 0
		for _, n := range counts {
			totalRecs += n
		}
		about := map[string]any{
			"build": info, "dbPath": d.store.Path(), "nouns": len(counts),
			"records": totalRecs, "actions": len(d.catalog.All()), "harnesses": mux.SupportedHarnesses(),
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s · %d actions · %d records · db=%s", info.VersionLine(), len(d.catalog.All()), totalRecs, d.store.Path()),
			Data:     about,
		}, nil

	case "app.send":
		keys, err := ParseAppSendArgs(args)
		if err != nil {
			return Result{}, err
		}
		sender, ok := d.mux.(interface {
			SendAppKeys(keys []keymap.Key) (int, error)
		})
		if !ok || sender == nil {
			return Result{}, errors.New("no running mabuchii daemon/TUI connected (launch `mabu` first)")
		}
		delivered, err := sender.SendAppKeys(keys)
		if err != nil {
			return Result{}, err
		}
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.Name
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Sent %d key(s) to %d TUI client(s): %s", len(keys), delivered, strings.Join(names, " ")),
			Done:     map[string]any{"delivered": delivered, "count": len(keys), "keys": names},
		}, nil
	}
	return Result{}, fmt.Errorf("no handler registered for action %q", actionID)
}

// ParseAppSendArgs decodes the `keys` and `text` arguments for `app.send` into
// ordered keymap.Key events.
func ParseAppSendArgs(args map[string]any) ([]keymap.Key, error) {
	var tokens []string
	switch v := args["keys"].(type) {
	case []string:
		tokens = append(tokens, v...)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				tokens = append(tokens, s)
			} else if item != nil {
				tokens = append(tokens, domain.FormatValue(item))
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			var arr []string
			if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
				tokens = append(tokens, arr...)
				break
			}
		}
		if v != "" {
			tokens = append(tokens, v)
		}
	}
	var text string
	if raw, ok := args["text"]; ok && raw != nil {
		if s, ok := raw.(string); ok {
			text = s
		} else {
			text = domain.FormatValue(raw)
		}
	}
	return keymap.ParseKeySequence(tokens, text)
}

// AllowExec lets this process run external OS commands. Only main of cmd/mabu calls it, so
// the tests of every package leave the real machine alone.
func AllowExec() { workers.AllowExec() }

// noExec reports whether external OS commands (open/xdg-open/gh) must be suppressed:
// MABUCHII_NO_EXEC decides with 1 or 0, and without it only a process that called AllowExec may.
func noExec() bool { return workers.NoExec() }

func openOSAsync(target string) {
	if target == "" || noExec() {
		return
	}
	go func() {
		opener := "open"
		if runtime.GOOS == "linux" {
			opener = "xdg-open"
		}
		_ = exec.Command(opener, target).Run()
	}()
}

func revealExternalAsync(target string) {
	if target == "" || noExec() {
		return
	}
	go func() {
		if runtime.GOOS == "darwin" {
			_ = exec.Command("open", "-R", target).Run()
			return
		}
		dir := target
		if info, err := os.Stat(target); err != nil || !info.IsDir() {
			dir = filepath.Dir(target)
		}
		opener := "xdg-open"
		if runtime.GOOS == "windows" {
			opener = "explorer"
		}
		_ = exec.Command(opener, dir).Run()
	}()
}

func openExternalAsync(target string) {
	if target == "" || noExec() {
		return
	}
	go func() {
		if runtime.GOOS == "linux" {
			_ = exec.Command("xdg-open", target).Run()
			return
		}
		_ = exec.Command("open", target).Run()
	}()
}

// CopyClipboard writes text asynchronously to the OS clipboard (macOS pbcopy,
// or Linux wl-copy/xclip/xsel), skipping execution under noExec().
func CopyClipboard(text string) { copyClipboardAsync(text) }

// CopyClipboardSync writes text synchronously to the OS clipboard (for short-lived CLI commands).
func CopyClipboardSync(text string) error {
	if text == "" || noExec() {
		return nil
	}
	ch := make(chan error, 1)
	copyClipboardAsync(text, ch)
	return <-ch
}

func copyClipboardAsync(text string, done ...chan error) {
	if text == "" || noExec() {
		if len(done) > 0 {
			done[0] <- nil
		}
		return
	}
	run := func() error {
		for _, argv := range [][]string{
			{"pbcopy"},
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		} {
			if _, err := exec.LookPath(argv[0]); err != nil {
				continue
			}
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Stdin = strings.NewReader(text)
			if cmd.Run() == nil {
				return nil
			}
		}
		return errors.New("no clipboard tool found (tried pbcopy, wl-copy, xclip, xsel)")
	}
	if len(done) > 0 {
		done[0] <- run()
		return
	}
	go func() { _ = run() }()
}

func (d *Dispatcher) webInfoSnapshot() (string, string) {
	d.mu.RLock()
	fn := d.webInfo
	d.mu.RUnlock()
	if fn == nil {
		return "", ""
	}
	u, tok := fn()
	return strings.TrimSpace(u), strings.TrimSpace(tok)
}

func (d *Dispatcher) activeWebURL() string {
	if u, _ := d.webInfoSnapshot(); u != "" {
		return u
	}
	if d.mux != nil {
		if wp, ok := d.mux.(interface{ WebURL() string }); ok {
			if u := strings.TrimSpace(wp.WebURL()); u != "" {
				return u
			}
		}
	}
	return ""
}

func (d *Dispatcher) activeWebToken() string {
	if _, tok := d.webInfoSnapshot(); tok != "" {
		return tok
	}
	if d.mux != nil {
		if tp, ok := d.mux.(interface{ WebToken() string }); ok {
			if tok := strings.TrimSpace(tp.WebToken()); tok != "" {
				return tok
			}
		}
	}
	if d.store != nil {
		if tok := webauth.ReadAuthToken(d.store.Path()); tok != "" {
			return tok
		}
	}
	return ""
}

// RetargetLocalWebURL rewrites a loopback Mabuchii web URL that points at a stale
// local port (e.g. from an earlier daemon run or default :7420) or mismatched scheme
// onto activeWebURL's scheme and host, while leaving external URLs and unrelated
// local services untouched.
func RetargetLocalWebURL(targetURL, activeWebURL string) string {
	rawTarget := strings.TrimSpace(targetURL)
	rawActive := strings.TrimSpace(activeWebURL)
	if rawTarget == "" || rawActive == "" {
		return targetURL
	}
	tu, err := url.Parse(rawTarget)
	if err != nil || (tu.Scheme != "http" && tu.Scheme != "https") || tu.Host == "" {
		return targetURL
	}
	if !webauth.IsLoopbackHost(tu.Hostname()) {
		return targetURL
	}
	au, aerr := url.Parse(rawActive)
	if aerr != nil || (au.Scheme != "http" && au.Scheme != "https") || au.Host == "" {
		return targetURL
	}
	if !webauth.IsLoopbackHost(au.Hostname()) {
		return targetURL
	}
	if webauth.IsLocalWebURL(rawTarget, rawActive) {
		if !strings.EqualFold(tu.Scheme, au.Scheme) || !strings.EqualFold(tu.Host, au.Host) {
			tu.Scheme = au.Scheme
			tu.Host = au.Host
			return tu.String()
		}
		return targetURL
	}
	if !isRetargetableMabuchiiPath(tu.Path, effectiveURLPort(tu)) {
		return targetURL
	}
	tu.Scheme = au.Scheme
	tu.Host = au.Host
	return tu.String()
}

func effectiveURLPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func isRetargetableMabuchiiPath(path, port string) bool {
	if path == "/md" || strings.HasPrefix(path, "/md/") {
		return true
	}
	if port == webauth.DefaultPort {
		return path == "" || path == "/" ||
			strings.HasPrefix(path, "/page/") ||
			path == "/files" || strings.HasPrefix(path, "/files/") ||
			path == "/upload"
	}
	return false
}

// AuthenticateLocalWebURL retargets stale loopback Mabuchii web URLs to activeWebURL
// and appends ?token=<token> only when targeting the running local Web server.
func AuthenticateLocalWebURL(targetURL, activeWebURL, token string) string {
	retargeted := RetargetLocalWebURL(targetURL, activeWebURL)
	return webauth.AuthenticateLocalURL(retargeted, activeWebURL, token)
}

func (d *Dispatcher) authLocalWebURL(target string) string {
	return AuthenticateLocalWebURL(target, d.activeWebURL(), d.activeWebToken())
}

func (d *Dispatcher) resolveWebAuthInfo(ctx context.Context) map[string]any {
	webURL := d.activeWebURL()
	lanURL := ""
	shareURL := ""
	if d.mux != nil {
		if lp, ok := d.mux.(interface{ WebLANURL() string }); ok {
			lanURL = strings.TrimSpace(lp.WebLANURL())
		}
		if sp, ok := d.mux.(interface {
			WebShareStatus() (webshare.Status, error)
		}); ok {
			if st, err := sp.WebShareStatus(); err == nil && st.Active {
				shareURL = st.PublicURL
			}
		}
	}
	tok := d.activeWebToken()
	uploadURL := ""
	if base := cmp.Or(lanURL, webURL); base != "" {
		uploadURL = strings.TrimRight(base, "/") + "/upload"
	}
	settingOn := func(id string) bool {
		if d.store == nil {
			return false
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		return err == nil && rec.BoolProp("value")
	}
	return map[string]any{
		"token":             tok,
		"webUrl":            webURL,
		"lanUrl":            lanURL,
		"uploadUrl":         uploadURL,
		"shareUrl":          shareURL,
		"lanEnabled":        settingOn("web.listen_lan"),
		"tlsEnabled":        settingOn("web.tls_enabled"),
		"passwordSet":       strings.TrimSpace(d.settingText(ctx, "web.password")) != "",
		"uploadPasswordSet": strings.TrimSpace(d.settingText(ctx, "web.upload_password")) != "",
	}
}

// ReadClipboard reads plain text from the OS clipboard (macOS pbpaste, or Linux
// wl-paste/xclip/xsel), returning empty string when unavailable or under noExec().
func ReadClipboard() string {
	if noExec() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	for _, argv := range [][]string{
		{"pbpaste"},
		{"wl-paste", "--no-newline"},
		{"xclip", "-o", "-selection", "clipboard"},
		{"xsel", "-ob"},
	} {
		if _, err := exec.LookPath(argv[0]); err != nil {
			continue
		}
		if out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output(); err == nil {
			return string(out)
		}
	}
	return ""
}

// RecordCopyText returns the primary copyable text representation for any record,
// driven by optional NounSchema.CopyProp and schema property types before falling back
// to canonical content properties and Title().
func RecordCopyText(rec domain.Record, schemas ...domain.NounSchema) string {
	if len(schemas) > 0 {
		sc := schemas[0]
		if cp := strings.TrimSpace(sc.CopyProp); cp != "" {
			if v := strings.TrimSpace(rec.StringProp(cp)); v != "" {
				return v
			}
		}
		for _, wantTypes := range [][]domain.PropertyType{
			{domain.PropURL},
			{domain.PropCommand},
			{domain.PropFile, domain.PropDir, domain.PropPath},
			{domain.PropMarkdown},
		} {
			for _, ps := range sc.Properties {
				if !slices.Contains(wantTypes, ps.Type) {
					continue
				}
				// Only treat a place property as primary copy text when it is the noun's
				// primary `path` property (so metadata like `cwd` or `transcriptPath` never
				// overrides a task's body or a turn's response).
				if ps.Type.IsPlace() && ps.Name != "path" {
					continue
				}
				if v := strings.TrimSpace(rec.StringProp(ps.Name)); v != "" {
					return v
				}
			}
		}
	}
	for _, prop := range []string{"url", "command", "code", "path", "answer", "response", "body", "details", "prompt", "value"} {
		if v := strings.TrimSpace(rec.StringProp(prop)); v != "" {
			return v
		}
	}
	return rec.Title()
}

// RecordMarkdownLink formats rec as a Markdown link [Title](url or mabu-web-url),
// falling back to @path for local files when no web base URL is available, or [Title](kind:id).
func RecordMarkdownLink(rec domain.Record, sc domain.NounSchema, webBaseURL string) string {
	title := cmp.Or(strings.TrimSpace(rec.Title()), rec.Ref().String())
	title = strings.NewReplacer("\r", " ", "\n", " ", "[", "(", "]", ")").Replace(title)
	if u := strings.TrimSpace(rec.StringProp("url")); u != "" {
		return fmt.Sprintf("[%s](%s)", title, u)
	}
	if p, isDir := primaryRecordPlace(rec, sc); p != "" {
		if base := strings.TrimRight(strings.TrimSpace(webBaseURL), "/"); base != "" {
			return fmt.Sprintf("[%s](%s%s)", title, base, mdweb.PathURL("/md", p, isDir))
		}
		return "@" + p
	}
	return fmt.Sprintf("[%s](%s)", title, rec.Ref())
}

// ValidateUIInput checks the catalog vocabulary for both interactive and headless calls.
func (d *Dispatcher) ValidateUIInput(id string, args map[string]any) error {
	spec, _ := d.catalog.Get(id)
	for _, param := range spec.Params {
		if len(param.Enum) > 0 {
			value, _ := args[param.Name].(string)
			if !slices.Contains(param.Enum, value) {
				return fmt.Errorf("invalid %s %s %q", spec.Verb, param.Name, value)
			}
		}
	}
	return nil
}

func (d *Dispatcher) handleUIHeadless(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if res, handled, err := d.dispatchGenericAction(ctx, actionID, args); handled {
		return res, err
	}
	switch actionID {
	case "ui.motion", "ui.readline":
		if err := d.ValidateUIInput(actionID, args); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: actionID + " validated (no active UI)", Done: args}, nil
	case "picker.open", "picker.pick", "history.pick":
		return Result{}, errors.New("the picker opens in a window of Mabuchii, and none is open here")
	case "picker.cycle_start_mode", "picker.toggle_noun_view":
		rec, msg, err := pickerhub.Change(ctx, d.store, actionID, "", args)
		return Result{ActionID: actionID, Message: msg, Done: rec}, err
	case "file.pick":
		return Result{}, errors.New("the file picker opens in a window of Mabuchii, and none is open. Give the path itself, with record.set")

	case "ui.time_overlay.pick":
		prop, hasProp := args["prop"]
		format := strings.TrimSpace(strArg(args, "format"))
		if !hasProp && format == "" {
			return Result{ActionID: actionID, Message: "Open record time overlay picker", UIEffect: actionID, Meta: args}, nil
		}
		var parts []string
		if hasProp {
			val := strings.TrimSpace(domain.FormatValue(prop))
			if strings.EqualFold(val, "off") || strings.EqualFold(val, "none") {
				val = ""
			}
			if _, err := d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.RecordTimePropSetting}, "value", val); err != nil {
				return Result{}, err
			}
			parts = append(parts, cmp.Or(val, "off"))
		}
		if format != "" {
			if format != domain.RecordTimeFormatRelative && format != domain.RecordTimeFormatAbsolute {
				return Result{}, fmt.Errorf("invalid format %q: want %q or %q", format, domain.RecordTimeFormatRelative, domain.RecordTimeFormatAbsolute)
			}
			if _, err := d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.RecordTimeFormatSetting}, "value", format); err != nil {
				return Result{}, err
			}
			parts = append(parts, format)
		}
		return Result{ActionID: actionID, Message: "Time overlay -> " + strings.Join(parts, " · "), Done: args}, nil

	case "ui.theme.cycle":
		themes, _ := d.store.List(ctx, domain.Query{Kind: "theme", SortBy: "id"})
		if len(themes) == 0 {
			return Result{ActionID: actionID, Message: "No themes available"}, nil
		}
		curRec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"})
		ids := make([]string, len(themes))
		for i, th := range themes {
			ids[i] = th.ID
		}
		next := nextCycleValue(ids, curRec.StringProp("value"))
		_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", next)
		return Result{ActionID: actionID, Message: "Theme -> " + next, Done: next}, nil

	case "ui.page.goto":
		return d.sendToPage(strArg(args, "page"))

	default:
		return Result{ActionID: actionID, Message: fmt.Sprintf("UI effect %s queued", actionID), UIEffect: actionID, Meta: args}, nil
	}
}

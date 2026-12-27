package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/buildinfo"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
)

func (d *Dispatcher) dispatchBuiltin(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if res, handled, err := d.dispatchScopeAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchMarkAndBulkAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchDecisionAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchCommentAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchTasksRenderAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchQuestionBatchAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchFileAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchAttachmentAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchRegisterAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchQueryAction(ctx, actionID, args); handled {
		return res, err
	}
	switch actionID {
	case "dot.list", "dot.next", "dot.prev", "dot.open", "dot.clear", "dot.cycle_style":
		return d.dispatchDotAction(ctx, actionID, args)

	case "message.send", "message.list", "message.approve", "message.wait", "message.drop", "message.edit", "message.move", "message.let_through":
		return d.dispatchMessageAction(ctx, actionID, args)

	case "usage.refresh", "usage.summary", "integration.check":
		return d.dispatchProviderUsageAction(ctx, actionID, args)

	case "extension.discover", "extension.run", "cli_action.run":
		return d.dispatchExtensionAction(ctx, actionID, args)

	case "lane.create", "lane.sublane", "lane.claim", "lane.status", "lane.attach", "lane.archive_finished":
		return d.DispatchLaneVerb(ctx, actionID, args)

	case "coordination.check", "coordination.report", "coordination.done", "coordination.claim_release", "coordination.release_done", "coordination.free_release":
		return d.dispatchCoordination(ctx, actionID, args)

	case "coordination.take_turn", "coordination.end_turn", "coordination.free_turn":
		return d.dispatchTurnOfOne(ctx, actionID, args)

	case "queue.add", "queue.take", "queue.give_back", "queue.done", "queue.put_back", "queue.use_commit", "queue.close", "queue.hold", "queue.start":
		return d.dispatchQueue(ctx, actionID, args)

	case "release.open", "release.add_part", "release.drop_part", "release.set_outcome", "release.take_tag", "release.give_up", "record.find_release", "record.why_not_out", "release.start", "release.take_over_old":
		return d.dispatchRelease(ctx, actionID, args)

	case "branch.check_clash", "branch.merge_set", "branch.bring_in", "branch.touches", "branch.next_tag", "branch.push", "branch.find_breaking":
		return d.dispatchBranch(ctx, actionID, args)

	case "file.add_texts", "file.replace", "file.write", "file.set_value":
		return d.dispatchFile(ctx, actionID, args)

	case "file.edit", "file.query":
		return d.dispatchFileEdit(ctx, actionID, args)

	case "check_in.answer", "check_in.list", "check_in.go_on", "check_in.fresh_agent":
		return d.dispatchCheckIn(ctx, actionID, args)

	case "pipeline.read_file":
		return d.readPipelineFile(ctx, actionID, args)

	case "commit.list", "commit.compare":
		return d.dispatchCommit(ctx, actionID, args)

	case "changed_file.list", "changed_file.diff":
		return d.dispatchChangedFile(ctx, actionID, args)

	case "topic.list", "topic.create", "topic.rename", "topic.merge", "topic.move", "topic.link", "topic.unlink", "topic.change", "topic.turns", "topic.sort", "topic.sort_older", "topic.status":
		return d.dispatchTopic(ctx, actionID, args)

	case "system.status", "system.list", "system.history_steps", "system.stop", "system.free", "system.trim", "system.allow", "system.revoke":
		return d.dispatchSystem(ctx, actionID, args)

	case "audio.status", "audio.devices", "audio.set_output", "audio.set_input", "audio.volume", "audio.mute", "media.list", "media.control", "dictation.open", "dictation.status", "dictation.list", "dictation.save", "dictation.route", "dictation.transcribe":
		return d.dispatchAudio(ctx, actionID, args)

	case "helper.list", "helper.show", "helper.stop":
		return d.dispatchHelper(ctx, actionID, args)

	case "binding.gaps":
		return d.dispatchBindingGaps(ctx)

	case "offlimits.list", "offlimits.add", "offlimits.remove", "record.toggle_off_limits":
		return d.dispatchOffLimits(ctx, actionID, args)

	case "runlayer.find", "runlayer.run", "connector.sync", "slack.send_reply":
		return d.dispatchConnector(ctx, actionID, args)

	case "change.check", "change.mark":
		return d.dispatchChange(ctx, actionID, args)

	case "shell.run":
		return d.DispatchShellRun(ctx, args)

	case "shell.output":
		return d.dispatchShellOutput(ctx, args)

	case "pipeline.report_artifact", "worktree.register", "worktree.cleanup", "worktree.cleanup_merged", "worktree.link", "worktree.unlink", "repo.sync", "repo.move_on", "pr.create", "pr.babysit":
		return d.dispatchWorktreeAction(ctx, actionID, args)

	case "verb.list", "verb.create", "verb.run", "verb.validate":
		return d.dispatchVerbAction(ctx, actionID, args)

	case "rule.create_guided", "rule.toggle", "rule.test":
		return d.dispatchRuleAction(ctx, actionID, args)

	case "tag.list", "tag.create", "tag.add", "tag.remove", "tag.set", "tag.records", "tag.run_action":
		return d.dispatchTagAction(ctx, actionID, args)

	case "tag.customize":
		return d.customizeTag(ctx, args)

	case "record.read_file":
		return d.readFile(ctx, actionID, args)
	case "record.show_in_finder":
		return d.showInFinder(ctx, actionID, args)

	case "view.use":
		return d.useView(ctx, actionID, args)

	case "view.list", "view.slots", "view.set", "view.add_slot", "view.move_slot", "view.remove_slot", "view.reset", "view.export", "view.apply", "view.edit", "view.open":
		return d.dispatchViewAction(ctx, actionID, args)

	case "project.list", "project.create", "project.assign", "project.items", "project.add_dir", "project.context", "project.add_context", "project.capture", "context.attach":
		return d.dispatchProjectAction(ctx, actionID, args)

	case "service.create", "service.list", "service.stop", "service.ask_stop", "service.open",
		"summary.refresh", "summary.toggle_read", "summary.mark_read", "summary.dont_care", "summary.care",
		"today.sweep":
		return d.dispatchSummaryAndServiceAction(d.forSender(ctx), actionID, args)

	case "today.open_page", "today.open_modal", "app.upgrade":
		return Result{ActionID: actionID, Message: "UI action: " + actionID, UIEffect: actionID, Meta: args}, nil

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
		harnesses := mux.SupportedHarnesses()
		about := map[string]any{
			"build":     info,
			"dbPath":    d.store.Path(),
			"nouns":     len(counts),
			"records":   totalRecs,
			"actions":   len(d.catalog.All()),
			"harnesses": harnesses,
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
		type appKeySender interface {
			SendAppKeys(keys []keymap.Key) (int, error)
		}
		sender, ok := d.mux.(appKeySender)
		if !ok || sender == nil {
			return Result{}, errors.New("no running bright daemon/TUI connected (launch `bright` first)")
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
			Done: map[string]any{
				"delivered": delivered,
				"count":     len(keys),
				"keys":      names,
			},
		}, nil
	}

	if res, handled, err := d.dispatchRecordAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchTaskAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchPaneAndTurnAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchPipelineAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchWorkspaceAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchElementAction(ctx, actionID, args); handled {
		return res, err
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

// noExec reports whether external OS commands (open/xdg-open/gh) must be suppressed.
// Inside `go test`, external execution is suppressed by default even when BRIGHT_NO_EXEC
// is unset so tests never launch the user's real browser or external tools; tests that
// exercise the opener against a fake PATH script can opt in with BRIGHT_NO_EXEC=0.
func noExec() bool {
	switch strings.TrimSpace(os.Getenv("BRIGHT_NO_EXEC")) {
	case "1":
		return true
	case "0":
		return false
	}
	return testing.Testing()
}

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
		if strings.HasSuffix(strings.ToLower(target), ".md") {
			if mtmBin, err := exec.LookPath("mtm"); err == nil {
				if err := exec.Command(mtmBin, "web", "open", target).Run(); err == nil {
					return
				}
			}
		}
		opener := "open"
		if runtime.GOOS == "linux" {
			opener = "xdg-open"
		}
		_ = exec.Command(opener, target).Run()
	}()
}

// CopyClipboard writes text asynchronously to the OS clipboard (macOS pbcopy,
// or Linux wl-copy/xclip/xsel), skipping execution under noExec() (BRIGHT_NO_EXEC=1
// or inside `go test` unless BRIGHT_NO_EXEC=0).
func CopyClipboard(text string) {
	copyClipboardAsync(text)
}

func copyClipboardAsync(text string) {
	if text == "" || noExec() {
		return
	}
	go func() {
		candidates := [][]string{
			{"pbcopy"},
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
		for _, argv := range candidates {
			if _, err := exec.LookPath(argv[0]); err != nil {
				continue
			}
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Stdin = strings.NewReader(text)
			if cmd.Run() == nil {
				return
			}
		}
	}()
}

// ReadClipboard reads plain text from the OS clipboard (macOS pbpaste), returning
// empty string when unavailable or under noExec() (BRIGHT_NO_EXEC=1 or inside
// `go test` unless BRIGHT_NO_EXEC=0).
func ReadClipboard() string {
	if noExec() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pbpaste").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// RecordCopyText returns the primary copyable text representation for any record.
func RecordCopyText(rec domain.Record) string {
	switch rec.Kind {
	case "task":
		return cmp.Or(rec.TaskBody(), rec.Title())
	case "command":
		return cmp.Or(rec.StringProp("command"), rec.Title())
	case "snippet":
		return cmp.Or(rec.StringProp("code"), rec.Title())
	case "link", "pr", "service":
		return cmp.Or(rec.StringProp("url"), rec.Title())
	case "attachment", "document", "video", "file", "dir":
		return cmp.Or(rec.StringProp("path"), rec.StringProp("body"), rec.Title())
	case "question", "decision":
		return cmp.Or(rec.StringProp("answer"), rec.StringProp("details"), rec.Title())
	case "turn":
		return cmp.Or(rec.StringProp("response"), rec.StringProp("prompt"), rec.Title())
	default:
		return cmp.Or(rec.StringProp("body"), rec.StringProp("value"), rec.Title())
	}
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
	switch actionID {
	case "ui.motion", "ui.readline":
		if err := d.ValidateUIInput(actionID, args); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: actionID + " validated (no active UI)", Done: args}, nil
	case "file.pick":
		return Result{}, errors.New("the file picker opens in a window of Bright, and none is open. Give the path itself, with record.set")
	case "ui.theme.pick":
		theme := strArg(args, "theme")
		if theme == "" {
			return Result{ActionID: actionID, Message: "Open theme picker", UIEffect: actionID, Meta: args}, nil
		}
		_, err := d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", theme)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Theme -> " + theme, Done: theme}, nil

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
			if val == "" {
				parts = append(parts, "off")
			} else {
				parts = append(parts, val)
			}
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
		curRec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"})
		cur := curRec.StringProp("value")
		if len(themes) == 0 {
			return Result{ActionID: actionID, Message: "No themes available"}, nil
		}
		next := themes[0].ID
		for i, th := range themes {
			if th.ID == cur {
				next = themes[(i+1)%len(themes)].ID
				break
			}
		}
		_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", next)
		return Result{ActionID: actionID, Message: "Theme -> " + next, Done: next}, nil

	case "ui.minor_mode.toggle":
		modeID := strArg(args, "mode")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "mode", ID: modeID})
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("enabled")
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "enabled", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Minor mode %s enabled=%v", modeID, next), Done: updated}, nil

	case "ui.page.goto":
		return d.sendToPage(strArg(args, "page"))

	case "ui.sandbox.open":
		return Result{
			ActionID: actionID,
			Message:  "Open Binding Sandbox",
			UIEffect: actionID,
			Meta:     args,
		}, nil

	default:
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("UI effect %s queued", actionID),
			UIEffect: actionID,
			Meta:     args,
		}, nil
	}
}

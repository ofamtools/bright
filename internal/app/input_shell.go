package app

import (
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/signals"
)

// askInputCommand asks for a shell command, and puts what it writes at the caret of the text
// field that has the focus now.
func (a *App) askInputCommand() {
	if _, ok := a.activeTextTarget(true); !ok {
		a.ui.setStatus("Focus a textbox or modal input first", true)
		return
	}
	from := a.textPlace()
	_, _, _, cwd, _ := a.shellRunnerContext()
	a.openInput(input.Prompt{
		Title: "Insert the output of a command (" + a.inputSubmodeKey() + " !)",
		Hint:  "Runs in " + domain.ShortCwd(cwd) + " · its output goes in at the cursor",
	}, a.ui.hasOverlay(), func(command string) {
		a.insertCommandOutput(command, from)
	}, nil)
}

// textPlace is which text field has the focus. Two of them are equal only for the same field
// of the same record or dialog.
type textPlace struct {
	name   string
	record domain.Ref
	dialog any
}

func (a *App) textPlace() textPlace {
	target, ok := a.activeTextTarget(true)
	if !ok {
		return textPlace{}
	}
	at := textPlace{name: target.label()}
	if rec, ok := a.focusedRecord(); ok {
		at.record = rec.Ref()
	}
	if p, ok := a.hosted.modal(a.ui.currentOverlay()); ok {
		at.dialog = p
	}
	return at
}

// insertCommandOutput runs the command in the background, so typing goes on. When the text
// field is gone by the time it is done, or the command failed, the output waits in the
// register instead of going into another field.
func (a *App) insertCommandOutput(command string, from textPlace) {
	command = strings.TrimSpace(command)
	if command == "" {
		a.ui.setStatus("No command was given", true)
		return
	}
	pane, task, project, cwd, _ := a.shellRunnerContext()
	args := map[string]any{
		"command": command, "cwd": cwd, "paneId": pane, "taskId": task, "projectId": project,
		"timeoutSeconds": a.ui.settingInt(dispatch.SettingInputCommandTimeout, dispatch.DefaultInputCommandTimeout),
	}
	a.ui.setStatus("Running "+truncateTitle(command, 48)+" …", false)
	ctx := a.ctxBG()
	go func() {
		res, err := a.dispatcher.Execute(ctx, "shell.output", args)
		a.calls.leave(func() { a.takeCommandOutput(command, from, res, err) }, a.markDirty)
	}()
}

func (a *App) takeCommandOutput(command string, from textPlace, res dispatch.Result, err error) {
	out, _ := res.Data.(dispatch.ShellOutput)
	text := plainOutput(out.Stdout)
	if text != "" {
		a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: text, Label: "$ " + command})
	}
	kept := ""
	if text != "" {
		kept = " · its output is in the register (" + a.inputSubmodeKey() + " r)"
	}
	if err != nil {
		a.ui.setStatus(err.Error()+kept, true)
		return
	}
	if text == "" {
		a.ui.setStatus("The command wrote nothing", false)
		return
	}
	target, ok := a.activeTextTarget(true)
	if !ok || a.textPlace() != from {
		a.ui.setStatus("The text field is gone"+kept, false)
		return
	}
	target.insert(text, false)
	a.closeInputPrefixPopup()
	if out.Cut {
		a.ui.setStatus("Inserted the first part of the output: it was too long", true)
		return
	}
	a.ui.setStatus("Inserted the output of "+truncateTitle(command, 48), false)
}

// plainOutput is terminal output as text: no colours or other control codes, and no line break
// at the end.
func plainOutput(out string) string {
	return strings.TrimRight(strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, signals.StripANSI(out)), " \t\n")
}

package app

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/form"
)

func (a *App) shellRunnerContext() (paneID, taskID, projectID, cwd, cwdSource string) {
	taskID, paneID, _ = a.shellContextDefaults()
	if rec, ok := a.focusedRecord(); ok {
		switch rec.Kind {
		case "project":
			projectID = rec.ID
		default:
			projectID = strings.TrimSpace(rec.StringProp("projectId"))
		}
	}
	if projectID == "" {
		projectID = a.ui.activeProjectID()
	}
	cwd, cwdSource = dispatch.ResolveContextualCWD(context.Background(), a.store, a.mux, "", paneID, taskID, projectID)
	return paneID, taskID, projectID, cwd, cwdSource
}

func (u *uiState) defaultShellOutputMode() string {
	mode := strings.ToLower(strings.TrimSpace(u.settingString(dispatch.SettingShellDefaultOutputMode, dispatch.ShellOutputInteractive)))
	switch mode {
	case dispatch.ShellOutputInteractive, dispatch.ShellOutputTempArtifact, dispatch.ShellOutputPromptSave:
		return mode
	default:
		return dispatch.ShellOutputInteractive
	}
}

// openShellRunnerDialog opens the interactive draft form for `shell.run`, allowing
// the user to pick outputMode (interactive | temp_artifact | prompt_save) and command
// with an auto-resolved contextual CWD preview.
func (a *App) openShellRunnerDialog() {
	paneID, taskID, projectID, cwd, cwdSource := a.shellRunnerContext()
	defaultMode := a.ui.defaultShellOutputMode()

	title := fmt.Sprintf("Run Shell Command (%s) · %s", cwdSource, domain.ShortCwd(cwd))
	fields := []form.Field{
		{
			Name:  "command",
			Label: "Command",
			Type:  domain.PropString,
			Value: "",
		},
		{
			Name:  "outputMode",
			Label: "Output Mode",
			Type:  domain.PropEnum,
			Options: []string{
				dispatch.ShellOutputInteractive,
				dispatch.ShellOutputTempArtifact,
				dispatch.ShellOutputPromptSave,
			},
			Value: defaultMode,
		},
		{
			Name:  "cwd",
			Label: fmt.Sprintf("Working Dir (%s)", cwdSource),
			Type:  domain.PropPath,
			Value: cwd,
		},
		{
			Name:  "title",
			Label: "Title (optional)",
			Type:  domain.PropString,
			Value: "",
		},
	}

	ask := form.Ask{
		Draft: true,
		Record: domain.Record{
			Kind:  "shell",
			ID:    "run",
			Props: map[string]any{"title": title},
		},
		Fields:   fields,
		StartIdx: 0,
		Required: map[string]bool{"command": true},
	}

	a.openFormDialog(ask, false, func(values map[string]any) {
		a.runShellRunnerSubmission(values, paneID, taskID, projectID)
	})
}

func (a *App) runShellRunnerSubmission(values map[string]any, paneID, taskID, projectID string) {
	if a.dispatcher == nil {
		a.ui.setStatus("Dispatcher unavailable", true)
		return
	}
	cmdText := strings.TrimSpace(domain.FormatValue(values["command"]))
	if cmdText == "" {
		a.ui.setStatus("Command is required", true)
		return
	}
	outputMode := strings.TrimSpace(domain.FormatValue(values["outputMode"]))
	if outputMode == "" {
		outputMode = a.ui.defaultShellOutputMode()
	}
	callArgs := map[string]any{
		"command":    cmdText,
		"outputMode": outputMode,
	}
	if cwd := strings.TrimSpace(domain.FormatValue(values["cwd"])); cwd != "" {
		callArgs["cwd"] = cwd
	}
	if title := strings.TrimSpace(domain.FormatValue(values["title"])); title != "" {
		callArgs["title"] = title
	}
	if paneID != "" {
		callArgs["paneId"] = paneID
	}
	if taskID != "" {
		callArgs["taskId"] = taskID
	}
	if projectID != "" {
		callArgs["projectId"] = projectID
	}

	res, err := a.dispatcher.DispatchShellRun(context.Background(), callArgs)
	if err != nil {
		a.ui.setStatus("Shell run failed: "+err.Error(), true)
		return
	}
	a.reloadCache()
	if res.UIEffect == "focus_agents" {
		if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
			a.tell(pageAgents, agents.Jump(rec.ID))
		}
		if !a.stayOnTasksOnSpawn() {
			a.switchPage(pageAgents)
			a.tell(pageAgents, agents.Terminals())
		}
	}
	a.ui.setStatus(res.Message, false)
	a.markDirty()
}

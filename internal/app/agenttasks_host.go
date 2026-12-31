package app

import (
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const pageAgentTasks pageID = "agent_tasks"

func (a *App) openAgentTasks() dispatch.Result {
	a.switchPage(pageAgentTasks)
	return dispatch.Result{Message: "Page -> Agent tasks"}
}

// agentTasksInNavigation is false when the setting takes the page out of the page picker and the pins.
func (u *uiState) agentTasksInNavigation() bool {
	return u.settingBool(domain.AgentTasksPageSetting, true)
}

func (u *uiState) agentTasksPickerItems() []picker.Item {
	if !u.agentTasksInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID:     "page:" + string(pageAgentTasks),
		Label:  "◇ Agent tasks (What You Asked Agents For)",
		Badge:  "page",
		Detail: "Each request, the prompts it came from, and what the agents said about it",
		Color:  "teal",
	}}
}

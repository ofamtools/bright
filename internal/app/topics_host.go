package app

import (
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const pageTopics pageID = "topics"

func (a *App) openTopics() dispatch.Result {
	a.switchPage(pageTopics)
	return dispatch.Result{Message: "Page -> Topics"}
}

// topicsInNavigation is false when the setting takes the page out of the page picker and the pins.
func (u *uiState) topicsInNavigation() bool { return u.settingBool(domain.TopicsPageSetting, true) }

func (u *uiState) topicsPickerItems() []picker.Item {
	if !u.topicsInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID:     "page:" + string(pageTopics),
		Label:  "◈ Topics (What You Said About Each Thing)",
		Badge:  "page",
		Detail: "Every topic, all that was said about it in any pane, and what is linked to it",
		Color:  "teal",
	}}
}

// relations is the loaded links of one kind, or all of them for "".
func (c *dataCache) relations(edge string) []domain.Relation {
	if edge == "" {
		return c.dotRels
	}
	var out []domain.Relation
	for _, rel := range c.dotRels {
		if rel.Edge == edge {
			out = append(out, rel)
		}
	}
	return out
}

func (u *uiState) relations(edge string) []domain.Relation { return u.cache.relations(edge) }

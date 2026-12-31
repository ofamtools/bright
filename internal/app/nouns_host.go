package app

import (
	"maps"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const pageNouns pageID = "nouns"

func (a *App) openNouns() dispatch.Result {
	a.switchPage(pageNouns)
	return dispatch.Result{Message: "Page -> Nouns"}
}

// nounsInNavigation is false when the setting takes the page out of the page picker and the pins.
func (u *uiState) nounsInNavigation() bool {
	return u.settingBool(domain.NounsPageSetting, true)
}

// ActionLabel reads one button label without copying the catalog on every frame.
func (d pageSnapshot) ActionLabel(id string) string { return d.guide.actionLabel(id) }

func (g *actionGuide) actionLabel(id string) string {
	if g == nil || g.catalog == nil {
		return ""
	}
	sp, _ := g.catalog.Get(id)
	return sp.ShortLabel
}

// Actions exposes all registered catalog actions to pages implementing ActionCatalog lookup.
func (d pageSnapshot) Actions() []page.Action {
	if d.app == nil {
		return nil
	}
	return d.guide.catalogActions()
}

func (g *actionGuide) catalogActions() []page.Action {
	if g.catalog == nil {
		return nil
	}
	specs := g.catalog.All()
	out := make([]page.Action, len(specs))
	for i, sp := range specs {
		var targets []string
		for _, p := range sp.Params {
			if p.TargetKind != "" {
				targets = append(targets, p.TargetKind)
			}
		}
		out[i] = page.Action{
			ID:          sp.ID,
			Noun:        sp.Noun,
			Verb:        sp.Verb,
			Title:       sp.Title,
			Description: sp.Description,
			Tier:        sp.Tier,
			Mode:        sp.Mode,
			DefaultKey:  sp.DefaultKey,
			ShortLabel:  sp.ShortLabel,
			When:        sp.When,
			TargetKinds: targets,
			Single:      sp.Single,
			Sends:       sp.Sends,
		}
	}
	return out
}

// PageTargets lists Mabuchii's built-in pages with the nouns each page displays.
func (d pageSnapshot) PageTargets() []page.PageTarget {
	return []page.PageTarget{
		{ID: string(pageTasks), Label: "Tasks", Icon: "☑", Color: "emerald", Kinds: []string{"task", "lane", "project"}},
		{ID: string(pageToday), Label: "Today", Icon: "☀", Color: "amber", Kinds: []string{"task"}},
		{ID: string(pageAgents), Label: "Agents", Icon: "▸", Color: "violet", Kinds: []string{"pane"}},
		{ID: string(pageFeed), Label: "Feed", Icon: "💬", Color: "cyan", Kinds: []string{"pane", "turn", "decision", "question", "document", "link", "pr", "service"}},
		{ID: string(pageByPane), Label: "Panes", Icon: "◫", Color: "cyan", Kinds: []string{"pane", "turn", "decision", "question", "lane", "worktree", "document", "pr", "service", "message"}},
		{ID: string(pageFocus), Label: "Focus", Icon: "◎", Color: "amber", Kinds: []string{"task", "decision", "summary_report", "pr", "slack_message"}},
		{ID: string(pageQuestions), Label: "Decisions", Icon: "?", Color: "orange", Kinds: []string{"decision", "question"}},
		{ID: string(pageMyQuestions), Label: "My questions", Icon: "?", Color: "cyan", Kinds: []string{"question"}},
		{ID: string(pageChecklists), Label: "Checklists", Icon: "☑", Color: "emerald", Kinds: []string{"checklist", "checklist_item"}},
		{ID: string(pagePipelines), Label: "Pipelines", Icon: "⚙", Color: "violet", Kinds: []string{"pipeline", "step", "run"}},
		{ID: string(pageLanes), Label: "Lanes", Icon: "═", Color: "emerald", Kinds: []string{"lane"}},
		{ID: string(pageReleases), Label: "Releases", Icon: "⬢", Color: "sky", Kinds: []string{"release", "release_part", "queue_entry"}},
		{ID: string(pageReleaseTiming), Label: "Release timing", Icon: "⏱", Color: "amber", Kinds: []string{"release", "release_part", "run"}},
		{ID: string(pageQAReview), Label: "QA Review", Icon: "☑", Color: "emerald", Kinds: []string{"qa_review"}},
		{ID: string(pageAgentTasks), Label: "Agent tasks", Icon: "◇", Color: "teal", Kinds: []string{"agent_task"}},
		{ID: string(pageSchedules), Label: "Schedules", Icon: "⏱", Color: "cyan", Kinds: []string{"schedule"}},
		{ID: string(pagePrompts), Label: "Prompts", Icon: "✦", Color: "violet", Kinds: []string{"prompt"}},
		{ID: string(pageCoordination), Label: "Coordination", Icon: "⇄", Color: "cyan", Kinds: []string{"lane", "pane", "worktree", "repo"}},
		{ID: string(pageNoise), Label: domain.NoiseTitle, Icon: "◉", Color: "orange", Kinds: []string{"pr"}},
		{ID: string(pagePulls), Label: "Pull requests", Icon: "⑂", Color: "pink", Kinds: []string{"pr"}},
		{ID: string(pageQueues), Label: "Queues", Icon: "≣", Color: "cyan", Kinds: []string{"queue", "queue_entry"}},
		{ID: string(pageDirty), Label: "Dirty", Icon: "~", Color: "orange", Kinds: []string{"worktree", "lane", "pane"}},
		{ID: string(pageWorktrees), Label: "Worktrees", Icon: "⌥", Color: "emerald", Kinds: []string{"worktree", "lane", "pane"}},
		{ID: string(pageRepos), Label: "Repos", Icon: "⎇", Color: "cyan", Kinds: []string{"repo", "worktree", "lane"}},
		{ID: string(pageBranches), Label: "Compare", Icon: "⑃", Color: "blue", Kinds: []string{"repo", "worktree"}},
		{ID: string(pageFlatBranches), Label: "Branches", Icon: "⎇", Color: "cyan", Kinds: []string{"repo", "worktree", "lane"}},
		{ID: string(pageWrites), Label: "Pending writes", Icon: "⇡", Color: "sky"},
		{ID: string(pageDashboard), Label: "Dashboard", Icon: "◈", Color: "teal", Kinds: []string{"agent_task", "turn", "question", "task", "pane", "lane", "run", "link", "prompt"}},
		{ID: string(pageUndoTree), Label: "Undo tree", Icon: "⎇", Color: "violet"},
		{ID: string(pageWhatsNew), Label: "What's new", Icon: "✦", Color: "sky", Kinds: []string{"change"}},
		{ID: string(pageActivity), Label: "Activity", Icon: "≡", Color: "cyan", Kinds: []string{"turn", "summary_report", "run", "decision", "question"}},
		{ID: string(pageConfig), Label: "Config", Icon: "⚙", Color: "blue", Kinds: []string{"mode", "binding", "theme", "setting", "profile", "harness", "schedule", "pomodoro", "filter_mode"}},
		{ID: string(pageSandbox), Label: "Key Boxes", Icon: "⌨", Color: "cyan", Kinds: []string{"binding", "mode"}},
		{ID: string(pageNouns), Label: "Nouns", Icon: "◈", Color: "cyan", Kinds: []string{"noun"}},
		{ID: string(pageTags), Label: "Tags", Icon: "#", Color: "pink", Kinds: []string{"tag"}},
		{ID: string(pageResult), Label: "Result", Icon: "≡", Color: "cyan"},
		{ID: string(pageEditor), Label: "Editor", Icon: "✎", Color: "amber", Kinds: []string{"file"}},
		{ID: string(pageAudio), Label: "Audio", Icon: "♪", Color: "emerald", Kinds: []string{"dictation"}},
		{ID: string(pageUsage), Label: "Usage", Icon: "◔", Color: "cyan", Kinds: []string{"provider_usage"}},
		{ID: string(pageData), Label: "Data", Icon: "▤", Color: "slate"},
	}
}

func (a *App) openPagePrompt(p page.Page, e page.Prompt) {
	a.openInputDialogWithContext(e.Title, e.Body, e.Hint, e.Initial, func(val string) {
		if e.Action == "" {
			a.do(p, page.Command{Name: e.Arg, Arg: val})
			return
		}
		args := maps.Clone(e.Args)
		if args == nil {
			args = map[string]any{}
		}
		args[e.Arg] = val
		err := a.runAction(e.Action, args)
		a.refreshCacheIfNeeded()
		a.do(p, page.Finished{Action: e.Action, Err: err})
	})
}

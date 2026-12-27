package store

import (
	"context"

	"bright/internal/domain"
)

func homeSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.EnterOpensHomeSetting: {
			"title": "Enter Opens a Record Where You Work on It", "value": true, "valueType": "bool", "category": "display",
			"description": "Enter on a record goes to the page its noun names in opensOn (a task to Tasks, a setting to Config, a worktree to Worktrees) and puts the focus on it there. g o still opens the record as itself. Off: only panes, turns, questions and tasks have a page, as before.",
		},
	}
}

func homeNounProps() map[string][]map[string]any {
	return map[string][]map[string]any{
		"noun": {{"name": domain.OpensOnProp, "type": string(domain.PropString)}},
	}
}

// nounHomes is where enter takes the records of the nouns that come with Bright.
func nounHomes() map[string]string {
	return map[string]string{
		"pane": "feed", "turn": "feed", "question": "my_questions decisions", "decision": "decisions", "task": "tasks",
		"page": domain.HomeSelf, "summary_report": domain.HomeSource,
		"lane": "tasks pipelines", "message": "by_pane", "service": "schedules",
		"worktree": "worktrees", "repo": "repos", "change": "whatsnew",
		"checklist": "checklists", "checklist_item": "checklists",
		"pipeline": "pipelines", "step": "pipelines", "run": "pipelines",
		"schedule": "schedules", "prompt": "prompts", "topic": "topics", domain.SystemSourceKind: "system",
		"setting": "config", "binding": "config", "mode": "config", "theme": "config",
		"profile": "config", "harness": "config", "pomodoro": "config", "filter_mode": "config",
		"noun": "nouns", "tag": "tags", "release": "releases", "queue": "queues", "queue_entry": "queues", "dictation": "audio",
	}
}

// seedNounHomes gives a noun its home once. A noun that already says where it opens keeps
// that, also when the user chose "show".
func seedNounHomes(ctx context.Context, s *Store) error {
	for kind, home := range nounHomes() {
		rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil || rec.StringProp(domain.OpensOnProp) != "" {
			continue
		}
		if _, err := s.SetProperty(ctx, rec.Ref(), domain.OpensOnProp, home); err != nil {
			return err
		}
	}
	return nil
}

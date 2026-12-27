package store

import (
	"context"
	"errors"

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
		"noun": {
			{"name": domain.OpensOnProp, "type": string(domain.PropString)},
			{"name": domain.ShowPageProp, "type": string(domain.PropString), "description": "The page that shows a record of this noun when a link to it is followed, such as a dot: show (its record page), self (the custom page itself), custom:ID, or the name of a page. Several names with spaces: the first that lists the record."},
			{"name": domain.ShowPagesProp, "type": string(domain.PropJSON), "description": "Another page for links on one page, such as {\"tasks\": \"show\", \"page:my-page\": \"custom:other\"}."},
			{"name": domain.ShowInDotBarProp, "type": string(domain.PropEnum), "options": []string{domain.DotBarAlways, domain.DotBarLive, domain.DotBarNever}, "description": "If records of this noun are dots on the records they are linked to. live: only while it runs. dot.list and the record page have them in any case."},
		},
		"page": {templateProp("How the page is laid out. nav: its headings and sections in a list on the left, the text beside it.")},
		"view": {templateProp("How a view of shape show is laid out. nav: its sections in a list on the left, the content beside it.")},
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

func templateProp(description string) map[string]any {
	return map[string]any{"name": domain.TemplateProp, "type": string(domain.PropEnum), "options": domain.Templates(), "description": description}
}

// nounShowPages is where a link to a record goes, for the nouns with another page than the
// record page.
func nounShowPages() map[string]string {
	return map[string]string{"page": domain.HomeSelf, "question": "my_questions decisions", "decision": "decisions"}
}

// nounDotBars are the nouns that are not always dots: too many of them, or parts and settings
// of Bright itself.
func nounDotBars() map[string]string {
	out := make(map[string]string)
	for _, kind := range []string{
		"pane", "harness", "turn", "file", "code_file", "dir", "snippet", "attachment", "image", "clipboard", "answer", "step",
		"checklist_item", "check_in", "message", "change", "profile", "tag", "setting", "binding", "mode", "theme", "view",
		"noun", "rule", "scope", "verb", "filter_mode", "seed", "data_version", "provider_usage", "trusted_folder", "form_field",
		"cli_action", "extension", "integration", "system_source",
	} {
		out[kind] = domain.DotBarNever
	}
	return out
}

// seedNounHomes gives a noun its places once: where enter goes, where a link goes, and if it is
// a dot. A noun that already says so keeps that, also when the user chose "show".
func seedNounHomes(ctx context.Context, s *Store) error {
	for prop, values := range map[string]map[string]string{
		domain.OpensOnProp: nounHomes(), domain.ShowPageProp: nounShowPages(), domain.ShowInDotBarProp: nounDotBars(),
	} {
		for kind, value := range values {
			rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
			if err != nil || rec.StringProp(prop) != "" {
				continue
			}
			if _, err := s.SetProperty(ctx, rec.Ref(), prop, value); err != nil {
				return err
			}
		}
	}
	// Decision deci-027f941e: move existing stores that stamped pane=live onto never once,
	// leaving explicit "always" or later owner edits untouched.
	_, err := ApplySeedBatchOnce(ctx, s, "pane-dotbar-never-v1", "Default pane showInDotBar to never", "v1", func() (int, error) {
		ref := domain.Ref{Kind: "noun", ID: "pane"}
		rec, err := s.Get(ctx, ref)
		if errors.Is(err, ErrNotFound) {
			return 0, nil // the user removed this noun
		}
		if err != nil {
			return 0, err
		}
		if rec.StringProp(domain.ShowInDotBarProp) != domain.DotBarLive {
			return 0, nil
		}
		if _, err := s.SetProperty(ctx, ref, domain.ShowInDotBarProp, domain.DotBarNever); err != nil {
			return 0, err
		}
		return 1, nil
	})
	return err
}

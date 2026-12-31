package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
)

// nounHomes is where enter takes the records of the nouns that come with Mabuchii.
func nounHomes() map[string]string {
	return map[string]string{
		"pane": "by_pane", "turn": "by_pane", "question": "my_questions decisions", "decision": "decisions", "task": "tasks",
		"page": domain.HomeSelf, "summary_report": domain.HomeSource,
		"lane": "tasks pipelines", "message": "by_pane", "service": "by_pane",
		"worktree": "worktrees", "repo": "repos", "change": "whatsnew",
		"checklist": "checklists", "checklist_item": "checklists",
		"pipeline": "pipelines", "step": "pipelines", "run": "pipelines",
		"schedule": "schedules", "prompt": "prompts", "topic": "topics", domain.SystemSourceKind: "system",
		"setting": "config", "binding": "config", "mode": "config", "theme": "config",
		"profile": "config", "harness": "config", "pomodoro": "config", "filter_mode": "config",
		"noun": "nouns", "tag": "tags", "release": "releases", "queue": "queues", "queue_entry": "queues", "dictation": "audio", "provider_usage": "usage",
		"project": "project_review",
	}
}

// nounShowPages is where a link to a record goes, for the nouns with another page than the
// record page.
func nounShowPages() map[string]string {
	return map[string]string{"page": domain.HomeSelf, "question": "my_questions decisions", "decision": "decisions", "project": "project_review"}
}

// nounDotBars are the nouns that are not always dots: too many of them, or parts and settings
// of Mabuchii itself.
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
	if err != nil {
		return err
	}
	_, err = ApplySeedBatchOnce(ctx, s, "pane-turn-opens-on-bypane-v1", "Open panes and turns in By Pane", "v1", func() (int, error) {
		changed := 0
		homes := nounHomes()
		for _, kind := range []string{"pane", "turn"} {
			ref := domain.Ref{Kind: "noun", ID: kind}
			rec, err := s.Get(ctx, ref)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return changed, err
			}
			if rec.StringProp(domain.OpensOnProp) != "feed" {
				continue
			}
			if _, err := s.SetProperty(ctx, ref, domain.OpensOnProp, homes[kind]); err != nil {
				return changed, err
			}
			changed++
		}
		return changed, nil
	})
	if err != nil {
		return err
	}
	_, err = ApplySeedBatchOnce(ctx, s, "service-opens-on-bypane-v1", "Open services on their triggering pane in Panes", "v1", func() (int, error) {
		ref := domain.Ref{Kind: "noun", ID: "service"}
		rec, err := s.Get(ctx, ref)
		if errors.Is(err, ErrNotFound) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if rec.StringProp(domain.OpensOnProp) != "schedules" {
			return 0, nil
		}
		if _, err := s.SetProperty(ctx, ref, domain.OpensOnProp, "by_pane"); err != nil {
			return 0, err
		}
		return 1, nil
	})
	return err
}

package dispatch

import (
	"cmp"
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// tagProfile is the model profile that a tag brings along for a new agent: a tag in the prompt
// comes before the tags of the task.
func (d *Dispatcher) tagProfile(ctx context.Context, taskID, prompt string) string {
	book := d.store.TagBook(ctx)
	if id := book.Profile("turn", domain.ActingTags(prompt)); id != "" || taskID == "" {
		return id
	}
	task, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID})
	if err != nil {
		return ""
	}
	return book.Profile("task", task.ActingTags())
}

// launchProfile is the profile that a new pane starts with: the one that was named, or without a
// harness the one of a tag. A profile of another program than the one asked for does not count.
func (d *Dispatcher) launchProfile(ctx context.Context, args map[string]any) domain.Record {
	harness, id := strArg(args, "harness"), strArg(args, "profileId")
	if id == "" && harness == "" && strArg(args, "command") == "" {
		id = d.tagProfile(ctx, strArg(args, "taskId"), strArg(args, "prompt"))
	}
	if id == "" {
		return domain.Record{}
	}
	prof, err := d.store.Get(ctx, domain.Ref{Kind: "profile", ID: id})
	if err != nil || harness != "" && !strings.EqualFold(harness, prof.StringProp("harness")) {
		return domain.Record{}
	}
	return prof
}

// taskProgram is the program for an agent on a task, and its profile if it has one: what was asked
// for, the profile of a tag, that of the task, the default. A task always has a harness, also when
// nobody chose it, so a tag comes first.
func (d *Dispatcher) taskProgram(ctx context.Context, task domain.Record, args map[string]any, prompt string) (harness, profileID string) {
	harness, profileID = strArg(args, "harness"), strArg(args, "profileId")
	if harness != "" {
		return harness, profileID
	}
	profileID = cmp.Or(profileID, d.tagProfile(ctx, task.ID, prompt))
	if prof, err := d.store.Get(ctx, domain.Ref{Kind: "profile", ID: profileID}); err == nil && prof.StringProp("harness") != "" {
		return prof.StringProp("harness"), profileID
	}
	return cmp.Or(task.StringProp("harness"), d.store.DefaultHarness(ctx)), ""
}

func profileModel(prof domain.Record) string {
	if model := prof.StringProp("model"); domain.NamesModel(model) && !strings.EqualFold(prof.StringProp("harness"), "shell") {
		return model
	}
	return ""
}

// withProfileArgs adds the arguments of a profile to those of its program.
func withProfileArgs(spec *mux.HarnessSpec, prof domain.Record) *mux.HarnessSpec {
	extra := strings.TrimSpace(prof.StringProp("extraArgs"))
	if extra == "" || strings.EqualFold(prof.StringProp("harness"), "shell") {
		return spec
	}
	if spec == nil {
		own := mux.BuiltinHarness(prof.StringProp("harness"))
		spec = &own
	}
	spec.InteractiveArgs = strings.TrimSpace(spec.InteractiveArgs + " " + extra)
	return spec
}

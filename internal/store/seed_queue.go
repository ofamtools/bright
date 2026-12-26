package store

import (
	"context"

	"bright/internal/domain"
)

// queueNouns are a queue, what is in it, and the answers that steps keep.
func queueNouns() []domain.NounSchema {
	return []domain.NounSchema{
		{
			Kind: "queue", LabelProp: "title", Plural: "Queues", Icon: "≣", Color: "cyan",
			Description: "Gathers entries and starts a pipeline with them: at once, after a pause or by key.",
			Columns:     []string{"title", "starts", "held"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "description", Type: domain.PropText},
				{Name: "starts", Type: domain.PropEnum, Options: []string{domain.QueueAtOnce, domain.QueueAfterPause, domain.QueueByKey}, Default: domain.QueueByKey},
				{Name: "pauseSec", Type: domain.PropInt, Label: "Pause", Unit: "seconds", Description: "So long without a new entry"},
				{Name: "longestSec", Type: domain.PropInt, Label: "Longest Wait", Unit: "seconds", Description: "After the first entry is ready it starts at the latest then"},
				{Name: "readyPipelineId", Type: domain.PropRef, Label: "Makes an Entry Ready", TargetKind: "pipeline"},
				{Name: "runPipelineId", Type: domain.PropRef, Label: "Runs With the Entries", TargetKind: "pipeline"},
				{Name: "held", Type: domain.PropBool, Description: "Nothing starts until this is off"},
				{Name: "words", Type: domain.PropText, Description: "What an agent is told that wants to do this by itself"},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
			},
		},
		{
			Kind: "queue_entry", LabelProp: "title", Plural: "Queue Entries", Icon: "▪", Color: "cyan",
			Description: "One thing in a queue, such as a branch with its exact commit.",
			Columns:     []string{"title", "state", "queueId", "branch"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "queueId", Type: domain.PropRef, TargetKind: "queue"},
				{Name: "state", Type: domain.PropEnum, Options: domain.QueueEntryStates(), Default: domain.EntryGettingReady},
				{Name: "reason", Type: domain.PropText, Description: "Why it was given back, or why it waits"},
				{Name: "branch", Type: domain.PropString},
				{Name: "commit", Type: domain.PropString},
				{Name: "values", Type: domain.PropJSON},
				{Name: "text", Type: domain.PropText},
				{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
				{Name: "readyRunId", Type: domain.PropRef, Label: "Made Ready By", TargetKind: "run"},
				{Name: "runId", Type: domain.PropRef, Label: "Taken By", TargetKind: "run"},
				{Name: "readyAt", Type: domain.PropString, Label: "Ready At"},
			},
		},
		{
			Kind: "answer", LabelProp: "title", Plural: "Answers", Icon: "✓", Color: "emerald",
			Description: "What a step answered, about which commit or files, who said it and why.",
			Columns:     []string{"title", "answer", "stepId", "commit"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "answer", Type: domain.PropString},
				{Name: "reason", Type: domain.PropText},
				{Name: "stepId", Type: domain.PropRef, TargetKind: "step"},
				{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
				{Name: "commit", Type: domain.PropString},
				{Name: "files", Type: domain.PropString, Description: "A checksum of the files it is about"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "output", Type: domain.PropText},
			},
		},
	}
}

// runProperties are later fields of nouns that exist already.
func runProperties() map[string][]domain.PropertySpec {
	return map[string][]domain.PropertySpec{
		"step": {
			{Name: "answers", Type: domain.PropJSON, Description: "The answers that end the step, and where each one leads"},
			{Name: "notBy", Type: domain.PropJSON, Label: "Not By", Description: "Not the agent that did these steps"},
			{Name: "remember", Type: domain.PropEnum, Options: []string{domain.RememberCommit, domain.RememberFiles}, Description: "Keep the answer while this is the same"},
			{Name: "onlyWhenSent", Type: domain.PropBool, Label: "Only When Sent", Description: "Passed over until a step sends the work here"},
			{Name: "paneId", Type: domain.PropRef, TargetKind: "pane", Description: "An agent step goes to this pane while it is open"},
			{Name: "cleanEnv", Type: domain.PropBool, Label: "Clean Environment", Description: "A command gets no BRIGHT_ values"},
			{Name: "handoff", Type: domain.PropBool, Label: "Handoff", Description: "The agent has to leave a text for the next one: what was done, what is open, what to look at"},
			{Name: "model", Type: domain.PropString, Description: "The model that the program of the agent is started with. Empty: its own choice"},
			{Name: "whenDone", Type: domain.PropEnum, Label: "When Done", Options: []string{domain.WhenDoneKeep, domain.WhenDoneStop}, Default: domain.WhenDoneKeep, Description: "stop: the agent that Bright started for this step is shut down once it has said how the step ended, unless somebody typed into its pane"},
		},
		"pipeline": {
			{Name: "runs", Type: domain.PropEnum, Options: []string{domain.RunsAny, domain.RunsOne, domain.RunsAlone}, Default: domain.RunsAny, Description: "How many at a time: any, one, or alone without any other pipeline"},
			{Name: "afterRestart", Type: domain.PropEnum, Label: "After a Restart", Options: []string{domain.RestartLeave, domain.RestartAgain}, Default: domain.RestartLeave, Description: "What happens with a run that a restart of the daemon cut off"},
			{Name: "restartTimes", Type: domain.PropInt, Label: "Restart Times", Description: "At most so often"},
		},
		"repo": {
			{Name: "pushKey", Type: domain.PropPath, Label: "Key for Pushing", Description: "The file with the key that Bright pushes with. Without one: your own login"},
		},
		"run": {
			{Name: "steps", Type: domain.PropJSON, Description: "The steps it began with"},
			{Name: "values", Type: domain.PropJSON, Description: "What it was started with"},
			{Name: "memory", Type: domain.PropJSON, Description: "How often each step sent the work back"},
			{Name: "goesOnFrom", Type: domain.PropRef, Label: "Goes On From", TargetKind: "run", Description: "The run that a restart cut off"},
		},
	}
}

// seedRunProperties adds them to the saved nouns. It changes nothing else in them.
func seedRunProperties(ctx context.Context, s *Store) error {
	for kind, specs := range runProperties() {
		noun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			return err
		}
		have, _ := noun.Props["properties"].([]any)
		all := have
		for _, spec := range specs {
			if _, has := noun.NounSchema().PropertySpec(spec.Name); !has {
				all = append(all, spec)
			}
		}
		if len(have) == 0 || len(all) == len(have) {
			continue
		}
		if _, err := s.Patch(ctx, noun.Ref(), map[string]any{"properties": all}); err != nil {
			return err
		}
	}
	return nil
}

package store

import (
	"context"
	"maps"
	"slices"

	"bright/internal/domain"
)

// pageOfQueueHelp says how to fill the field by hand.
const pageOfQueueHelp = `How the page names things. One JSON object; leave out what you do not need. ` +
	`run: the name of a run, with values of its steps, as {{number.tag}}. entry: the word for one entry. ` +
	`groups: the titles of the groups, by taken, next, waits_for_you, given_back and stopped. ` +
	`notes: a line under a group, by the same names. results: words beside a step, by its ID, as {"take": "{{take.entryIds}} pictures"} (a list gives its count). makes: the noun that lists what the runs made. ` +
	`Example: {"entry": "Picture", "groups": {"next": "Goes next"}, "notes": {"waits_for_you": "the others go on without it"}}`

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
				{Name: "pauseSec", Type: domain.PropInt, Label: "Pause", Unit: "seconds", Default: domain.QueuePauseSec, Description: "So long without a new entry"},
				{Name: "longestSec", Type: domain.PropInt, Label: "Longest Wait", Unit: "seconds", Default: domain.QueueLongestSec, Description: "After the first entry is ready it starts at the latest then. 0: no limit"},
				{Name: "readyPipelineId", Type: domain.PropRef, Label: "Makes an Entry Ready", TargetKind: "pipeline"},
				{Name: "runPipelineId", Type: domain.PropRef, Label: "Runs With the Entries", TargetKind: "pipeline"},
				{Name: "held", Type: domain.PropBool, Description: "Nothing starts until this is off, and what is at work stops before its next step"},
				{Name: "startNow", Type: domain.PropBool, Label: "Start Now", Description: "Starts with what is ready, without the pause. Off again when it has started"},
				{Name: "startNowAt", Type: domain.PropString, Label: "Start Asked For At"},
				{Name: "words", Type: domain.PropText, Description: "What an agent is told that wants to do this by itself"},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
				{Name: "page", Type: domain.PropJSON, Label: "Words on the Page", Description: pageOfQueueHelp},
			},
		},
		{
			Kind: "queue_entry", LabelProp: "title", Plural: "Queue Entries", Icon: "▪", Color: "cyan",
			Description: "One thing in a queue, such as a branch.",
			Columns:     []string{"title", "state", "queueId", "branch"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "queueId", Type: domain.PropRef, TargetKind: "queue"},
				{Name: "state", Type: domain.PropEnum, Options: domain.QueueEntryStates(), Default: domain.EntryGettingReady},
				{Name: "stateSince", Type: domain.PropString, Label: "State Since"},
				{Name: "reason", Type: domain.PropText, Description: "Why it was given back, or why it waits. The first line is the short reason"},
				{Name: "tries", Type: domain.PropJSON, Label: "How It Was Found Out", Description: `A list of {"what": text, "ok": true or false, "result": text, "seconds": number}`},
				{Name: "told", Type: domain.PropText, Description: "What became of the message to the one who handed it in"},
				{Name: "tellAgainAt", Type: domain.PropString, Label: "Told Again At", Description: "That message did not arrive, and Bright sends it again then"},
				{Name: "branch", Type: domain.PropString},
				{Name: "commit", Type: domain.PropString, Description: "The commit with which it was last asked to be made ready"},
				{Name: "readyCommit", Type: domain.PropString, Label: "Ready For", Description: "The commit that is ready, and that a run takes. When the branch has a newer one by then, it is made ready again"},
				{Name: "path", Type: domain.PropDir, Label: "Folder", Description: "Where it was handed in"},
				{Name: "values", Type: domain.PropJSON},
				{Name: "text", Type: domain.PropText},
				{Name: "handoff", Type: domain.PropText, Description: "What was done, what is open or not tested, and what to look at"},
				{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
				{Name: "readyRunId", Type: domain.PropRef, Label: "Made Ready By", TargetKind: "run"},
				{Name: "runId", Type: domain.PropRef, Label: "Taken By", TargetKind: "run"},
				{Name: "handedInAt", Type: domain.PropString, Label: "Handed In At"},
				{Name: "askedAt", Type: domain.PropString, Label: "Getting Ready Since", Description: "Only the run that was started with this value makes it ready"},
				{Name: "readyAt", Type: domain.PropString, Label: "Ready At"},
				{Name: "offeredAt", Type: domain.PropString, Label: "Offered At", Description: "When the queue last started with it. The run has the same value"},
				{Name: "sendingAt", Type: domain.PropString, Label: "Going Out Since", Description: "A push with it has begun, so it cannot be given back any more"},
				{Name: "goesAlong", Type: domain.PropBool, Label: "Goes Along", Description: "It goes with the next ones, and starts nothing by itself"},
				{Name: "timesAgain", Type: domain.PropInt, Label: "Times Made Ready Again"},
				{Name: "replacesId", Type: domain.PropRef, Label: "Earlier Hand-in", TargetKind: "queue_entry", Description: "The hand-in of the same branch before this one, with its reason and how it was found out"},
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
				{Name: "branch", Type: domain.PropString},
				{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
				{Name: "repo", Type: domain.PropDir, Label: "Git Folder", Description: "The .git folder that all worktrees of the repo share. The commit is in it"},
				{Name: "files", Type: domain.PropString, Description: "A checksum of the files it is about"},
				{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
				{Name: "harness", Type: domain.PropRef, TargetKind: "harness"},
				{Name: "output", Type: domain.PropText},
				{Name: "handoff", Type: domain.PropText, Description: "What the next one has to know"},
				{Name: "byPerson", Type: domain.PropBool, Label: "By You", Description: "You let the step pass, and no agent read it"},
				{Name: "replacedById", Type: domain.PropRef, Label: "Newer Answer", TargetKind: "answer", Description: "What the step said later about the same commit or files. That one counts"},
			},
		},
	}
}

// runsHelp says what the field runs of a pipeline means, and runsHelpOld is how it was said first.
const (
	runsHelp    = "How many at a time. any: as many as are started. one: one of this pipeline. alone: it begins at the first moment when no other pipeline is at work, and the others wait until it is done. While it waits itself, they go on"
	runsHelpOld = "How many at a time: any, one, or alone without any other pipeline"
)

// runProperties are later fields of nouns that exist already.
func runProperties() map[string][]domain.PropertySpec {
	return map[string][]domain.PropertySpec{
		"queue": {
			{Name: "waitForOthers", Type: domain.PropBool, Label: "Wait for the Others", Default: true, Description: "When one entry is ready and others are still getting ready, it waits for them, so that they go out together. At most the longest wait. Off: only the pause counts"},
		},
		"queue_entry": {
			{Name: "failsOn", Type: domain.PropString, Label: "Fails On", Description: "The run failed on this branch alone too, so the entry is not to blame. It is ready again by itself when that branch has another commit"},
			{Name: "failsOnCommit", Type: domain.PropString, Label: "Fails On Commit", Description: "The commit that this branch had then"},
		},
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
			{Name: "runs", Type: domain.PropEnum, Options: []string{domain.RunsAny, domain.RunsOne, domain.RunsAlone}, Default: domain.RunsAny, Description: runsHelp},
			{Name: "afterRestart", Type: domain.PropEnum, Label: "After a Restart", Options: []string{domain.RestartLeave, domain.RestartAgain}, Default: domain.RestartLeave, Description: "What happens with a run that a restart of the daemon cut off"},
			{Name: "restartTimes", Type: domain.PropInt, Label: "Restart Times", Description: "At most so often"},
			{Name: "needs", Type: domain.PropJSON, Label: "Needs", Description: "The names of the values that a run cannot begin without"},
		},
		"repo": {
			{Name: "pushKey", Type: domain.PropFile, Label: "Key for Pushing", Description: "The file with the key that Bright pushes with. Without one: your own login"},
		},
		"run": {
			{Name: "steps", Type: domain.PropJSON, Description: "The steps it began with"},
			{Name: "values", Type: domain.PropJSON, Description: "What it was started with"},
			{Name: "memory", Type: domain.PropJSON, Description: "How often each step sent the work back"},
			{Name: "goesOnFrom", Type: domain.PropRef, Label: "Goes On From", TargetKind: "run", Description: "The run that a restart cut off"},
			{Name: "goesOnAs", Type: domain.PropRef, Label: "Goes On As", TargetKind: "run", Description: "The run that goes on from it after a restart"},
			{Name: "replacedById", Type: domain.PropRef, Label: "Newer Run", TargetKind: "run", Description: "The run that took its place while it waited for its turn"},
			{Name: "restarts", Type: domain.PropInt, Label: "Began Again", Description: "How often it began with its first step again after a restart"},
			{Name: "heldByQueueId", Type: domain.PropRef, Label: "Held By", TargetKind: "queue", Description: "The queue that paused it. It goes on when the queue does"},
			{Name: "waitsSince", Type: domain.PropDateTime, Label: "Waits Since", Description: "When it began to wait for its turn, if a restart gave it a new record since"},
			{Name: "startedByRunId", Type: domain.PropRef, Label: "Started By", TargetKind: "run", Description: "The run that started this one"},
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
		all, better := correctRunsHelp(have)
		for _, spec := range specs {
			if _, has := noun.NounSchema().PropertySpec(spec.Name); !has {
				all = append(all, spec)
			}
		}
		if len(have) == 0 || len(all) == len(have) && !better {
			continue
		}
		if _, err := s.Patch(ctx, noun.Ref(), map[string]any{"properties": all}); err != nil {
			return err
		}
	}
	return nil
}

// correctRunsHelp gives the field runs its new help, unless the user wrote another one.
func correctRunsHelp(have []any) (all []any, changed bool) {
	all = slices.Clone(have)
	for i, item := range all {
		if spec, ok := item.(map[string]any); ok && spec["name"] == "runs" && spec["description"] == runsHelpOld {
			spec = maps.Clone(spec)
			spec["description"] = runsHelp
			all[i], changed = spec, true
		}
	}
	return all, changed
}

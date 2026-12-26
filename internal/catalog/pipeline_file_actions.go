package catalog

// pipelineFileActions read pipelines from a file.
func pipelineFileActions() []ActionSpec {
	return notBuilt([]ActionSpec{
		{
			ID: "pipeline.read_file", Noun: "pipeline", Verb: "read_file", Tier: "atomic", Mode: "normal",
			Title: "Read pipelines from a file", ShortLabel: "read from a file",
			Description: "Add the pipelines, steps and queues of a file that are not there yet. What you changed stays.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true},
			},
		},
	})
}

package catalog

// pipelineFileActions read pipelines from a file.
func pipelineFileActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "pipeline.read_file", Noun: "pipeline", Verb: "read_file", Tier: "atomic", Mode: "normal",
			Title: "Read pipelines from a file", ShortLabel: "read from a file",
			Description: "Add the pipelines, steps, queues, nouns and tags of a file that are not there. What is there stays as it is, and a pipeline that is there gets no steps. What you deleted comes back, because you ask for it here. Bright never reads a file again by itself.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true, Description: "A JSON file with the parts pipelines, steps, queues, nouns and tags. Each field has the name that it has on the record, and a pipeline has its steps in order"},
			},
		},
	}
}

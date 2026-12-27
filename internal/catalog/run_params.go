package catalog

// runParams are the later parameters of pipeline.run.
func runParams() []ParamSpec {
	return []ParamSpec{
		{Name: "values", Type: "json", Description: "Values that the steps can read as {{name}}, as a JSON object"},
		{Name: "wait", Type: "bool", Default: "true", Description: "Answer when the run has ended. With false: as soon as it is there"},
		{Name: "after", Type: "json", Description: "A JSON list of the IDs of pipelines. The run waits only until none of these is at work, whatever else runs, and they wait for it. Without it: as the pipeline says"},
	}
}

// pasteParams say what is pasted, and where among the tasks.
func pasteParams() []ParamSpec {
	return []ParamSpec{
		{Name: "kind", Type: "ref", TargetKind: "noun"},
		{Name: "id", Type: "ref", TargetKindFrom: "kind"},
		{Name: "afterId", Type: "ref", TargetKind: "task", Description: "Optional task ID to insert the pasted task directly after"},
		{Name: "parentId", Type: "ref", TargetKind: "task", Description: "Optional task ID to insert the pasted task into, as its first subtask"},
		{Name: "text", Type: "string", Description: "Optional text to paste as a new task"},
	}
}

package catalog

// answerParams are the parameters of pipeline.complete_step for a step that has answers.
func answerParams() []ParamSpec {
	return []ParamSpec{
		{Name: "answer", Type: "string", Description: "One of the answers of the step. A step that has answers ends only with one of them"},
		{Name: "reason", Type: "string", Stdin: true, Description: "Why, for the step that gets the work next: a file, or the text itself. On the command line, - reads it from standard input"},
	}
}

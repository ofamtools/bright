package catalog

// answerParams are the parameters of pipeline.complete_step for a step that ends only with what it asks for.
func answerParams() []ParamSpec {
	return []ParamSpec{
		{Name: "answer", Type: "string", Description: "One of the answers of the step. A step that has answers ends only with one of them"},
		{Name: "reason", Type: "string", Stdin: true, Description: "Why, for the step that gets the work next: a file, or the text itself. On the command line, - reads it from standard input"},
		{Name: "handoff", Type: "string", Description: "For the agent that goes on with the work: what was done, what is open and what to look at. A file, or the text itself. Some steps end only with it"},
	}
}

package catalog

// answerParams are the later parameters of pipeline.complete_step.
func answerParams() []ParamSpec {
	return []ParamSpec{
		{Name: "answer", Type: "string", Description: "Not built yet. One of the answers of the step"},
		{Name: "reason", Type: "string", Description: "Not built yet. Why, for the step that gets the work back"},
	}
}

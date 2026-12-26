package catalog

// runParams are the later parameters of pipeline.run.
func runParams() []ParamSpec {
	return []ParamSpec{{Name: "values", Type: "json", Description: "Values that the steps can read as {{name}}, as a JSON object"}}
}

package catalog

// notBuilt marks actions that have their name and their place, and answer that they are not
// built yet. Every list says it too. Whoever builds a group takes the call away.
func notBuilt(specs []ActionSpec) []ActionSpec {
	for i := range specs {
		specs[i].NotBuilt = true
		specs[i].Title = "Not built yet: " + specs[i].Title
		specs[i].Description = "Not built yet. " + specs[i].Description
	}
	return specs
}

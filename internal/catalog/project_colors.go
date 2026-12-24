package catalog

// projectAutoColors lists distinct, dark-and-light-readable project colors used for
// automatic assignment. Warning orange (#FF5C1A) and focus pink (#FF2E97) are excluded.
var projectAutoColors = []string{
	"cyan",
	"violet",
	"emerald",
	"amber",
	"rose",
	"blue",
	"teal",
	"indigo",
	"magenta",
	"crimson",
	"lime",
	"gold",
	"jade",
	"plum",
	"sky",
	"orchid",
}

// ProjectAutoColors returns the automatic project color choices in selection order.
func ProjectAutoColors() []string {
	out := make([]string, len(projectAutoColors))
	copy(out, projectAutoColors)
	return out
}

// ProjectColorOptions returns all editable enum options for noun:project's color property.
func ProjectColorOptions() []string {
	out := make([]string, 0, len(projectAutoColors)+1)
	out = append(out, projectAutoColors...)
	out = append(out, "pink")
	return out
}

func projectColorOptions() []string { return ProjectColorOptions() }

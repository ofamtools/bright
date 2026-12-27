package domain

// TracksOf lists the tasks that lanes, runs and others are linked to as what they work for, in the order
// of the links. It leaves out records that keep does not want.
func TracksOf(links []Relation, keep func(Ref) bool) map[Ref][]string {
	out := map[Ref][]string{}
	add := func(ref, task Ref) {
		if task.Kind == "task" && keep(ref) {
			out[ref] = append(out[ref], task.ID)
		}
	}
	for _, rel := range links {
		if rel.Edge == "tracks" {
			add(rel.From, rel.To)
			add(rel.To, rel.From)
		}
	}
	return out
}

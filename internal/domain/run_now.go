package domain

// RunNow is a run, or the one that goes on from it after a restart. A run names the next one before
// that has its record, so until then it is still the run itself. find gives the run with an ID.
func RunNow(run Record, find func(id string) (Record, bool)) Record {
	seen := map[string]bool{run.ID: true}
	for {
		id := run.StringProp("goesOnAs")
		next, there := Record{}, false
		if id != "" && !seen[id] {
			next, there = find(id)
		}
		if !there {
			return run
		}
		seen[id], run = true, next
	}
}

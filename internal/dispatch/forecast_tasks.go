package dispatch

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

func forecastTask(now shownNow, args map[string]any) (Forecast, bool) {
	if strArg(args, "title") == "" {
		return Forecast{}, false
	}
	return now.newTask(strArg(args, "parentId"), false, args)
}

func forecastSubtask(now shownNow, args map[string]any) (Forecast, bool) {
	if _, ok := now.task(args); !ok {
		return Forecast{}, false
	}
	return now.newTask(strArg(args, "id"), true, args)
}

func (n shownNow) newTask(parentID string, needsParent bool, args map[string]any) (Forecast, bool) {
	ref := domain.Ref{Kind: "task", ID: cmp.Or(strArg(args, newIDArg), domain.NewID("task"))} // who asks can know it already
	props := newTaskProps(n.Record, parentID, needsParent, args)
	var parents []domain.Ref
	if parentID != "" {
		parents = append(parents, domain.Ref{Kind: "task", ID: parentID})
	}
	explicit := append([]string{domain.FormatValue(props["projectId"])}, parseStringListArg(args["projectId"])...)
	change, ok := n.making(ref, n.schema("task"), props, explicit, parents, false)
	if !ok {
		return Forecast{}, false
	}
	for _, parent := range parents {
		change = change.Link(ref, "child_of", parent)
	}
	args = maps.Clone(args)
	args[newIDArg] = ref.ID
	return Forecast{change: change, args: args, did: "Created " + short(domain.Record{Kind: "task", ID: ref.ID, Props: props}.Title(), 40)}, true
}

// forecastToday turns the mark of one day over. Both ways are safe to save later: the change is
// refused when the marks are not the same any more.
func forecastToday(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.task(args)
	if !ok {
		return Forecast{}, false
	}
	date := strArg(args, "date")
	if date == "" {
		date = now.at.Local().Format("2006-01-02")
	}
	args = maps.Clone(args)
	args["date"] = date
	remaining, had := removeDate(rec.Props["todayHistory"], date)
	if had || rec.StringProp("todayDate") == date {
		if boolArg(args, "ensure", false) {
			return Forecast{}, false
		}
		last := ""
		if len(remaining) > 0 {
			last = remaining[len(remaining)-1]
		}
		change := optimistic.Setting(rec, map[string]any{"todayDate": last, "todayHistory": remaining})
		return Forecast{change: change, args: args, did: "Removed " + short(rec.Title(), 40) + " from Today"}, true
	}
	day := domain.NewDayTasks(now.List("task"), date, now.on(domain.IncludeSubtasksSetting))
	if _, inherits := day.MarkedAbove(rec.ID); inherits {
		return Forecast{}, false
	}
	set := map[string]any{"todayDate": date, "todayHistory": appendUniqueDate(rec.Props["todayHistory"], date)}
	if boolArg(args, "temporary", false) {
		set["temporary"] = true
	}
	return Forecast{change: optimistic.Setting(rec, set), args: args, did: "Marked " + short(rec.Title(), 40) + " for Today"}, true
}

func forecastNextStatus(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.task(args)
	if !ok {
		return Forecast{}, false
	}
	next := domain.NextListState(listStates(now.Record, rec), rec.StringProp("status"))
	change, more := now.withStatus(rec, next.Name, next.Terminal && now.on("task.cascade_done"))
	return Forecast{change: change, args: args, did: statusDid(rec, next.Name, more)}, true
}

func forecastStatus(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.task(args)
	status := strArg(args, "status")
	if !ok || status == "" { // it opens the picker
		return Forecast{}, false
	}
	states := listStates(now.Record, rec)
	if matched, ok := domain.FindListState(states, status); ok {
		status = matched.Name
	}
	change, more := now.withStatus(rec, status, domain.IsTerminalState(states, status) && now.on("task.cascade_done"))
	return Forecast{change: change, args: args, did: statusDid(rec, status, more)}, true
}

func forecastComplete(now shownNow, args map[string]any) (Forecast, bool) {
	rec, ok := now.task(args)
	if !ok {
		return Forecast{}, false
	}
	status := strArg(args, "status")
	if status == "" {
		status = terminalStateName(listStates(now.Record, rec))
	}
	change, more := now.withStatus(rec, status, boolArg(args, "cascadeSubtasks", true))
	return Forecast{change: change, args: args, did: "Completed " + short(rec.Title(), 40) + andMore(more)}, true
}

// withStatus gives a task another status, and ends the subtasks with it when cascade says so.
func (n shownNow) withStatus(rec domain.Record, status string, cascade bool) (change optimistic.Change, more int) {
	change = optimistic.Setting(rec, map[string]any{"status": status})
	if !cascade {
		return change, 0
	}
	for _, sub := range n.subtasks(rec) {
		states := listStates(n.Record, sub)
		if sub.ID == rec.ID || domain.IsTerminalState(states, sub.StringProp("status")) {
			continue
		}
		change = change.Follow(sub, map[string]any{"status": endState(states, status)})
		more++
	}
	return change, more
}

// subtasks are all tasks below rec, and rec.
func (n shownNow) subtasks(rec domain.Record) []domain.Record {
	return domain.TaskSubtreePostOrder(slices.Clone(n.List("task")), rec.ID, nil)
}

func statusDid(rec domain.Record, status string, more int) string {
	return short(rec.Title(), 40) + ": " + status + andMore(more)
}

func andMore(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (+%d below)", n)
}

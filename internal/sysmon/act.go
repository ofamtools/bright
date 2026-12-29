package sysmon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// shownPaths is how many paths a question names one by one.
const shownPaths = 5

var errChanged = errors.New("it is not what the question showed any more, so nothing was done. Look again and ask again")

// Plan measures one thing again and says exactly what an action would do. It changes nothing.
func (m *Monitor) Plan(ctx context.Context, look Look, disk Disk, ask domain.SystemAsk) (domain.SystemPlan, error) {
	switch ask.Verb {
	case domain.SystemStop, domain.SystemKill:
		return m.planProgram(ctx, look, ask)
	case domain.SystemFree, domain.SystemTrim:
		plan, _, err := m.planPlace(ctx, look, disk, ask)
		return plan, err
	}
	return domain.SystemPlan{}, fmt.Errorf("Bright cannot %q here", ask.Verb)
}

func (m *Monitor) planProgram(ctx context.Context, look Look, ask domain.SystemAsk) (domain.SystemPlan, error) {
	plan := domain.SystemPlan{Ask: ask}
	m.mu.Lock()
	m.openedAt = time.Time{} // an old answer is not good enough to act on
	asked, nicely := m.asked[ask.PID]
	m.mu.Unlock()
	t, err := m.tree(ctx, look)
	if err != nil {
		return plan, err
	}
	p, runs := t.program(ask.PID)
	switch {
	case !runs:
		return plan, fmt.Errorf("no program with pid %d runs now", ask.PID)
	case !ask.Started.IsZero() && !ask.Started.Truncate(time.Second).Equal(p.Started.Truncate(time.Second)):
		return plan, fmt.Errorf("pid %d is another program now (%s, started %s), so nothing was done", ask.PID, programName(p), p.Started.Format("15:04:05"))
	}
	row, ok := domain.FindSystemRow(t.rows(), func(r domain.SystemRow) bool { return r.PID == ask.PID })
	if !ok {
		return plan, errChanged
	}
	if row.Safety == domain.SystemKeep || !row.Offers(domain.SystemStop) {
		return plan, fmt.Errorf("Bright does not stop %s: %s", row.Name, lowerFirst(row.Reason))
	}
	if ask.Verb == domain.SystemKill && (!nicely || !asked.Equal(p.Started)) {
		return plan, fmt.Errorf("%s was not asked to stop yet: that comes first", row.Name)
	}
	plan.Ask.Started, plan.Row, plan.Bytes = p.Started, row, row.OwnBytes
	plan.Exe = executable(p)
	plan.Head, plan.Text = programText(plan, look.Now)
	return plan, nil
}

func programText(plan domain.SystemPlan, now time.Time) (head, text string) {
	r := plan.Row
	head = fmt.Sprintf("pid %d · runs %s · %s", r.PID, ago(now.Sub(r.Started)), r.Belongs)
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s.\n", r.Safety, lowerFirst(r.Reason))
	if r.Loses != "" {
		b.WriteString(r.Loses + "\n")
	}
	if n := r.Count(); n > 0 {
		fmt.Fprintf(&b, "%s below it can end too, or go on alone.\n", count(n, "program"))
	}
	fmt.Fprintf(&b, "%s. It uses %s of memory and %s of the processor.\n", r.Purpose, domain.SystemSize(r.OwnBytes), domain.SystemPercent(r.CPU))
	if plan.Ask.Verb == domain.SystemKill {
		b.WriteString("It did not end when it was asked. Force gives it no time to save anything.")
	} else {
		b.WriteString("It is asked to end, and can save its work first.")
	}
	return head, b.String()
}

// clearing is how a place is cleared, after its question.
type clearing struct {
	do    func(context.Context) error
	again func(context.Context) (uint64, error) // the size now
	inUse func(context.Context) string          // what uses it right now, or ""
}

func (m *Monitor) planPlace(ctx context.Context, look Look, disk Disk, ask domain.SystemAsk) (domain.SystemPlan, clearing, error) {
	plan := domain.SystemPlan{Ask: ask}
	var how clearing
	t, err := m.tree(ctx, look)
	if err != nil {
		return plan, how, fmt.Errorf("Bright cannot see what is in use: %w", err)
	}
	m.mu.Lock()
	m.dirsAt = time.Time{} // an old answer is not good enough to act on
	m.mu.Unlock()
	g := m.guard(look, disk, t, m.workDirs(ctx, look.Now))
	source, id, _ := strings.Cut(ask.Row, ":")
	var tool domain.SystemSource
	if source == domain.SystemBright {
		i := slices.IndexFunc(disk.Places, func(p Place) bool { return p.ID == id })
		if i < 0 {
			return plan, how, errChanged
		}
		p := disk.Places[i]
		u, err := m.size(ctx, p.Paths)
		if err != nil {
			return plan, how, err
		}
		plan.Row, plan.Paths, plan.Bytes = g.judgePlace(p, u), p.Paths, u.Bytes
		how.do = p.Clear
		how.again = func(ctx context.Context) (uint64, error) {
			u, err := m.size(ctx, p.Paths)
			return u.Bytes, err
		}
	} else {
		i := slices.IndexFunc(disk.Sources, func(s domain.SystemSource) bool { return s.ID == source && s.Enabled })
		if i < 0 || strings.HasPrefix(id, "-") {
			return plan, how, errChanged
		}
		tool = disk.Sources[i]
		one := func(ctx context.Context) (fact, error) {
			facts, err := m.ask(ctx, tool, tool.One, id, "")
			if err != nil {
				return fact{}, fmt.Errorf("%s: %w", tool.Title, err)
			}
			if len(facts) != 1 || facts[0].ID != id {
				return fact{}, fmt.Errorf("%s answered about something else than %s", tool.Title, id)
			}
			return facts[0], nil
		}
		f, err := one(ctx)
		if err != nil {
			return plan, how, err
		}
		plan.Row, plan.Paths, plan.Bytes = g.judge(tool, f), f.Paths, f.Bytes
		command := tool.Free
		if ask.Verb == domain.SystemTrim {
			command = tool.Trim
		}
		plan.Command = strings.Join(fill(command, id), " ")
		how.do = func(ctx context.Context) error {
			_, err := m.run(ctx, tool, command, id)
			return err
		}
		how.again = func(ctx context.Context) (uint64, error) {
			f, err := one(ctx)
			return f.Bytes, err
		}
	}
	if plan.Row.Safety == domain.SystemKeep || !plan.Row.Offers(ask.Verb) {
		return plan, how, fmt.Errorf("Bright does not %s %s: %s", ask.Verb, plan.Row.Name, lowerFirst(plan.Row.Reason))
	}
	if ask.Verb == domain.SystemTrim {
		if plan.Paths, plan.Bytes, err = m.dryRun(ctx, tool, id); err != nil {
			return plan, how, err
		}
		if len(plan.Paths) == 0 {
			return plan, how, fmt.Errorf("nothing in %s is old enough to go", plan.Row.Name)
		}
		for _, path := range plan.Paths {
			if why := g.keepsPath(path); why != "" {
				return plan, how, fmt.Errorf("Bright does not trim %s: %s", plan.Row.Name, lowerFirst(why))
			}
		}
	}
	how.inUse = func(ctx context.Context) string {
		return m.usesNow(ctx, look, func(g guard) string {
			used := g.usedBy(plan.Paths)
			if ask.Verb == domain.SystemFree {
				used = cmp.Or(used, g.busy(tool, id))
			}
			return used
		})
	}
	if ask.Verb == domain.SystemTrim {
		plan.Row.Reason = also(plan.Row.Reason, g.usedBy(plan.Paths))
	}
	plan.Paths = slices.Sorted(slices.Values(plan.Paths))
	plan.Real = make([]string, len(plan.Paths))
	for i, path := range plan.Paths {
		if plan.Real[i], err = m.machine.Real(path); err != nil {
			return plan, how, fmt.Errorf("%s: %w", domain.ShortCwd(path), err)
		}
	}
	plan.Head, plan.Text = placeText(plan)
	return plan, how, nil
}

// usesNow looks at the programs again, and at nothing that takes long.
func (m *Monitor) usesNow(ctx context.Context, look Look, used func(guard) string) string {
	var t *tree
	if programs, err := m.machine.Programs(ctx); err == nil {
		t = newTree(look, programs, m.cores, nil)
	}
	dirs, _ := m.machine.Dirs(ctx) // nil says that nobody knows
	return used(m.guard(look, Disk{}, t, dirs))
}

// dryRun asks the tool what a trim would remove.
func (m *Monitor) dryRun(ctx context.Context, src domain.SystemSource, id string) ([]string, uint64, error) {
	answer, err := m.run(ctx, src, src.Plan, id)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", src.Title, err)
	}
	var parsed any
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return nil, 0, fmt.Errorf("%s: its plan is not JSON: %w", src.Title, err)
	}
	bytes, _ := declared(parsed, src.PlanFields["bytes"]).(float64)
	return domain.Strings(declared(parsed, src.PlanFields["paths"])), uint64(max(0, bytes)), nil
}

func placeText(plan domain.SystemPlan) (head, text string) {
	r := plan.Row
	head = domain.SystemSize(plan.Bytes) + " · known by " + r.Belongs
	var b strings.Builder
	what := "This removes:\n"
	if plan.Ask.Verb == domain.SystemTrim {
		what = "This removes only what is too old:\n"
	}
	b.WriteString(what)
	for i, path := range plan.Paths {
		if i == shownPaths && len(plan.Paths) > shownPaths+1 {
			fmt.Fprintf(&b, "and %d more\n", len(plan.Paths)-i)
			break
		}
		b.WriteString(domain.ShortCwd(path) + "\n")
	}
	fmt.Fprintf(&b, "%s: %s.\n", r.Safety, lowerFirst(r.Reason))
	if r.Loses != "" {
		b.WriteString(r.Loses + "\n")
	}
	if plan.Command != "" {
		b.WriteString("Runs: " + plan.Command)
	}
	return head, b.String()
}

var howLong = regexp.MustCompile(`\d+ (minute|hour|day)s?|a moment`)

// sameAsShown refuses when anything that the question said is different now. Times and sizes may
// move on; what it is, how safe it is, why, and what is lost may not.
func sameAsShown(shown, now domain.SystemPlan) error {
	below := func(r domain.SystemRow) []string {
		var out []string
		var walk func([]domain.SystemRow)
		walk = func(rows []domain.SystemRow) {
			for _, c := range rows {
				out = append(out, fmt.Sprint(c.PID, c.Name, c.Started.Unix()))
				walk(c.Children)
			}
		}
		walk(r.Children)
		slices.Sort(out)
		return out
	}
	kind := func(reason string) string { return howLong.ReplaceAllString(reason, "") }
	a, b := shown.Row, now.Row
	what := ""
	switch {
	case a.Name != b.Name || shown.Exe != now.Exe:
		what = "it is another program"
	case a.Belongs != b.Belongs:
		what = "it belongs to " + b.Belongs
	case a.Safety != b.Safety || kind(a.Reason) != kind(b.Reason):
		what = "it is " + b.Safety + ": " + lowerFirst(b.Reason)
	case a.Loses != b.Loses:
		what = "something else is lost: " + lowerFirst(b.Loses)
	case !slices.Equal(below(a), below(b)):
		what = "other programs run below it"
	case !slices.Equal(shown.Paths, now.Paths) || !slices.Equal(shown.Real, now.Real):
		what = "other paths would go"
	case shown.Command != now.Command:
		what = "another command would run"
	default:
		return nil
	}
	return fmt.Errorf("%w. Now %s", errChanged, what)
}

// Do carries out a plan that the person agreed to. It makes the plan again first, and does
// nothing when that is not the same.
func (m *Monitor) Do(ctx context.Context, look Look, disk Disk, agreed domain.SystemPlan) (domain.SystemDone, error) {
	if agreed.Row.PID > 0 {
		return m.stop(ctx, look, agreed)
	}
	plan, how, err := m.planPlace(ctx, look, disk, agreed.Ask)
	if err != nil {
		return domain.SystemDone{}, err
	}
	if len(agreed.Paths) == 0 {
		return domain.SystemDone{}, errChanged
	}
	if err := sameAsShown(agreed, plan); err != nil {
		return domain.SystemDone{}, err
	}
	// The last look, right before it goes: measuring took a while.
	if used := how.inUse(ctx); !strings.Contains(plan.Row.Reason, used) {
		return domain.SystemDone{}, fmt.Errorf("%w. %s", errChanged, used)
	}
	before := plan.Row.Bytes
	failed := how.do(ctx)
	after, err := how.again(ctx)
	done := domain.SystemDone{Failed: failed != nil}
	if after < before {
		done.Freed = before - after
	}
	m.remember(agreed.Row, after, err)
	switch {
	case failed != nil:
		done.Text = fmt.Sprintf("%s: %v. Freed %s", plan.Row.Name, failed, domain.SystemSize(done.Freed))
	case err != nil:
		done.Text = fmt.Sprintf("%s is done, but its size now is not known: %v", plan.Row.Name, err)
	case done.Freed == 0:
		done.Text = plan.Row.Name + ": nothing was freed"
	default:
		done.Text = fmt.Sprintf("Freed %s of %s, %s", domain.SystemSize(done.Freed), domain.SystemSize(before), plan.Row.Name)
	}
	return done, nil
}

// remember puts the new size in the list, so that it does not show the old one until later.
func (m *Monitor) remember(row domain.SystemRow, bytes uint64, err error) {
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, id, _ := strings.Cut(row.ID, ":")
	got := m.sizes[row.Source]
	if u, ok := got.Places[id]; ok {
		u.Bytes = bytes
		got.Places = maps.Clone(got.Places) // somebody may be reading the old one
		got.Places[id] = u
	}
	got.Facts = slices.Clone(got.Facts)
	for i := range got.Facts {
		if got.Facts[i].ID == id {
			got.Facts[i].Bytes = bytes
		}
	}
	m.sizes[row.Source] = got
	m.save()
}

func (m *Monitor) stop(ctx context.Context, look Look, agreed domain.SystemPlan) (domain.SystemDone, error) {
	plan, err := m.planProgram(ctx, look, agreed.Ask)
	if err != nil {
		return domain.SystemDone{}, err
	}
	if err := sameAsShown(agreed, plan); err != nil {
		return domain.SystemDone{}, err
	}
	before, err := m.machine.Programs(ctx)
	if err != nil {
		return domain.SystemDone{}, err
	}
	// The last look, right before the signal.
	if p, ok := find(before, plan.Row.PID); !ok || !p.Started.Equal(plan.Ask.Started) {
		return domain.SystemDone{}, errChanged
	}
	force := plan.Ask.Verb == domain.SystemKill
	if err := m.machine.Signal(plan.Row.PID, force); err != nil {
		return domain.SystemDone{}, fmt.Errorf("%s could not be stopped: %w", plan.Row.Name, err)
	}
	m.mu.Lock()
	m.asked[plan.Row.PID] = plan.Ask.Started
	m.mu.Unlock()
	for end := time.Now().Add(look.StopWait); ; {
		select {
		case <-ctx.Done():
			return domain.SystemDone{}, ctx.Err()
		case <-time.After(min(250*time.Millisecond, max(look.StopWait/4, time.Millisecond))):
		}
		now, err := m.machine.Programs(ctx)
		if err != nil {
			return domain.SystemDone{}, err
		}
		if p, ok := find(now, plan.Row.PID); !ok || !p.Started.Equal(plan.Ask.Started) {
			freed, ended := gone(plan.Row, now)
			text := fmt.Sprintf("%s ended. Freed %s of memory", plan.Row.Name, domain.SystemSize(freed))
			if ended > 1 {
				text += fmt.Sprintf(", with %s below it", count(ended-1, "program"))
			}
			return domain.SystemDone{Text: text, Freed: freed}, nil
		}
		if time.Now().After(end) {
			done := domain.SystemDone{Failed: true, Text: plan.Row.Name + " still runs, also after ending it by force"}
			if !force {
				again := plan.Ask
				again.Verb = domain.SystemKill
				done.Again, done.Text = &again, fmt.Sprintf("%s did not end in %d seconds", plan.Row.Name, int(look.StopWait.Seconds()))
			}
			return done, nil
		}
	}
}

func find(programs []Program, pid int) (Program, bool) {
	i := slices.IndexFunc(programs, func(p Program) bool { return p.PID == pid })
	if i < 0 {
		return Program{}, false
	}
	return programs[i], true
}

// gone adds up the memory of a row and the rows below it that do not run any more.
func gone(row domain.SystemRow, now []Program) (freed uint64, ended int) {
	if p, ok := find(now, row.PID); !ok || !p.Started.Equal(row.Started) {
		freed, ended = row.OwnBytes, 1
	}
	for _, c := range row.Children {
		f, n := gone(c, now)
		freed, ended = freed+f, ended+n
	}
	return freed, ended
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func lowerFirst(s string) string {
	if len(s) > 1 && s[1] >= 'a' && s[1] <= 'z' || strings.HasPrefix(s, "A ") || strings.HasPrefix(s, "It ") {
		if !strings.HasPrefix(s, "Bright") {
			return strings.ToLower(s[:1]) + s[1:]
		}
	}
	return s
}

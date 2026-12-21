package opus

// benchItem is one row of a workbench panel. tabs holds the text of each main tab.
type benchItem struct {
	name  string
	state string
	tabs  [][]string
}

type benchPanel struct {
	title string
	tabs  []string
	items []benchItem
}

func benchData() []benchPanel {
	return []benchPanel{
		{"Status", []string{"Overview"}, []benchItem{{"bright", "clean", [][]string{{
			"# bright on main", "",
			"daemon::running, 6 days", "panes::4 open, 1 needs you", "spend::$4.18 today", "budget::$10.00 a day", "",
			"# Next schedule", "", "nightly-triage at 02:00", "worktree-cleanup at 03:30",
		}}}}},
		{"Panes", []string{"Output", "Task", "Limits"}, []benchItem{
			{"1 claude", "working", [][]string{
				{"$ go test ./internal/signals/...", "ok   bright/internal/signals  1.840s", "", "# Next", "", "Pushing the branch, then opening the pull request."},
				{"task::Keep needs_input after a turn", "branch::fix/needs-input", "started::14:19"},
				{"model::claude-opus-5.5", "spent::$1.12 of $3.00", "steps::18 of 40"},
			}},
			{"4 codex", "needs input", [][]string{
				{"! Which branch should I rebase onto?", "", "   main", "   release/0.4", "", "Waiting for 6 minutes."},
				{"task::Rebase the scheduler branch", "branch::feat/schedules", "started::13:58"},
				{"model::gpt-6.1-sol", "spent::$0.64 of $2.00", "steps::9 of 40"},
			}},
			{"5 claude", "done", [][]string{
				{"✓ 50 issues labelled", "✓ 3 duplicates linked", "", "Finished 22 minutes ago."},
				{"task::Label new issues", "pipeline::nightly-triage", "started::13:40"},
				{"model::claude-fable-5.2", "spent::$0.75 of $0.75", "steps::31 of 40"},
			}},
			{"7 omp", "idle", [][]string{
				{"Ready for a prompt."}, {"task::none"}, {"model::gemini-4-neon", "spent::$0.00"},
			}},
		}},
		{"Tasks", []string{"Brief", "Activity"}, []benchItem{
			{"Keep needs_input after a turn", "doing", [][]string{
				{"A pane that asks a question while its turn ends", "must stay marked until it is answered.", "", "# Done when", "", "✓ the extractor keeps the state", "✓ a test covers both event orders", "  the hooks guide says so"},
				{"14:19  claude started in pane 1", "14:26  extractor.go changed", "14:31  tests passed"},
			}},
			{"Clean up merged worktrees", "doing", [][]string{
				{"Remove a worktree 24 hours after its pull", "request merges, unless it has local changes."},
				{"14:02  9 worktrees found", "14:03  pr-218 removed", "14:03  pr-214 kept: 2 uncommitted files"},
			}},
			{"Rebase the scheduler branch", "blocked", [][]string{
				{"! Waiting for a branch name from you.", "", "feat/schedules is 14 commits behind main."}, {"13:58  codex started in pane 4"},
			}},
			{"Rewrite the hooks guide", "todo", [][]string{
				{"docs/hooks.md still describes the old events."}, {"No activity yet."},
			}},
			{"Label new issues", "done", [][]string{
				{"✓ 50 of 50 labelled"}, {"13:40  nightly-triage started", "13:52  finished for $0.75"},
			}},
		}},
		{"Pull requests", []string{"Summary", "Checks", "Diff"}, []benchItem{
			{"#222 Keep a waiting question", "in review", [][]string{
				{"author::claude, pane 1", "branch::fix/needs-input", "size::+31 −6 in 3 files", "", "The later agent.done event overwrote needs_input.", "A waiting question now wins."},
				{"✓ build      41s", "✓ vet         9s", "✓ test     1m 52s", "✓ archtest   18s"},
				{"# internal/signals/extractor.go", "", "  case \"agent.done\":", "-     e.setState(pane, StateIdle)", "+     if e.state(pane) != StateNeedsInput {", "+         e.setState(pane, StateIdle)", "+     }"},
			}},
			{"#221 Schedule catch-up runs", "failing", [][]string{
				{"author::codex, pane 4", "branch::feat/schedules", "size::+212 −48 in 9 files"},
				{"✓ build      44s", "✓ vet         9s", "✗ test     2m 10s", "", "TestCatchUpSkipsPausedSchedules", "  want 0 runs, got 1"},
				{"# internal/scheduler/engine.go", "", "+ func (e *Engine) catchUp(now time.Time) int {"},
			}},
			{"#219 Token tracking per turn", "approved", [][]string{
				{"author::claude, pane 5", "branch::feat/tokens", "size::+148 −12 in 6 files"},
				{"✓ build      40s", "✓ test     1m 47s"}, {"# internal/store/turns.go", "", "+ tokensIn  INTEGER", "+ tokensOut INTEGER"},
			}},
		}},
		{"Worktrees", []string{"Files"}, []benchItem{
			{"pr-214", "dirty", [][]string{{"! 2 uncommitted files", "", "  M docs/hooks.md", "  ? notes/retry.txt", "", "Its pull request merged 3 days ago."}}},
			{"pr-219", "clean", [][]string{{"No local changes.", "", "Its pull request is approved, not merged."}}},
			{"pr-222", "clean", [][]string{{"No local changes.", "", "Pane 1 works here."}}},
		}},
	}
}

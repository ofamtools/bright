package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"bright/internal/domain"
	"bright/internal/signals"
	"bright/internal/store"
	"bright/internal/transcript"
)

const turnsUsage = `Usage:
  bright turns fill [--write] [--json]   whole prompts and answers for older turns, from the
                                         conversations that agents saved on this machine;
                                         without --write it only counts
  bright turns texts ID                  all that the agent wrote for a turn, also before its
                                         final answer`

func runTurnsCommand(ctx context.Context, dbPath string, args []string) error {
	sub, id, write, jsonOut := "", "", false, false
	for _, a := range args {
		switch {
		case a == "--write":
			write = true
		case a == "--json":
			jsonOut = true
		case a == "--help" || a == "-h" || a == "help":
			fmt.Println(turnsUsage)
			return nil
		case sub == "":
			sub = a
		case sub == "texts" && id == "":
			id = a
		default:
			return fmt.Errorf("unknown argument %q\n%s", a, turnsUsage)
		}
	}
	open := store.OpenReadOnly
	if write && sub == "fill" {
		open = store.Open
	}
	switch {
	case sub == "fill", sub == "texts" && id != "":
	default:
		return errors.New(turnsUsage)
	}
	st, err := open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if sub == "texts" {
		return printTurnTexts(ctx, st, id)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	rep, err := signals.FillTurns(ctx, st, home, write)
	if err != nil {
		return err
	}
	if jsonOut {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	printFill(rep)
	return nil
}

func printFill(rep signals.FillReport) {
	fmt.Printf("%d turns, %d saved conversations\n", rep.Turns, rep.Conversations)
	row := func(n int, what string) { fmt.Printf("  %5d  %s\n", n, what) }
	row(rep.Found, "turns found in a conversation"+perTool(rep.ByTool))
	row(rep.Improved, fmt.Sprintf("get a better text: %d prompts, %d answers (%d longer)", rep.Prompts, rep.Answers, rep.Longer))
	row(rep.Added, "missing turns"+perTool(rep.AddedByTool))
	row(rep.NotFound, "agent turns in no conversation; they stay as they are")
	row(rep.Unclear, "fit two conversations equally well; they stay as they are")
	row(rep.Shell, "shell commands; nobody saves those")
	if rep.Failed > 0 {
		row(rep.Failed, "could not be written; run it again")
	}
	if !rep.Written {
		fmt.Println("Nothing was written. Write with: bright turns fill --write")
	}
}

func perTool(counts map[string]int) string {
	out := ""
	for _, tool := range slices.Sorted(maps.Keys(counts)) {
		out += fmt.Sprintf("  %s %d", tool, counts[tool])
	}
	return out
}

func printTurnTexts(ctx context.Context, st *store.Store, id string) error {
	tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return err
	}
	talk, err := transcript.Open(tr.StringProp("harness"), tr.StringProp("transcriptPath"))
	if err != nil {
		return fmt.Errorf("%s has no saved conversation: %w", id, err)
	}
	if err := talk.Read(0); err != nil {
		return err
	}
	for _, x := range talk.Exchanges() {
		if x.ID() != tr.StringProp("promptId") && x.Prompt() != tr.StringProp("prompt") {
			continue
		}
		for _, text := range x.Said() {
			fmt.Print(text, "\n\n---\n\n")
		}
		fmt.Println(x.Answer())
		return nil
	}
	return fmt.Errorf("%s is not in its conversation any more", id)
}

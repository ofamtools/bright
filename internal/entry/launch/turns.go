package launch

import (
	"context"
	"errors"
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turntext"
)

const turnsUsage = `Usage:
  bright turns texts ID   the prompt and all that the agent wrote for a turn, read from the
                          file of the agent; nothing is stored`

func RunTurnsCommand(ctx context.Context, dbPath string, args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Println(turnsUsage)
		return nil
	}
	if len(args) != 2 || args[0] != "texts" {
		return errors.New(turnsUsage)
	}
	st, err := store.OpenReadOnly(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	turn, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: args[1]})
	if err != nil {
		return err
	}
	if turntext.ScreenOnly(ctx, st) {
		printTexts(turn.StringProp("prompt"), turn.StringProp("response"))
		return nil
	}
	found, err := turntext.NewFinder(ctx, st, 0).Find(turn)
	if err != nil {
		printTexts(turn.StringProp("prompt"), turn.StringProp("response"))
		return fmt.Errorf("%w This is what Mabuchii stored.", err)
	}
	x := found.Exchange()
	printTexts(append(append([]string{x.Prompt()}, x.Said()...), x.Answer())...)
	return nil
}

func printTexts(texts ...string) {
	for i, text := range texts {
		if i > 0 {
			fmt.Print("\n---\n\n")
		}
		fmt.Println(text)
	}
}

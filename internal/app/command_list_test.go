package app

import (
	"context"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/keymap"
)

func TestCommandListOrder(t *testing.T) {
	for _, keysFirst := range []bool{true, false} {
		a, st, _ := newFeedTestRig(t)
		if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.command_keys_first"}, "value", keysFirst); err != nil {
			t.Fatal(err)
		}
		a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
		for _, r := range "dot.prev" {
			a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
		}
		rows := frameRows(a)
		i := rowWith(rows, "Focus previous dot")
		if i < 0 {
			t.Fatalf("dot.prev is not listed:\n%s", strings.Join(rows, "\n"))
		}
		key, name, id := strings.Index(rows[i], "▌,"), strings.Index(rows[i], "Focus previous dot"), strings.Index(rows[i], "dot.prev")
		if got := key >= 0 && key < name && name < id; got != keysFirst {
			t.Errorf("keys first %v: %q", keysFirst, rows[i])
		}
	}
}

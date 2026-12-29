package mux

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAProgramWithANameOfItsOwnGetsItsPrompt(t *testing.T) {
	for _, c := range []struct {
		id, binary string
		want       []string
	}{
		{"mender", "/opt/mender", []string{"Mend it."}},
		{"my-shell", "/bin/zsh", []string{"-l"}}, // a shell gets it later, as a command
	} {
		h := HarnessFromRecord(domain.Record{Kind: "harness", ID: c.id, Props: map[string]any{"binary": c.binary}})
		if bin, args := h.BuildCommand("", "Mend it."); bin != c.binary || !slices.Equal(args, c.want) {
			t.Errorf("%s is started as %s %q", c.id, bin, args)
		}
	}
}

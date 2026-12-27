package textedit_test

import (
	"encoding/json"
	"maps"
	"os"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/keymap"
)

// The keys that come with the buffer are the ones that Bright has while text is typed.
func TestReadlineKeysAreThoseOfBright(t *testing.T) {
	raw, err := os.ReadFile("readline.json")
	if err != nil {
		t.Fatal(err)
	}
	own, bright := map[string]string{}, map[string]string{}
	if err := json.Unmarshal(raw, &own); err != nil {
		t.Fatal(err)
	}
	for _, b := range keymap.NewResolver(catalog.NewDefault(), nil).ActiveBindings(domain.Facts{MajorMode: "insert"}) {
		if b.Action == "ui.readline" {
			bright[b.Key], _ = b.Args["operation"].(string)
		}
	}
	if !maps.Equal(own, bright) {
		t.Fatalf("readline.json has %v\nBright has %v", own, bright)
	}
}

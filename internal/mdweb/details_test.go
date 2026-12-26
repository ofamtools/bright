package mdweb

import (
	"strings"
	"testing"
)

// A <details> block (the form ui.ExportMarkdown writes, nested) renders as a
// disclosure with Markdown inside; other raw HTML stays escaped.
func TestDetailsDisclosure(t *testing.T) {
	src := strings.Join([]string{
		"<details open><summary>`g d` · task.done</summary>",
		"",
		"- **Mode** normal",
		"",
		"<details><summary>Context</summary>",
		"",
		"- page › region",
		"",
		"</details>",
		"",
		"</details>",
		"",
		"<details>",
		"<summary>Plain</summary>",
		"",
		"text <b>bold</b>",
		"",
		"</details>",
	}, "\n")
	ir := ParseMarkdown(src, ParseOptions{File: "log.md"})
	if len(ir.Blocks) != 2 || ir.Blocks[0].Type != "details" || !ir.Blocks[0].Open || ir.Blocks[1].Open {
		t.Fatalf("blocks = %+v", ir.Blocks)
	}
	outer := ir.Blocks[0]
	if len(outer.Children) != 2 || outer.Children[1].Type != "details" || outer.Inlines[0].Type != "code" {
		t.Fatalf("outer details = %+v", outer)
	}
	body, _ := RenderDocumentHTML(ir, "", "log.md")
	for _, want := range []string{
		`<details class="md-details" open data-line="1"><summary><code>g d</code> · task.done</summary>`,
		`<summary>Context</summary>`, `<summary>Plain</summary>`, `&lt;b&gt;bold&lt;/b&gt;`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("rendered HTML lacks %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "</details>") != 3 {
		t.Fatalf("want 3 closed disclosures:\n%s", body)
	}
}

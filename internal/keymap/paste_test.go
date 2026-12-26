package keymap

import (
	"strings"
	"testing"
	"time"
)

// pasted joins what the decoder makes of the reads: marks as < and >, keys in brackets.
func pasted(reads []string, silent time.Duration) string {
	var d Decoder
	var out strings.Builder
	for _, read := range reads {
		for _, k := range d.Decode([]byte(read), silent) {
			switch k.Name {
			case "paste_start":
				out.WriteString("<")
			case "paste_end":
				out.WriteString(">")
			case PasteText:
				out.Write(k.Raw)
			default:
				out.WriteString("[" + k.Name + "]")
			}
		}
	}
	return out.String()
}

func TestPasteStaysAsItIs(t *testing.T) {
	const text = "a\tb\r\n\x1b[13;2u\x1b[99;5u\x1b\x1bb\x01\xff\xc3(é\x1b[200~\x00\x1b[20"
	input := "x" + pasteStart + text + pasteEnd + "\x1b[27u"
	want := "[x]<" + text + ">[esc]"
	if got := pasted([]string{input}, 0); got != want {
		t.Fatalf("in one read: %q", got)
	}
	for cut := 4; cut < len(input)-4; cut++ {
		if got := pasted([]string{input[:cut], input[cut:]}, 0); got != want {
			t.Fatalf("cut at %d: %q", cut, got)
		}
	}
}

func TestPasteWithoutAnEndGivesTheKeysBack(t *testing.T) {
	if got := pasted([]string{pasteStart + "abc\x1b", "\x01q"}, pasteGap+1); got != "<abc\x1b>[ctrl+a][q]" {
		t.Fatalf("got %q", got)
	}
}

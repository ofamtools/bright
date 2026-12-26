package keymap

import (
	"bytes"
	"time"
	"unicode/utf8"
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	// pasteGap is how long a terminal can be silent inside a paste. After it the end is taken
	// as lost, so that the keys that follow are keys again.
	pasteGap = 2 * time.Second
)

// PasteText is the name of a Key that holds a piece of a paste in Raw, as the terminal sent it.
const PasteText = "paste_text"

// Decoder reads the input of a terminal and keeps the text of a paste apart from the keys. One
// paste can take many reads.
type Decoder struct {
	pasting bool
	held    []byte // the start of something that the next read completes
}

// Decode returns the keys in data, which the terminal sent after it was silent for a time.
func (d *Decoder) Decode(data []byte, silent time.Duration) []Key {
	var out []Key
	if d.pasting && silent > pasteGap {
		out = append(pasteText(out, d.held), Key{Name: "paste_end", Raw: []byte(pasteEnd)})
		d.pasting, d.held = false, nil
	}
	data = append(d.held, data...)
	d.held = nil
	for len(data) > 0 {
		mark, name := pasteStart, "paste_start"
		if d.pasting {
			mark, name = pasteEnd, "paste_end"
		}
		text, rest, found := bytes.Cut(data, []byte(mark))
		if !found {
			keep := d.unfinished(data)
			d.held = append([]byte(nil), data[len(data)-keep:]...)
			text = data[:len(data)-keep]
		}
		if d.pasting {
			out = pasteText(out, text)
		} else {
			out = append(out, DecodeKeys(text)...)
		}
		if !found {
			break
		}
		out = append(out, Key{Name: name, Raw: []byte(mark)})
		d.pasting = !d.pasting
		data = rest
	}
	return out
}

func pasteText(out []Key, text []byte) []Key {
	if len(text) == 0 {
		return out
	}
	return append(out, Key{Name: PasteText, Raw: append([]byte(nil), text...)})
}

// unfinished returns how many bytes at the end of data may belong to the next read.
func (d *Decoder) unfinished(data []byte) int {
	mark, least := pasteStart, 3 // esc and alt+[ are keys
	if d.pasting {
		mark, least = pasteEnd, 1
	}
	for n := min(len(mark)-1, len(data)); n >= least; n-- {
		if bytes.HasSuffix(data, []byte(mark[:n])) {
			return n
		}
	}
	for n := 1; n <= min(utf8.UTFMax-1, len(data)); n++ {
		if tail := data[len(data)-n:]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				return n
			}
			break
		}
	}
	return 0
}

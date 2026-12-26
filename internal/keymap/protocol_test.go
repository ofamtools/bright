package keymap

import "testing"

func TestRawForFollowsWhatTheProgramAskedFor(t *testing.T) {
	const claude, nvim, all, text = 1 | 4, 1 | 2, 1 | 8, 1 | 8 | 16
	for _, tc := range []struct {
		key  string
		to   Protocol
		want string
	}{
		// Nothing asked for: the plain old bytes.
		{"\x1b[13;2u", Protocol{}, "\r"},
		{"\x1b[57414;2u", Protocol{}, "\r"},
		{"\x1b[99;5u", Protocol{}, "\x03"},
		{"\x1b[97;1:3u", Protocol{}, ""},

		{"\x1b[13;2u", Protocol{Kitty: claude}, "\x1b[13;2u"},
		{"\x1b[57414;2u", Protocol{Kitty: claude}, "\x1b[13;2u"},
		{"\x1b[27;2;13~", Protocol{Kitty: claude}, "\x1b[13;2u"},
		{"\x1b[57414u", Protocol{Kitty: claude}, "\r"},
		{"\r", Protocol{Kitty: claude}, "\r"},
		{"\x1b", Protocol{Kitty: claude}, "\x1b[27u"},
		{"\x1b[27u", Protocol{Kitty: claude}, "\x1b[27u"},
		{"\x03", Protocol{Kitty: claude}, "\x1b[99;5u"},
		{"\x1b[27;5;99~", Protocol{Kitty: claude}, "\x1b[99;5u"},
		{"\x1b[Z", Protocol{Kitty: claude}, "\x1b[Z"},
		{"\x1b[97;6u", Protocol{Kitty: claude}, "\x1b[97:65;6u"},
		{"\x1b\r", Protocol{Kitty: claude}, "\x1b[13;3u"},
		{"\x1bb", Protocol{Kitty: claude}, "\x1b[98;3u"},
		{"\x1b[32;2u", Protocol{Kitty: claude}, " "},
		{"a", Protocol{Kitty: claude}, "a"},
		{"é", Protocol{Kitty: claude}, "é"},
		{"\x1b[A", Protocol{Kitty: claude}, "\x1b[A"},
		{"\x1b[1;5C", Protocol{Kitty: claude}, "\x1b[1;5C"},
		{"\x1b[200~", Protocol{Kitty: claude}, "\x1b[200~"},

		{"\x1b[97;1:3u", Protocol{Kitty: claude}, ""},
		{"\x1b[27;1:3u", Protocol{Kitty: nvim}, "\x1b[27;1:3u"},
		{"\x1b[13;1:3u", Protocol{Kitty: nvim}, ""},
		{"a", Protocol{Kitty: all}, "\x1b[97u"},
		{"\r", Protocol{Kitty: all}, "\x1b[13u"},
		{"A", Protocol{Kitty: text}, "\x1b[97;2;65u"},

		{"\x1b[13;2u", Protocol{Modify: 2}, "\x1b[27;2;13~"},
		{"\x1b[99;5u", Protocol{Modify: 2}, "\x1b[27;5;99~"},
		{"\x1b[97;6u", Protocol{Modify: 2}, "\x1b[27;6;65~"},
		{"\x1b[27u", Protocol{Modify: 2}, "\x1b"},
		{"\x1b[9;2u", Protocol{Modify: 2}, "\x1b[Z"},
		{"\x1b[13;2u", Protocol{Modify: 1}, "\x1b[27;2;13~"},
		{"\x1b[99;5u", Protocol{Modify: 1}, "\x03"},
	} {
		keys := DecodeKeys([]byte(tc.key))
		if len(keys) != 1 {
			t.Fatalf("%q is %d keys", tc.key, len(keys))
		}
		if got := string(keys[0].RawFor(tc.to)); got != tc.want {
			t.Errorf("%q for %+v: got %q, want %q", tc.key, tc.to, got, tc.want)
		}
	}
}

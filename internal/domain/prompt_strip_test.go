package domain

import (
	"slices"
	"testing"
)

const voiceInkNag = "Your trial has ended. Upgrade to VoiceInk Pro at tryvoiceink.com/buy"

func TestParsePromptStripPhrases(t *testing.T) {
	if got := ParsePromptStripPhrases(""); got != nil {
		t.Fatalf("empty raw = %#v, want nil", got)
	}
	if got := ParsePromptStripPhrases("  \n\r\n\t "); got != nil {
		t.Fatalf("whitespace raw = %#v, want nil", got)
	}
	raw := "\n  short phrase \r\n" + voiceInkNag + "\r" + voiceInkNag + "\n  \n"
	got := ParsePromptStripPhrases(raw)
	want := []string{voiceInkNag, "short phrase"}
	if !slices.Equal(got, want) {
		t.Fatalf("ParsePromptStripPhrases = %#v, want %#v", got, want)
	}
}

func TestStripPromptPhrases(t *testing.T) {
	phrases := []string{voiceInkNag}

	cases := []struct {
		name    string
		text    string
		phrases []string
		want    string
	}{
		{
			name:    "empty text unchanged",
			text:    "",
			phrases: phrases,
			want:    "",
		},
		{
			name:    "empty phrases returns text byte-for-byte",
			text:    "  \n  indented prompt\n",
			phrases: nil,
			want:    "  \n  indented prompt\n",
		},
		{
			name:    "only empty string phrase is ignored",
			text:    "  indented prompt",
			phrases: []string{""},
			want:    "  indented prompt",
		},
		{
			name:    "no match leaves intentional leading whitespace untouched",
			text:    "    keep my indent\n    line two\n",
			phrases: phrases,
			want:    "    keep my indent\n    line two\n",
		},
		{
			name:    "no match preserves arbitrary raw bytes",
			text:    "\x1b[13;2u\xfftwo",
			phrases: phrases,
			want:    "\x1b[13;2u\xfftwo",
		},
		{
			name:    "phrase at top followed by double newline",
			text:    voiceInkNag + "\n\nActual prompt",
			phrases: phrases,
			want:    "Actual prompt",
		},
		{
			name:    "phrase at top followed by CRLF double newline",
			text:    voiceInkNag + "\r\n\r\nActual prompt",
			phrases: phrases,
			want:    "Actual prompt",
		},
		{
			name:    "phrase at top followed by CR only",
			text:    voiceInkNag + "\r\rActual prompt",
			phrases: phrases,
			want:    "Actual prompt",
		},
		{
			name:    "phrase at top followed by spaces on same line",
			text:    voiceInkNag + "   Actual prompt",
			phrases: phrases,
			want:    "Actual prompt",
		},
		{
			name:    "phrase on second line after blank line",
			text:    "\n  " + voiceInkNag + "  \n\n  Actual prompt",
			phrases: phrases,
			want:    "Actual prompt",
		},
		{
			name:    "phrase repeated at top and later paragraph",
			text:    voiceInkNag + "\n\nFirst paragraph\n\n" + voiceInkNag + "\nSecond paragraph",
			phrases: phrases,
			want:    "First paragraph\n\nSecond paragraph",
		},
		{
			name:    "phrase in middle of prompt with leading spaces on prompt",
			text:    "   \n  First line\n  " + voiceInkNag + "  \nSecond line",
			phrases: phrases,
			want:    "First line\nSecond line",
		},
		{
			name:    "phrase at end on its own line",
			text:    "Actual prompt\n" + voiceInkNag,
			phrases: phrases,
			want:    "Actual prompt",
		},
		{
			name:    "phrase at end inline",
			text:    "Actual prompt " + voiceInkNag,
			phrases: phrases,
			want:    "Actual prompt ",
		},
		{
			name:    "prompt with only phrase and whitespace becomes empty",
			text:    "  \n  " + voiceInkNag + "  \n\t\n",
			phrases: phrases,
			want:    "",
		},
		{
			name:    "multiple phrases and overlapping longest-first",
			text:    "CUSTOM NAG PRO\n\n" + voiceInkNag + "\n  Real work here",
			phrases: []string{"CUSTOM NAG", "CUSTOM NAG PRO", voiceInkNag},
			want:    "Real work here",
		},
		{
			name:    "preserves intentional paragraph breaks elsewhere",
			text:    voiceInkNag + "\n\nPara one.\n\nPara two.",
			phrases: phrases,
			want:    "Para one.\n\nPara two.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripPromptPhrases(tc.text, tc.phrases); got != tc.want {
				t.Fatalf("StripPromptPhrases(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}

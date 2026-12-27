package domain

import (
	"testing"
)

func TestRegisterBankNamedAppendHistoryAndAttachment(t *testing.T) {
	bank := NewRegisterBank()

	// 1. Named register "a stores in "a, "", "0, and "1.
	bank.Store("a", RegisterEntry{Kind: RegisterText, Text: "alpha", Label: "Alpha"})
	for _, slot := range []string{"a", RegUnnamed, RegYank, "1"} {
		e, ok := bank.Get(slot)
		if !ok || e.Text != "alpha" {
			t.Fatalf("slot %q = (%+v, %v), want alpha", slot, e, ok)
		}
	}

	// 2. Append to "a via uppercase "A.
	bank.Store("A", RegisterEntry{Kind: RegisterText, Text: "beta", Label: "Beta"})
	e, ok := bank.Get("a")
	if !ok || e.Text != "alpha\nbeta" {
		t.Fatalf(`append "A -> "a got %q, want "alpha\nbeta"`, e.Text)
	}
	// History shifted: "1 has alpha\nbeta, "2 has alpha.
	if h1, ok := bank.Get("1"); !ok || h1.Text != "alpha\nbeta" {
		t.Fatalf(`"1 = %q, want "alpha\nbeta"`, h1.Text)
	}
	if h2, ok := bank.Get("2"); !ok || h2.Text != "alpha" {
		t.Fatalf(`"2 = %q, want "alpha"`, h2.Text)
	}

	// 3. Attachment capture always populates "@, "", "0, and shifts history.
	bank.Store(RegAttachment, RegisterEntry{
		Kind:  RegisterAttachment,
		Text:  "/tmp/shot.png",
		Token: "@/tmp/shot.png",
		Label: "shot.png",
	})
	att, ok := bank.Get(RegAttachment)
	if !ok || att.Token != "@/tmp/shot.png" || att.Kind != RegisterAttachment {
		t.Fatalf(`"@ = %+v (ok=%v), want attachment @/tmp/shot.png`, att, ok)
	}
	if u, ok := bank.Get(RegUnnamed); !ok || u.InsertText() != "@/tmp/shot.png" {
		t.Fatalf(`"" after attachment = %+v`, u)
	}

	// 4. Black hole "_ discards without overwriting unnamed or "@.
	bank.Store(RegBlackHole, RegisterEntry{Kind: RegisterText, Text: "discarded"})
	if _, ok := bank.Get(RegBlackHole); ok {
		t.Fatal("black hole register must always read empty")
	}
	if u, ok := bank.Get(RegUnnamed); !ok || u.InsertText() != "@/tmp/shot.png" {
		t.Fatalf("black hole write mutated unnamed register: %+v", u)
	}

	// 5. List ordering puts "@ first, then "", "0, named, history.
	listed := bank.List()
	if len(listed) < 4 || listed[0].Name != RegAttachment || listed[1].Name != RegUnnamed || listed[2].Name != RegYank {
		t.Fatalf("unexpected register list order: %+v", listed)
	}

	// 6. Clear single and clear all.
	bank.Clear("a")
	if _, ok := bank.Get("a"); ok {
		t.Fatal(`expected "a to be cleared`)
	}
	bank.Clear("")
	if len(bank.List()) != 0 {
		t.Fatalf("expected all registers cleared, got %d", len(bank.List()))
	}
}

func TestDetectInputPrefix(t *testing.T) {
	cases := []struct {
		name       string
		before     string
		allowSlash bool
		wantOK     bool
		wantKind   InputPrefixKind
		wantQuery  string
		wantLen    int
	}{
		{"bare @ at start", "@", true, true, PrefixPath, "", 1},
		{"@ after space", "check @internal/app", true, true, PrefixPath, "internal/app", 13},
		{"ignore email mid-word", "send user@example.com", true, false, "", "", 0},
		{"slash command at start", "/rev", true, true, PrefixCommand, "rev", 4},
		{"slash disabled in search bar", "/rev", false, false, "", "", 0},
		{"ignore double slash comment", "see //note", true, false, "", "", 0},
		{"skill trigger", "use $clean", true, true, PrefixSkill, "clean", 6},
		{"ignore currency literal", "costs $42.50", true, false, "", "", 0},
		{"tag trigger", "add #urg", true, true, PrefixTag, "urg", 4},
		{"ignore markdown heading", "## Heading", true, false, "", "", 0},
		{"space dismisses completed token", "@README.md ", true, false, "", "", 0},
		{"at the start of a line", "one\n@foo", true, true, PrefixPath, "foo", 4},
		{"ignore after opening paren", "(@foo", true, false, "", "", 0},
		{"ignore after a backtick", "`@foo", true, false, "", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := DetectInputPrefix(tc.before, tc.allowSlash)
			if ok != tc.wantOK {
				t.Fatalf("DetectInputPrefix(%q, %v) ok=%v, want %v (got %+v)", tc.before, tc.allowSlash, ok, tc.wantOK, got)
			}
			if !ok {
				return
			}
			if got.Kind != tc.wantKind || got.Query != tc.wantQuery || got.TokenLen != tc.wantLen {
				t.Fatalf("DetectInputPrefix(%q) = %+v, want kind=%q query=%q len=%d", tc.before, got, tc.wantKind, tc.wantQuery, tc.wantLen)
			}
		})
	}
}

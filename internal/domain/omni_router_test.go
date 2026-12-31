package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestOmniRouterTagProgramsAndSlashCommands(t *testing.T) {
	tagRecs := []Record{
		{Kind: "tag", ID: "tag-ask", Props: map[string]any{
			"name": "ask", "makes": "question", "spawnsPane": true,
			"makesWith": map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open"},
		}},
		{Kind: "tag", ID: "tag-ask-medium", Props: map[string]any{
			"name": "ask:medium", "strip": true, "makes": "question", "spawnsPane": true,
			"makesWith": map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open", "size": "medium"},
		}},
		{Kind: "tag", ID: "tag-ask-large", Props: map[string]any{
			"name": "ask:large", "strip": true, "makes": "question", "spawnsPane": true,
			"makesWith": map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open", "size": "large"},
		}},
		{Kind: "tag", ID: "tag-agent", Props: map[string]any{
			"name": "agent", "strip": true, "makes": "agent_task", "spawnsPane": true,
		}},
		{Kind: "tag", ID: "tag-task", Props: map[string]any{
			"name": "task", "strip": true, "makes": "task", "spawnsPane": false,
		}},
		{Kind: "tag", ID: "tag-handoff", Props: map[string]any{
			"name": "handoff", "strip": true, "makes": "handoff", "spawnsPane": false,
			"makesWith": map[string]any{"usageMode": "singleUse"},
		}},
		{Kind: "tag", ID: "tag-omp-fast", Props: map[string]any{
			"name": "omp-fast", "strip": true, "profileId": "prof-omp-fast",
		}},
		{Kind: "tag", ID: "tag-custom-spawn", Props: map[string]any{
			"name": "investigate", "strip": true, "makes": "task", "spawnsPane": true,
		}},
	}
	programs := make([]TagProgram, 0, len(tagRecs))
	for _, rec := range tagRecs {
		programs = append(programs, rec.TagProgram())
	}

	pages := slices.Concat(MainPages(), MorePages())
	nouns := []NounSchema{
		{Kind: "agent_profile", Plural: "Agent Profiles"},
		{Kind: "color", Plural: "Colors"},
		{Kind: "tag", Plural: "Tags"},
		{Kind: "task", Plural: "Tasks"},
		{Kind: "handoff", Plural: "Handoffs"},
	}

	t.Run("#ask variants", func(t *testing.T) {
		for _, tc := range []struct {
			input    string
			wantSize string
			wantText string
		}{
			{"#ask why did the release pause?", "", "why did the release pause?"},
			{"#ask:small quick check on frame budget", "small", "quick check on frame budget"},
			{"#ask:medium compare queue vs lane retries", "medium", "compare queue vs lane retries"},
			{"#ask:large deep architecture audit of mux", "large", "deep architecture audit of mux"},
		} {
			r := ParseOmniPrompt(tc.input, programs, pages, nouns)
			if r.Kind != OmniRouteTagMake || r.TargetKind != "question" {
				t.Fatalf("%q: got kind=%q target=%q, want tag_make/question", tc.input, r.Kind, r.TargetKind)
			}
			if r.MakesWith["questionKind"] != "my_question" || r.MakesWith["direction"] != "from_user" {
				t.Fatalf("%q: unexpected makesWith=%+v", tc.input, r.MakesWith)
			}
			if gotSize := FormatValue(r.MakesWith["size"]); gotSize != tc.wantSize {
				t.Errorf("%q: size=%q, want %q", tc.input, gotSize, tc.wantSize)
			}
			if r.CleanText != tc.wantText {
				t.Errorf("%q: cleanText=%q, want %q", tc.input, r.CleanText, tc.wantText)
			}
			if !r.SpawnsPane {
				t.Errorf("%q: SpawnsPane=false, want true", tc.input)
			}
			if !strings.Contains(r.SummaryBadge, "My Question") || !strings.Contains(r.SummaryBadge, "+ Spawn") {
				t.Errorf("%q: badge=%q should mention My Question and + Spawn", tc.input, r.SummaryBadge)
			}
		}
	})

	t.Run("#agent with #profile override", func(t *testing.T) {
		r := ParseOmniPrompt("#agent #omp-fast refactor the parser cleanly", programs, pages, nouns)
		if r.Kind != OmniRouteTagMake || r.TargetKind != "agent_task" {
			t.Fatalf("got kind=%q target=%q, want tag_make/agent_task", r.Kind, r.TargetKind)
		}
		if !r.SpawnsPane {
			t.Fatalf("#agent should have SpawnsPane=true")
		}
		if r.ProfileID != "prof-omp-fast" || r.ProfileTag != "omp-fast" {
			t.Fatalf("got profile=(%q, %q), want (prof-omp-fast, omp-fast)", r.ProfileID, r.ProfileTag)
		}
		if r.CleanText != "refactor the parser cleanly" {
			t.Errorf("cleanText=%q, want %q", r.CleanText, "refactor the parser cleanly")
		}
		if !strings.Contains(r.SummaryBadge, "+ Spawn") || !strings.Contains(r.SummaryBadge, "#omp-fast") {
			t.Errorf("badge=%q missing + Spawn or profile tag", r.SummaryBadge)
		}
	})

	t.Run("#task and #handoff do not spawn, custom spawnsPane=true does, explicit false overrides builtin", func(t *testing.T) {
		rt := ParseOmniPrompt("#task wire up dashboard omni composer", programs, pages, nouns)
		if rt.Kind != OmniRouteTagMake || rt.TargetKind != "task" || rt.CleanText != "wire up dashboard omni composer" || rt.SpawnsPane {
			t.Fatalf("#task route = %+v (want SpawnsPane=false)", rt)
		}
		if strings.Contains(rt.SummaryBadge, "+ Spawn") {
			t.Errorf("#task badge=%q should not contain + Spawn", rt.SummaryBadge)
		}
		rh := ParseOmniPrompt("#handoff next agent finishes tests and hands in", programs, pages, nouns)
		if rh.Kind != OmniRouteTagMake || rh.TargetKind != "handoff" || rh.MakesWith["usageMode"] != "singleUse" || rh.SpawnsPane {
			t.Fatalf("#handoff route = %+v (want SpawnsPane=false)", rh)
		}
		rc := ParseOmniPrompt("#investigate #omp-fast trace flaky test", programs, pages, nouns)
		if rc.Kind != OmniRouteTagMake || rc.TargetKind != "task" || !rc.SpawnsPane {
			t.Fatalf("custom spawnsPane tag route = %+v (want SpawnsPane=true)", rc)
		}
		if !strings.Contains(rc.SummaryBadge, "+ Spawn") || !strings.Contains(rc.SummaryBadge, "#omp-fast") {
			t.Errorf("custom spawnsPane badge=%q missing + Spawn or #omp-fast", rc.SummaryBadge)
		}

		// Legacy seeded tag-agent without spawnsPane key inherits builtin spawnsPane=true.
		legacyAgent := (Record{Kind: "tag", ID: "tag-agent", Props: map[string]any{"name": "agent", "strip": true, "makes": "agent_task"}}).TagProgram()
		rl := ParseOmniPrompt("#agent fix build", []TagProgram{legacyAgent}, pages, nouns)
		if !rl.SpawnsPane {
			t.Fatalf("legacy #agent without spawnsPane key should inherit SpawnsPane=true")
		}
		// Explicit spawnsPane=false overrides builtin default.
		noSpawnAgent := (Record{Kind: "tag", ID: "tag-agent", Props: map[string]any{"name": "agent", "strip": true, "makes": "agent_task", "spawnsPane": false}}).TagProgram()
		rn := ParseOmniPrompt("#agent fix build", []TagProgram{noSpawnAgent}, pages, nouns)
		if rn.SpawnsPane || strings.Contains(rn.SummaryBadge, "+ Spawn") {
			t.Fatalf("explicit spawnsPane=false should disable spawning: %+v", rn)
		}
	})

	t.Run("#queue variants", func(t *testing.T) {
		for _, tc := range []struct {
			input     string
			wantQueue string
		}{
			{"#queue fix lint warning", "queue:ready"},
			{"#queue:ready ship composer polish", "queue:ready"},
			{"#ready ship composer polish", "queue:ready"},
			{"#queue:idle overnight refactor sweep", "queue:idle"},
			{"#idle overnight refactor sweep", "queue:idle"},
		} {
			r := ParseOmniPrompt(tc.input, programs, pages, nouns)
			if r.Kind != OmniRouteQueue || r.QueueTag != tc.wantQueue {
				t.Errorf("%q: got kind=%q queue=%q, want queue/%q", tc.input, r.Kind, r.QueueTag, tc.wantQueue)
			}
			if !strings.Contains(r.SummaryBadge, tc.wantQueue) {
				t.Errorf("%q: badge=%q missing %q", tc.input, r.SummaryBadge, tc.wantQueue)
			}
		}
	})

	t.Run("/slash modals, pages, actions, and /new any-noun", func(t *testing.T) {
		if r := ParseOmniPrompt("/tasks", programs, pages, nouns); r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashModal || r.SlashCommand != "tasks" {
			t.Fatalf("/tasks = %+v", r)
		}
		if r := ParseOmniPrompt("/usage", programs, pages, nouns); r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashPage || r.TargetPage != "usage" {
			t.Fatalf("/usage = %+v", r)
		}
		if r := ParseOmniPrompt("/unread", programs, pages, nouns); r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashPage || r.TargetPage != "unread" {
			t.Fatalf("/unread = %+v", r)
		}
		if r := ParseOmniPrompt("/ci", programs, pages, nouns); r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashAction || r.TargetAction != "ci.check" {
			t.Fatalf("/ci = %+v", r)
		}
		if r := ParseOmniPrompt("/housekeeping", programs, pages, nouns); r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashAction || r.TargetAction != "housekeeping.scan" {
			t.Fatalf("/housekeeping = %+v", r)
		}
		if r := ParseOmniPrompt("/update", programs, pages, nouns); r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashAction || r.TargetAction != "app.upgrade" {
			t.Fatalf("/update = %+v", r)
		}
		if r := ParseOmniPrompt("/panes", programs, pages, nouns); r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashPage || r.TargetPage != "by_pane" {
			t.Fatalf("/panes = %+v", r)
		}

		for _, tc := range []struct {
			input    string
			wantKind string
		}{
			{"/new agent_profile", "agent_profile"},
			{"/new color", "color"},
			{"/new tag", "tag"},
			{"#new handoff", "handoff"},
		} {
			r := ParseOmniPrompt(tc.input, programs, pages, nouns)
			if r.Kind != OmniRouteSlash || r.SlashKind != OmniSlashNew || r.TargetKind != tc.wantKind {
				t.Errorf("%q: got kind=%q slash=%q target=%q, want slash/new/%q", tc.input, r.Kind, r.SlashKind, r.TargetKind, tc.wantKind)
			}
		}

		// When live registry uses `profile` instead of `agent_profile`, `/new agent_profile` aliases cleanly to `profile`.
		profileOnly := []NounSchema{{Kind: "profile", Plural: "Model Profiles"}, {Kind: "tag", Plural: "Tags"}}
		if r := ParseOmniPrompt("/new agent_profile", programs, pages, profileOnly); r.TargetKind != "profile" {
			t.Errorf("/new agent_profile with profile registry = %q, want profile", r.TargetKind)
		}
	})

	t.Run("plain prompt and @pane mention", func(t *testing.T) {
		p := ParseOmniPrompt("summarize today's open PRs", programs, pages, nouns)
		if p.Kind != OmniRoutePrompt || p.CleanText != "summarize today's open PRs" {
			t.Fatalf("plain prompt = %+v", p)
		}
		tp := ParseOmniPrompt("@pane-42 run the targeted tests", programs, pages, nouns)
		if tp.Kind != OmniRoutePrompt || tp.TargetPane != "pane-42" || tp.CleanText != "run the targeted tests" {
			t.Fatalf("@pane prompt = %+v", tp)
		}
	})

	t.Run("DetectInputPrefix supports /new, #new, and #re: completion", func(t *testing.T) {
		m, ok := DetectInputPrefix("/new ag", true)
		if !ok || m.Kind != PrefixCommand || m.Query != "new ag" || m.TokenLen != 7 {
			t.Fatalf("DetectInputPrefix('/new ag') = (%+v, %v)", m, ok)
		}
		m2, ok := DetectInputPrefix("#new ta", true)
		if !ok || m2.Kind != PrefixTag || m2.Query != "new ta" || m2.TokenLen != 7 {
			t.Fatalf("DetectInputPrefix('#new ta') = (%+v, %v)", m2, ok)
		}
		if _, ok := DetectInputPrefix("/new tag ", true); ok {
			t.Fatal("trailing space after completed noun should dismiss prefix popup")
		}
		m3, ok := DetectInputPrefix("#re:mega", true)
		if !ok || m3.Kind != PrefixTag || m3.Query != "re:mega" || m3.TokenLen != 8 {
			t.Fatalf("DetectInputPrefix('#re:mega') = (%+v, %v)", m3, ok)
		}
		if q, isRe := CutReplyPrefixQuery(m3.Query); !isRe || q != "mega" {
			t.Fatalf("CutReplyPrefixQuery(%q) = (%q, %v), want (mega, true)", m3.Query, q, isRe)
		}
	})

	t.Run("/profiles modal route and #re:<agent> reply routing", func(t *testing.T) {
		rp := ParseOmniPrompt("/profiles", programs, pages, nouns)
		if rp.Kind != OmniRouteSlash || rp.SlashKind != OmniSlashModal || rp.SlashCommand != "profiles" || rp.TargetKind != "profile" {
			t.Fatalf("/profiles = %+v", rp)
		}
		rp2 := ParseOmniPrompt("/profile", programs, pages, nouns)
		if rp2.Kind != OmniRouteSlash || rp2.SlashKind != OmniSlashModal || rp2.SlashCommand != "profiles" {
			t.Fatalf("/profile = %+v", rp2)
		}

		rr := ParseOmniPrompt("#re:pane-42 looks great, go ahead", programs, pages, nouns)
		if rr.Kind != OmniRouteReply || rr.TargetPane != "pane-42" || rr.CleanText != "looks great, go ahead" {
			t.Fatalf("#re:pane-42 route = %+v", rr)
		}
		if !strings.Contains(rr.SummaryBadge, "↩ Reply → pane-42") {
			t.Errorf("#re badge = %q, want ↩ Reply → pane-42", rr.SummaryBadge)
		}

		rrEmpty := ParseOmniPrompt("#re:pane-42", programs, pages, nouns)
		if rrEmpty.Kind != OmniRouteReply || rrEmpty.TargetPane != "pane-42" || rrEmpty.CleanText != "" {
			t.Fatalf("#re:pane-42 empty body = %+v", rrEmpty)
		}
	})
}

package catalog

// offLimitsActions change the list of what Bright never starts on this machine. Only the
// switch has a key, on the Config page.
func offLimitsActions() []ActionSpec {
	entry := func(what string) ParamSpec {
		return ParamSpec{Name: "entry", Type: "string", Required: true, Description: what + ": brand:NAME, program:NAME, model:NAME, online, or a bare name that means any of the first three"}
	}
	return []ActionSpec{
		{
			ID: "offlimits.list", Answers: true, Noun: "offlimits", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List what is off limits", ShortLabel: "off limits",
			Description: "Show which brands, agent programs and models Bright never starts on this machine, what each entry blocks, and what else could be put on the list.",
		},
		{
			ID: "offlimits.add", Noun: "offlimits", Verb: "add", Tier: "atomic", Mode: "normal",
			Title: "Put something off limits", ShortLabel: "off limits",
			Description: "Never start this on this machine: a brand (brand:Anthropic), an agent program (program:codex), a model (model:opus holds for every opus, a full name only for that one) or everything online. Agents that run already finish.",
			Params:      []ParamSpec{entry("What to block")},
		},
		{
			ID: "offlimits.remove", Noun: "offlimits", Verb: "remove", Tier: "atomic", Mode: "normal",
			Title: "Allow something again", ShortLabel: "allow",
			Description: "Take an entry off the list of what is off limits on this machine.",
			Params:      []ParamSpec{entry("The entry, as offlimits.list says it")},
		},
		{
			ID: "record.toggle_off_limits", Noun: "record", Verb: "toggle_off_limits", Tier: "atomic", Mode: "normal", DefaultKey: "x",
			When:  "page==config && focusedKind==harness || page==config && focusedKind==profile",
			Title: "Switch off limits", ShortLabel: "off limits",
			Description: "Put an agent program or the model of a model profile off limits, or allow it again. When a wider entry blocks it, such as its brand, it says which.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true, Description: "harness (an agent program) or profile (a model profile)"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true, Description: "Which one"},
			},
		},
	}
}

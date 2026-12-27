package catalog

// systemActions look at the computer. Those that stop or free something always lead to a question
// for the owner with the facts of that moment, whatever the confirm settings say.
func systemActions() []ActionSpec {
	started := ParamSpec{Name: "started", Type: "string", Description: "When the program started, as system.list says. With it, a program that got the same pid later is refused"}
	row := ParamSpec{Name: "row", Type: "string", Required: true, Description: "The ID of the row, as system.list says"}
	return []ActionSpec{
		{
			ID: "ui.page.system", Surface: WindowOnly, Noun: "ui", Verb: "page_system", Tier: "atomic", Mode: "normal", DefaultKey: "g %",
			Title: "Open System", ShortLabel: "system",
			Description: "Open the System page: what uses the processor, the memory and the disk, and what is safe to stop or to free.",
		},
		{
			ID: "ui.system.measure", Surface: WindowOnly, Noun: "ui", Verb: "system_measure", Tier: "atomic", Mode: "normal",
			Title: "Measure the computer again", ShortLabel: "measure again",
			Description: "Measure everything on the System page again now, also the sizes on the disk.",
		},
		{
			ID: "system.status", Noun: "system", Verb: "status", Tier: "atomic", Mode: "normal",
			Title: "Measure the computer", ShortLabel: "measure",
			Description: "How much of the processor, the memory and the disk is in use now.",
		},
		{
			ID: "system.list", Noun: "system", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List what uses the computer", ShortLabel: "what uses it",
			Description: "The programs and places that use the most, what they belong to, and how safe it is to stop or free each: safe, careful or keep, with the reason.",
			Params: []ParamSpec{
				{Name: "part", Type: "string", Enum: []string{"cpu", "memory", "disk"}, Description: "Only this part"},
				{Name: "limit", Type: "int", Description: "Rows of each part, 20 without it"},
				{Name: "fresh", Type: "bool", Description: "Measure the sizes on the disk again first. It can take a minute"},
			},
		},
		{
			ID: "system.history_steps", Noun: "system", Verb: "history_steps", Tier: "atomic", Mode: "normal",
			Title: "Show old steps in the history", ShortLabel: "old steps",
			Description: "Which unfinished forms of answers are old enough to go from the history: how many, how big, since when, with examples. It removes nothing. The owner says yes to that on the System page.",
		},
		{
			ID: "system.stop", Noun: "system", Verb: "stop", Tier: "atomic", Mode: "normal", Destructive: true, AlwaysAsks: true, Single: true,
			Title: "Stop a program", ShortLabel: "stop",
			Description: "Ask one program to end. The owner always gets a question first that names it. By force only after it was asked nicely and still runs.",
			Params: []ParamSpec{
				{Name: "pid", Type: "int", Required: true, Description: "The number of the program"}, started,
				{Name: "force", Type: "bool", Description: "End it by force, after it did not end by itself"},
			},
		},
		{
			ID: "system.free", Noun: "system", Verb: "free", Tier: "atomic", Mode: "normal", Destructive: true, AlwaysAsks: true, Single: true,
			Title: "Free a place on the disk", ShortLabel: "free",
			Description: "Clear one cache, or remove one merged worktree. The owner always gets a question first with the paths, the size and what is lost.",
			Params:      []ParamSpec{row},
		},
		{
			ID: "system.trim", Noun: "system", Verb: "trim", Tier: "atomic", Mode: "normal", Destructive: true, AlwaysAsks: true, Single: true,
			Title: "Trim a place on the disk", ShortLabel: "trim",
			Description: "Remove only what is too old by the rule of the tool that knows the place. The owner always gets a question first with the paths and the size.",
			Params:      []ParamSpec{row},
		},
		{
			ID: "system.allow", Noun: "system", Verb: "allow", Tier: "atomic", Mode: "normal", Destructive: true, AlwaysAsks: true, Single: true,
			Title: "Allow the commands of a system source", ShortLabel: "allow",
			Description: "Let a tool from a system_source record run its commands, or let old steps go from the history (row bright:history-steps). The owner always gets a question first that shows them. Until then nothing of it runs.",
			Params:      []ParamSpec{row},
		},
		{
			ID: "system.revoke", Noun: "system", Verb: "revoke", Tier: "atomic", Mode: "normal", Destructive: true, AlwaysAsks: true, Single: true,
			Title: "Take back a yes to a system source", ShortLabel: "take back",
			Description: "Stop running the commands of a tool that the owner allowed. The owner always gets a question first that shows them. The record of the tool stays. With the row bright:history-steps, nothing is removed from the history any more.",
			Params:      []ParamSpec{row},
		},
	}
}

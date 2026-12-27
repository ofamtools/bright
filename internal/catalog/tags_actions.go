package catalog

// tagsActions open the Tags page and say what a tag does. None take a key, so the ones that are
// there stay as they are.
func tagsActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.page.tags", Surface: WindowOnly, Noun: "ui", Verb: "page_tags", Tier: "atomic", Mode: "normal",
			Title: "Open Tags", ShortLabel: "tags page",
			Description: "Open the Tags page: tags on the left, and on the right what the chosen one does, with the fields of the nouns that it works on.",
		},
		{
			ID: "tag.customize", Noun: "tag", Verb: "customize", Tier: "mid", Mode: "normal",
			Title: "Say what a tag does", ShortLabel: "customize tag",
			Description: "Fill in the tag itself (leaves the text, agent profile, works on, makes), the values that it gives a record, or those of the record that it makes. The fields are those of the noun. A new tag is created.",
			Params: []ParamSpec{
				{Name: "tag", Type: "string", Required: true, Description: "Name of the tag, with or without #"},
				{Name: "part", Type: "string", Enum: []string{"itself", "fills_in", "makes_with"}, Default: "itself", Description: "itself: the tag. fills_in: values for the records it is put on. makes_with: values of the record that it makes"},
				{Name: "noun", Type: "string", Default: "*", Description: "For fills_in: the noun, such as task, or * for each noun that has the property"},
				{Name: "prop", Type: "string", Description: "Property to fill in, such as strip, profileId or priority"},
				{Name: "value", Type: "string", Description: "Its value"},
				{Name: "clear", Type: "bool", Description: "Take the value of prop away"},
				{Name: "values", Type: "json", Description: "Several values at once, by property. null takes one away"},
			},
		},
	}
}

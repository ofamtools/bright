package store

import "ofam.dev/mabuchii/internal/domain"

// keepOldTopicName makes the old title of a renamed topic one of its other names, however it
// was renamed. Otherwise the next exchange about it would make the old topic again.
func keepOldTopicName(before, after domain.Record) {
	old, now := before.StringProp("title"), after.StringProp("title")
	if after.Kind == "topic" && before.Kind == "topic" && old != "" && old != now {
		after.Props["otherNames"] = domain.AddTopicNames(now, after.StringProp("otherNames"), old)
	}
}

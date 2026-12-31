package page

import (
	"encoding/json"
	"errors"
)

// Keeper is a page that can hand over where the owner is in it, so that Mabuchii comes back to the
// same place after an update. What it keeps is read by another version of Mabuchii: name rows by
// their record, add fields freely, and never reuse a name for something else.
type Keeper interface {
	// Keep is a plain value that becomes JSON, or nil when there is nothing to keep.
	Keep(s Snapshot) any
	// Resume takes what Keep gave, on a page that nobody has used yet. What it does not know or
	// cannot find any more it leaves as it is.
	Resume(kept json.RawMessage, s Snapshot)
}

// ReadKept fills into from what was kept. A field of another type than before is left as it is;
// the result is false when nothing can be read.
func ReadKept(kept json.RawMessage, into any) bool {
	var otherType *json.UnmarshalTypeError
	err := json.Unmarshal(kept, into)
	return err == nil || errors.As(err, &otherType)
}

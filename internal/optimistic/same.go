package optimistic

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strconv"
)

// Same compares two values of a property as they are saved. Numbers count by their value, so 1 is
// 1.0, however Go or JSON wrote them. A property that is not there is the same as one that is off
// or empty.
func Same(a, b any) bool {
	x, okX := decoded(a)
	y, okY := decoded(b)
	return okX && okY && (equal(x, y) || blank(x) && blank(y))
}

func blank(v any) bool { return v == nil || v == false || v == "" }

func equal(a, b any) bool {
	switch a := a.(type) {
	case json.Number:
		b, ok := b.(json.Number)
		return ok && sameNumber(a.String(), b.String())
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, equal)
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for name, value := range a {
			if other, has := b[name]; !has || !equal(value, other) {
				return false
			}
		}
		return true
	}
	return a == b // what is left of JSON: a text, a switch or nothing
}

// sameNumber compares whole numbers as such, so that large ones do not lose digits.
func sameNumber(a, b string) bool {
	x, errX := strconv.ParseInt(a, 10, 64)
	y, errY := strconv.ParseInt(b, 10, 64)
	if a == b || errX == nil && errY == nil {
		return a == b || x == y
	}
	f, errF := strconv.ParseFloat(a, 64)
	g, errG := strconv.ParseFloat(b, 64)
	return errF == nil && errG == nil && f == g
}

func decoded(v any) (any, bool) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil && err != io.EOF {
		return nil, false
	}
	return out, true
}

// plain is a value as it comes back from the store, so that a page gets the same types before and
// after the write is saved.
func plain(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

package queues

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
)

// Colours and cursor moves of a terminal, which mean nothing in a text.
var escapes = regexp.MustCompile("\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|[@-_])")

var blank = regexp.MustCompile(`\{\{\s*([\w-]+)\.([\w-]+)\s*\}\}`)

func clean(text string) string { return domain.OthersText(escapes.ReplaceAllString(text, "")) }

// field is one field of what a step gave back.
type field struct {
	name  string
	value any
}

// fields reads what an action gave back, in its order. A text of a command has none.
func fields(output string) []field {
	dec := json.NewDecoder(strings.NewReader(output))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []field
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return out
		}
		var value any
		if dec.Decode(&value) != nil {
			return out
		}
		out = append(out, field{fmt.Sprint(name), value})
	}
	return out
}

// cameOut is what a step gave, in a few words: the fields of an action, or the last line that a
// command printed.
func cameOut(output string) string {
	all := fields(output)
	if all == nil {
		if strings.HasPrefix(strings.TrimSpace(output), "{") {
			return ""
		}
		return lastLine(output)
	}
	var parts []string
	counts := map[int]bool{}
	for _, f := range all {
		if strings.HasSuffix(f.name, "Id") || strings.HasSuffix(f.name, "Ids") {
			continue
		}
		text := ""
		switch v := f.value.(type) {
		case string:
			if text = clean(v); strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~") {
				text = "" // a place on the disk says little here
			}
			text = short(text)
		case []any:
			if len(v) > 0 && !counts[len(v)] {
				counts[len(v)] = true
				text = plural(len(v), one(words(f.name)), words(f.name))
			}
		case float64:
			text = domain.FormatValue(v) + " " + words(f.name)
		case bool:
			if v {
				text = words(f.name)
			}
		}
		if text != "" && len(parts) < 2 && (len(parts) == 0 || parts[0] != text && "v"+text != parts[0]) {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, ", ")
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimRight(text, " \r\n\t"), "\n")
	return clean(lines[len(lines)-1])
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return clean(line)
}

var commitHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

func short(text string) string {
	if commitHash.MatchString(text) {
		return text[:7]
	}
	return text
}

// words writes the name of a field as people read it.
func words(name string) string {
	var out []rune
	for i, r := range name {
		if i > 0 && r >= 'A' && r <= 'Z' {
			out = append(out, ' ')
		}
		out = append(out, r)
	}
	return strings.ReplaceAll(strings.ToLower(string(out)), "_", " ")
}

// one is the name of a single thing out of the name of many.
func one(many string) string {
	for _, end := range []string{"ches", "shes", "sses", "xes"} {
		if strings.HasSuffix(many, end) {
			return strings.TrimSuffix(many, "es")
		}
	}
	if root, ok := strings.CutSuffix(many, "ies"); ok {
		return root + "y"
	}
	return strings.TrimSuffix(many, "s")
}

// fill puts what the steps gave into a text with places such as {{number.tag}}. It is false
// while one of them has not come yet.
func fill(text string, output func(step string) string) (string, bool) {
	whole := true
	text = blank.ReplaceAllStringFunc(text, func(place string) string {
		m := blank.FindStringSubmatch(place)
		for _, f := range fields(output(m[1])) {
			if f.name == m[2] {
				if value := clean(domain.FormatValue(f.value)); value != "" {
					return value
				}
			}
		}
		whole = false
		return ""
	})
	return strings.TrimSpace(text), whole && strings.TrimSpace(text) != ""
}

// took is a duration as a clock has it, and long the same in full words.
func took(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Second:
		return "under 1s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

func long(d time.Duration) string {
	switch {
	case d < time.Minute:
		return plural(max(1, int(d.Seconds())), "second", "seconds")
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute", "minutes")
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hour", "hours")
	}
	return plural(int(d.Hours()/24), "day", "days")
}

func ago(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	if now.Sub(at) < time.Second {
		return "just now"
	}
	return long(now.Sub(at)) + " ago"
}

func plural(n int, single, many string) string {
	if n == 1 {
		return "1 " + single
	}
	return strconv.Itoa(n) + " " + many
}

func joined(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func upper(text string) string {
	if text == "" {
		return ""
	}
	r := []rune(text)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

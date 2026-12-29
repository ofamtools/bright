package queues

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

var (
	escapes    = regexp.MustCompile("\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|[@-_])")
	blank      = regexp.MustCompile(`\{\{\s*([\w-]+)\.([\w-]+)\s*\}\}`)
	commitHash = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func clean(text string) string { return domain.OthersText(escapes.ReplaceAllString(text, "")) }

type field struct {
	name  string
	value any
}

func fields(output string) []field {
	dec := json.NewDecoder(strings.NewReader(output))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []field
	for dec.More() {
		name, err := dec.Token()
		var value any
		if err != nil || dec.Decode(&value) != nil {
			return out
		}
		out = append(out, field{fmt.Sprint(name), value})
	}
	return out
}

func gave(output string, name func(field string) string) string {
	if !strings.HasPrefix(strings.TrimSpace(output), "{") {
		lines := strings.Split(strings.TrimRight(output, " \r\n\t"), "\n")
		return clean(lines[len(lines)-1])
	}
	var out []string
	for _, f := range fields(output) {
		if text := valueText(f.value); text != "" {
			out = append(out, name(f.name)+" "+text)
		}
	}
	return strings.Join(out, " · ")
}

func valueText(value any) string {
	switch v := value.(type) {
	case nil, map[string]any:
		return ""
	case []any:
		return strconv.Itoa(len(v))
	}
	return short(clean(domain.FormatValue(value)))
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return clean(line)
}

func short(text string) string {
	if commitHash.MatchString(text) {
		return text[:7]
	}
	return text
}

func fill(text string, output func(step string) string) (string, bool) {
	whole := true
	text = blank.ReplaceAllStringFunc(text, func(place string) string {
		m := blank.FindStringSubmatch(place)
		for _, f := range fields(output(m[1])) {
			if f.name == m[2] {
				if value := valueText(f.value); value != "" {
					return value
				}
			}
		}
		whole = false
		return ""
	})
	return strings.TrimSpace(text), whole && strings.TrimSpace(text) != ""
}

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

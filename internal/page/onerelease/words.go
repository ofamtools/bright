package onerelease

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/page"
)

func number(n int) string { return fmt.Sprint(n) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func upper(text string) string {
	if text == "" {
		return ""
	}
	r := []rune(text)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// join puts two texts together that may be empty.
func join(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + ": " + b
}

func ran(st page.StepResult) time.Duration { return time.Duration(st.DurationMs) * time.Millisecond }

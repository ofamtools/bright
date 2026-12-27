package releasebook

import (
	"fmt"
	"unicode"
)

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// times is how often something was done.
func times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return fmt.Sprintf("%d times", n)
}

// Nth is the number of a try: 1st, 2nd.
func Nth(n int) string {
	end := "th"
	if n/10%10 != 1 {
		switch n % 10 {
		case 1:
			end = "st"
		case 2:
			end = "nd"
		case 3:
			end = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, end)
}

// with puts before in front of a text that is not empty.
func with(before, text string) string {
	if text == "" {
		return ""
	}
	return before + text
}

func upper(text string) string {
	if text == "" {
		return ""
	}
	r := []rune(text)
	return string(unicode.ToUpper(r[0])) + string(r[1:])
}

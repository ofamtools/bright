package releasebook

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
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

// TryWith is a try and why it brought nothing out: "2nd try failed at ...", or "2nd try: ...".
func TryWith(n int, why string) string {
	if strings.HasPrefix(why, "failed at ") {
		return Nth(n) + " try " + why
	}
	return Nth(n) + " try" + with(": ", why)
}

// Day is a time as people say it: with the hour while that counts.
func Day(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return "today " + at.Format("15:04")
	}
	if at.Year() == now.Year() {
		return at.Format("2 January 15:04")
	}
	return at.Format("2 January 2006")
}

// Here says what this machine had of a release, or when its work began.
func (b *Book) Here(rel Release, now time.Time) string {
	if rel.State() == domain.ReleaseAtWork {
		return "began " + rel.Record().CreatedAt.Local().Format("15:04")
	}
	installed := ""
	if at := domain.EntryTime(rel.Record(), "installedAt"); !at.IsZero() {
		if installed = "installed " + Day(at, now); at.Local().Format(time.DateOnly) == rel.At().Local().Format(time.DateOnly) {
			installed = "installed " + at.Local().Format("15:04")
		}
	}
	ran, still, known := b.RanHere(rel)
	switch {
	case known && still:
		return strings.TrimPrefix(installed+", runs here now", ", ")
	case known && ran < time.Minute:
		return "ran here for under a minute"
	case known:
		return "ran here for " + domain.ShortAge(ran)
	}
	return installed
}

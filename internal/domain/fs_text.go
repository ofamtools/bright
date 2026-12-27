package domain

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// ErrNotText says that a file holds something else than text.
var ErrNotText = errors.New("this is not a text file")

// ReadFSText reads the text of a file from the disk, at most limit bytes of it. cut says that
// the file goes on after that; the text ends with a whole line then, if it has one.
func ReadFSText(path string, limit int) (text string, cut bool, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() { // a pipe would never answer
		return "", false, ErrNotText
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return "", false, err
	}
	if len(raw) > limit {
		cut, raw = true, raw[:limit]
		if at := strings.LastIndexByte(string(raw), '\n'); at > 0 {
			raw = raw[:at+1]
		}
		for n := 0; n < utf8.UTFMax && len(raw) > 0 && !utf8.Valid(raw); n++ {
			raw = raw[:len(raw)-1] // the limit can be in the middle of a letter
		}
	}
	if slices.Contains(raw, 0) || !utf8.Valid(raw) {
		return "", false, ErrNotText
	}
	return strings.ReplaceAll(strings.TrimPrefix(string(raw), "\ufeff"), "\r\n", "\n"), cut, nil
}

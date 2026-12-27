package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// ErrFileChanged means that a file is not the one any more that somebody read before.
var ErrFileChanged = errors.New("the file was changed since it was read")

// TextStamp names a text, so that somebody who read a file can say later which one it was.
func TextStamp(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

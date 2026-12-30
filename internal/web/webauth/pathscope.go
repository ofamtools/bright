package webauth

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// ResolvePathForScope canonicalizes p and resolves symlinks on existing ancestors.
func ResolvePathForScope(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	cur, tail := clean, []string(nil)
	for parent := filepath.Dir(cur); parent != cur; cur, parent = parent, filepath.Dir(parent) {
		tail = append(tail, filepath.Base(cur))
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
	}
	return clean
}

// PathWithinRoot reports whether target equals root or resides strictly beneath root.
func PathWithinRoot(target, root string) bool {
	if target == "" || root == "" {
		return false
	}
	return target == root || strings.HasPrefix(target, strings.TrimRight(root, string(os.PathSeparator))+string(os.PathSeparator))
}

// SanitizeUploadFilename cleans an untrusted client filename into a safe basename.
func SanitizeUploadFilename(raw string) string {
	base := filepath.Base(strings.TrimSpace(raw))
	if base == "" || base == "." || base == "/" || base == ".." {
		return "upload.bin"
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	var sb strings.Builder
	for _, r := range stem {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			sb.WriteRune(r)
		} else if unicode.IsSpace(r) {
			sb.WriteByte('-')
		}
		if sb.Len() >= 64 {
			break
		}
	}
	cleanStem := strings.Trim(sb.String(), "-.")
	if cleanStem == "" {
		cleanStem = "upload"
	}
	var eb strings.Builder
	for _, r := range strings.ToLower(ext) {
		if r == '.' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			eb.WriteRune(r)
		}
		if eb.Len() >= 16 {
			break
		}
	}
	cleanExt := eb.String()
	if cleanExt == "." {
		cleanExt = ""
	}
	return cleanStem + cleanExt
}

// SavedUpload holds metadata for an atomically saved uploaded file.
type SavedUpload struct {
	SafeName  string
	SavedPath string
	Size      int64
	SHA256    string
	MimeType  string
}

// SaveUploadedFile streams src into dir atomically with a unique timestamp-hash prefix,
// enforcing maxBytes and returning the saved file metadata.
func SaveUploadedFile(dir, rawName string, src io.Reader, maxBytes int64) (SavedUpload, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return SavedUpload{}, err
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return SavedUpload{}, err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = tmp.Close(); _ = os.Remove(tmpPath) }

	h := sha256.New()
	var sniff [512]byte
	sniffN, _ := io.ReadFull(src, sniff[:])
	written, err := io.Copy(io.MultiWriter(tmp, h), io.MultiReader(
		strings.NewReader(string(sniff[:sniffN])),
		io.LimitReader(src, maxBytes+1-int64(sniffN)),
	))
	if err != nil {
		cleanup()
		return SavedUpload{}, err
	}
	if written > maxBytes {
		cleanup()
		return SavedUpload{}, &http.MaxBytesError{Limit: maxBytes}
	}
	if err := cmp.Or(tmp.Chmod(0o644), tmp.Close()); err != nil {
		cleanup()
		return SavedUpload{}, err
	}

	digest := hex.EncodeToString(h.Sum(nil))
	safeName := SanitizeUploadFilename(rawName)
	ts := time.Now().UTC().Format("20060102-150405")
	savedPath := filepath.Join(dir, fmt.Sprintf("%s-%s-%s", ts, digest[:8], safeName))
	if abs, err := filepath.Abs(savedPath); err == nil {
		savedPath = abs
	}
	if err := os.Rename(tmpPath, savedPath); err != nil {
		_ = os.Remove(tmpPath)
		return SavedUpload{}, err
	}
	mimeType := strings.TrimSpace(strings.Split(http.DetectContentType(sniff[:sniffN]), ";")[0])
	return SavedUpload{
		SafeName:  safeName,
		SavedPath: savedPath,
		Size:      written,
		SHA256:    digest,
		MimeType:  mimeType,
	}, nil
}

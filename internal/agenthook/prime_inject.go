package agenthook

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/setup"
	"ofam.dev/mabuchii/internal/store"
)

const (
	sessionStartLimit          = 1200 * time.Millisecond
	sessionStartTruncateSuffix = "\n\n...(truncated; run `mabu prime` for full output)"
)

type sessionStartEnvelope struct {
	HookSpecificOutput sessionStartOutput `json:"hookSpecificOutput"`
}

type sessionStartOutput struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

func isSessionStartEvent(event map[string]json.RawMessage) bool {
	if len(event) == 0 {
		return false
	}
	for _, key := range []string{"hook_event_name", "hookEventName", "event"} {
		raw, ok := event[key]
		if !ok {
			continue
		}
		var name string
		if json.Unmarshal(raw, &name) != nil {
			continue
		}
		name = strings.TrimSpace(name)
		if strings.EqualFold(name, "SessionStart") || strings.EqualFold(name, "session_start") {
			return true
		}
	}
	return false
}

func dbPath(getenv func(string) string) string {
	if db := strings.TrimSpace(domain.EnvFrom(getenv, "DB")); db != "" {
		if db == ":memory:" {
			return ""
		}
		return db
	}
	if domain.EnvFrom(getenv, "HOOK_SOCKET") == SocketOff {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return domain.DefaultDBPath(home)
}

func buildSessionStartPayload(ctx context.Context, paneID string, getenv func(string) string) []byte {
	db := dbPath(getenv)
	if db == "" {
		return nil
	}
	st, err := store.OpenReadOnly(db)
	if err != nil {
		return nil
	}
	defer st.Close()
	return formatSessionStartPayload(
		ctx,
		st,
		paneID,
		domain.EnvFrom(getenv, "TASK_ID"),
		domain.EnvFrom(getenv, "PROJECT_ID"),
	)
}

func formatSessionStartPayload(ctx context.Context, st *store.Store, paneID, taskID, projectID string) []byte {
	if st == nil || paneID == "" {
		return nil
	}
	if !st.SettingBool(ctx, domain.HooksSessionStartAutoPrimeSetting, true) {
		return nil
	}
	maxBytes := st.SettingInt(ctx, domain.HooksSessionStartPrimeMaxBytesSetting, domain.DefaultSessionStartPrimeMaxBytes)
	if maxBytes <= 0 {
		maxBytes = domain.DefaultSessionStartPrimeMaxBytes
	}
	prime := truncatePrime(setup.FormatPrimeFor(ctx, st, paneID, taskID, projectID), maxBytes)
	if prime == "" {
		return nil
	}
	raw, err := json.Marshal(sessionStartEnvelope{
		HookSpecificOutput: sessionStartOutput{
			HookEventName:     "SessionStart",
			AdditionalContext: prime,
		},
	})
	if err != nil {
		return nil
	}
	return append(raw, '\n')
}

func truncatePrime(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	if maxBytes <= len(sessionStartTruncateSuffix) {
		return truncateUTF8(s, maxBytes)
	}
	budget := maxBytes - len(sessionStartTruncateSuffix)
	cut := truncateUTF8(s, budget)
	if nl := strings.LastIndexByte(cut, '\n'); nl >= budget/2 {
		cut = cut[:nl]
	}
	return strings.TrimRight(cut, " \t\r\n") + sessionStartTruncateSuffix
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

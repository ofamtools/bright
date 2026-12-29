package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

type keyWriterBackend struct {
	*spyMuxBackend
	keys []string
	err  error
}

func (b *keyWriterBackend) WriteKeys(_ string, raw []byte) error {
	b.keys = append(b.keys, string(raw))
	return b.err
}

func TestKeysGoToThePaneAsTheSettingAndTheDaemonAllow(t *testing.T) {
	const shiftEnter = "\x1b[57414;2u"
	for _, tc := range []struct {
		name        string
		on          bool
		err         error
		keys, plain int
	}{
		{name: "on", on: true, keys: 1},
		{name: "off", plain: 1},
		{name: "an older daemon", on: true, err: mux.ErrPlainKeysOnly, keys: 1, plain: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &keyWriterBackend{err: tc.err, spyMuxBackend: &spyMuxBackend{
				panes: map[string]mux.PaneInfo{"pane-1": {ID: "pane-1", Status: "running", Alive: true}},
			}}
			a, _ := newClipboardTestApp(t, b)
			if _, err := a.store.Upsert(context.Background(), "setting", domain.ProgramKeysSetting, map[string]any{"value": tc.on}); err != nil {
				t.Fatal(err)
			}
			a.refreshCacheIfNeeded()
			a.ui.majorMode, a.ui.activeTermPaneID = "terminal", "pane-1"
			a.HandleKeyForTest(keymap.DecodeKeys([]byte(shiftEnter))[0])
			plain := b.writes["pane-1"]
			if len(b.keys) != tc.keys || len(plain) != tc.plain || tc.plain == 1 && string(plain[0]) != "\r" {
				t.Fatalf("keys %q, plain %q", b.keys, plain)
			}
		})
	}
}

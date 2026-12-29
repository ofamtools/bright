package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/audio"
)

type fakeAudioBackend struct {
	view       domain.AudioView
	lastKind   string
	lastDevice string
	vol        domain.AudioVolume
}

func (f *fakeAudioBackend) Snapshot(_ context.Context, _ audio.DictationConfig) (domain.AudioView, error) {
	v := f.view
	v.Volume = f.vol
	return v, nil
}
func (f *fakeAudioBackend) MediaControl(_ context.Context, app, op string) (string, error) {
	return app + ":" + op, nil
}
func (f *fakeAudioBackend) SetDefaultDevice(_ context.Context, kind, name string) error {
	f.lastKind, f.lastDevice = kind, name
	return nil
}
func (f *fakeAudioBackend) SetVolume(_ context.Context, kind string, level int) (domain.AudioVolume, error) {
	if kind == domain.AudioDeviceInput {
		f.vol.InputVolume = level
	} else {
		f.vol.OutputVolume = level
	}
	return f.vol, nil
}
func (f *fakeAudioBackend) SetMute(_ context.Context, kind string, muted bool) (domain.AudioVolume, error) {
	if kind == domain.AudioDeviceInput {
		f.vol.InputMuted = muted
	} else {
		f.vol.OutputMuted = muted
	}
	return f.vol, nil
}
func (f *fakeAudioBackend) ToggleMute(_ context.Context, kind string) (domain.AudioVolume, error) {
	if kind == domain.AudioDeviceInput {
		f.vol.InputMuted = !f.vol.InputMuted
	} else {
		f.vol.OutputMuted = !f.vol.OutputMuted
	}
	return f.vol, nil
}
func (f *fakeAudioBackend) DetectDictation(_ audio.DictationConfig) domain.DictationCapability {
	return domain.DictationCapability{Available: true}
}
func (f *fakeAudioBackend) StartRecording(_ context.Context, _, _ string) (*audio.Recorder, error) {
	return nil, nil
}
func (f *fakeAudioBackend) Transcribe(_ context.Context, _ audio.DictationConfig, _ string) (string, string, error) {
	return "hello", "fake", nil
}

func TestAudioDirectionParameterization(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	d := dispatch.New(st, catalog.NewDefault(), nil, nil)
	fb := &fakeAudioBackend{
		view: domain.AudioView{
			Platform: "darwin",
			Outputs:  []domain.AudioDevice{{Name: "Studio Speakers", Kind: domain.AudioDeviceOutput}},
			Inputs:   []domain.AudioDevice{{Name: "USB Mic", Kind: domain.AudioDeviceInput}},
		},
		vol: domain.AudioVolume{OutputVolume: 40, InputVolume: 65},
	}
	d.UseAudioBackend(fb)

	for _, tc := range []struct {
		action   string
		args     map[string]any
		wantMsg  string
		wantKind string
	}{
		{"audio.devices", map[string]any{"kind": "output"}, "1 output audio device(s)", ""},
		{"audio.devices", map[string]any{"kind": "input"}, "1 input audio device(s)", ""},
		{"audio.devices", map[string]any{}, "2 all audio device(s)", ""},
		{"audio.set_output", map[string]any{"device": "Studio Speakers"}, "Output device -> Studio Speakers", domain.AudioDeviceOutput},
		{"audio.set_input", map[string]any{"device": "USB Mic"}, "Input device -> USB Mic", domain.AudioDeviceInput},
		{"audio.volume", map[string]any{"kind": "output", "delta": 10}, "Output volume -> 50%", ""},
		{"audio.volume", map[string]any{"kind": "input", "delta": -15}, "Input volume -> 50%", ""},
		{"audio.mute", map[string]any{"kind": "output", "state": "on"}, "Output muted", ""},
		{"audio.mute", map[string]any{"kind": "input", "state": "toggle"}, "Input muted", ""},
		{"audio.mute", map[string]any{"kind": "input", "state": "off"}, "Input unmuted", ""},
	} {
		res, err := d.Execute(ctx, tc.action, tc.args)
		if err != nil {
			t.Fatalf("%s(%v): %v", tc.action, tc.args, err)
		}
		if res.Message != tc.wantMsg {
			t.Errorf("%s message = %q, want %q", tc.action, res.Message, tc.wantMsg)
		}
		if tc.wantKind != "" && fb.lastKind != tc.wantKind {
			t.Errorf("%s backend kind = %q, want %q", tc.action, fb.lastKind, tc.wantKind)
		}
	}
}

func TestGenericPropertyHandlersParity(t *testing.T) {
	ctx := context.Background()
	st, d := newRulesTestDispatcher(t)

	if _, err := st.Upsert(ctx, "task", "t-gen", map[string]any{"title": "Generic Task", "status": "todo", "priority": "p2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(ctx, "turn", "tr-gen", map[string]any{"title": "Turn", "unread": true, "starred": false}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(ctx, "comment", "c-gen", map[string]any{"title": "Note", "unread": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(ctx, "decision", "d-gen", map[string]any{"title": "Choice", "status": "answered"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(ctx, "rule", "r-gen", map[string]any{"title": "My Rule", "enabled": true}); err != nil {
		t.Fatal(err)
	}

	// Bool toggles & explicit sets.
	if _, err := d.Execute(ctx, "record.toggle_star", map[string]any{"kind": "task", "id": "t-gen"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "record.toggle_mark", map[string]any{"kind": "task", "id": "t-gen", "marked": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "turn.toggle_read", map[string]any{"id": "tr-gen"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "turn.toggle_star", map[string]any{"id": "tr-gen"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "comment.mark_read", map[string]any{"id": "c-gen"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "rule.toggle", map[string]any{"id": "r-gen"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "decision.reopen", map[string]any{"id": "d-gen"}); err != nil {
		t.Fatal(err)
	}

	// Pick property: empty opens picker, value mutates via rules.
	pickOpen, err := d.Execute(ctx, "task.pick_priority", map[string]any{"id": "t-gen"})
	if err != nil || pickOpen.UIEffect != "task.pick_priority" {
		t.Fatalf("empty task.pick_priority = %+v, err=%v", pickOpen, err)
	}
	if _, err := d.Execute(ctx, "task.pick_priority", map[string]any{"id": "t-gen", "priority": "p0"}); err != nil {
		t.Fatal(err)
	}

	// List action table check.
	listRes, err := d.Execute(ctx, "task.list", map[string]any{"status": "todo"})
	if err != nil || !strings.Contains(listRes.Message, "task(s)") {
		t.Fatalf("task.list = %+v, err=%v", listRes, err)
	}

	// Verify persisted mutations.
	tk, _ := st.Get(ctx, domain.Ref{Kind: "task", ID: "t-gen"})
	if !tk.BoolProp("starred") || !tk.BoolProp("marked") || tk.StringProp("priority") != "p0" {
		t.Fatalf("unexpected task state: %+v", tk.Props)
	}
	tr, _ := st.Get(ctx, domain.Ref{Kind: "turn", ID: "tr-gen"})
	if tr.BoolProp("unread") || !tr.BoolProp("starred") {
		t.Fatalf("unexpected turn state: %+v", tr.Props)
	}
	cm, _ := st.Get(ctx, domain.Ref{Kind: "comment", ID: "c-gen"})
	if cm.BoolProp("unread") {
		t.Fatalf("expected comment unread=false, got %+v", cm.Props)
	}
	dc, _ := st.Get(ctx, domain.Ref{Kind: "decision", ID: "d-gen"})
	if dc.StringProp("status") != "open" {
		t.Fatalf("expected decision status=open, got %q", dc.StringProp("status"))
	}
	rl, _ := st.Get(ctx, domain.Ref{Kind: "rule", ID: "r-gen"})
	if rl.BoolProp("enabled") {
		t.Fatalf("expected rule enabled=false, got %+v", rl.Props)
	}
}

package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/store"
)

func TestVideoTranscribeAndExtractFramesFailHonestlyWithoutMutatingRecord(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	vid, err := st.Create(ctx, "video", "vid-honest-1", map[string]any{
		"title":  "Demo Clip",
		"path":   "/tmp/demo.mp4",
		"status": "raw",
	})
	if err != nil {
		t.Fatalf("create video: %v", err)
	}
	disp := New(st, catalog.NewDefault(), nil, nil)

	for _, action := range []string{"video.transcribe", "video.extract_frames"} {
		t.Run(action, func(t *testing.T) {
			if _, err := disp.Execute(ctx, action, map[string]any{"id": vid.ID}); err == nil {
				t.Fatalf("%s unexpectedly succeeded without running real work", action)
			} else if !strings.Contains(strings.ToLower(err.Error()), "not implemented") {
				t.Fatalf("%s error = %q, want clear not-implemented message", action, err.Error())
			}

			got, err := st.Get(ctx, vid.Ref())
			if err != nil {
				t.Fatalf("reload video: %v", err)
			}
			if got.StringProp("status") != "raw" {
				t.Fatalf("%s mutated status to %q, want unchanged \"raw\"", action, got.StringProp("status"))
			}
			if got.StringProp("transcript") != "" {
				t.Fatalf("%s wrote fake transcript %q", action, got.StringProp("transcript"))
			}
			if got.StringProp("keyframesNote") != "" {
				t.Fatalf("%s wrote fake keyframesNote %q", action, got.StringProp("keyframesNote"))
			}

			// Missing video still fails cleanly.
			if _, err := disp.Execute(ctx, action, map[string]any{"id": "vid-missing"}); err == nil {
				t.Fatalf("%s on missing video unexpectedly succeeded", action)
			}
		})
	}
}

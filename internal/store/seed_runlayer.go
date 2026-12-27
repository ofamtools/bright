package store

import (
	"context"
	"errors"

	"bright/internal/domain"
)

const (
	olderRunlayerNotes = "Opt-in Runlayer integration template. Set RUNLAYER_API_KEY in your environment and toggle enabled=true."
	olderSlackNotes    = "Opt-in Slack integration template. Set SLACK_BOT_TOKEN in your environment, set channelOrScope, and toggle enabled=true."
)

// seedRunlayerEndpoint fills in the two integrations that came with Bright before anything used
// them. One that somebody changed or turned on stays as it is.
func seedRunlayerEndpoint(ctx context.Context, s *Store) error {
	for id, now := range map[string]struct {
		older string
		patch map[string]any
	}{
		"int-runlayer": {olderRunlayerNotes, map[string]any{
			"endpoint": domain.RunlayerEndpoint, "authKind": "mcp",
			"notes": "The Runlayer proxy on this machine. It keeps the logins of Slack, Linear and the others; Bright keeps none. Turn it on, then turn on a connector. When the proxy wants a key: put the name of its header into authHeader and the key into the environment variable.",
		}},
		"int-slack": {olderSlackNotes, map[string]any{
			"notes": "Slack messages come in through Runlayer: turn on the integration Runlayer and the connector Slack. Nothing uses this one yet.",
		}},
	} {
		rec, err := s.Get(ctx, domain.Ref{Kind: "integration", ID: id})
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if rec.BoolProp("enabled") || rec.StringProp("endpoint") != "" || rec.StringProp("notes") != now.older {
			continue
		}
		if _, err := s.Patch(Automatic(ctx), rec.Ref(), now.patch); err != nil {
			return err
		}
	}
	return nil
}

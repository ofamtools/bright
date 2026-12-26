package store

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"bright/internal/domain"
)

func offLimitsSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.OffLimitsSetting: {
			"title": "Off Limits", "value": "", "valueType": "string", "category": "agents", "listOf": domain.OffLimitsWord,
			"description": "What Bright never starts on this machine, separated by commas: brand:Anthropic (everything of that brand), program:codex, model:opus (every opus; a full name holds only for that one), online (only what runs on this machine itself stays). Agents are told too. Empty: nothing is off limits.",
		},
	}
}

func offLimitsNounProps() map[string][]map[string]any {
	online := []string{domain.OnlineYes, domain.OnlineNo, domain.OnlineByModel}
	return map[string][]map[string]any{
		"harness": {
			{"name": "brand", "type": string(domain.PropString), "description": "Who makes it, such as Anthropic. The list Off Limits can block a brand."},
			{"name": "online", "type": string(domain.PropEnum), "options": online, "description": "Whether its models run online, on this machine itself, or whether that depends on the model."},
			{"name": "modelNames", "type": string(domain.PropString), "listOf": "name", "description": "Words in the names of its models. A model with such a word has the brand of this program, also in another program."},
		},
		"profile": {
			{"name": "brand", "type": string(domain.PropString), "description": "Who makes the model. Empty: as its name or its program says."},
			{"name": "online", "type": string(domain.PropEnum), "options": online[:2], "description": "Whether the model runs online or on this machine itself. Empty: as its name or its program says."},
		},
	}
}

// harnessFacts are who makes the programs that Bright comes with, and where their models run.
func harnessFacts() map[string]map[string]any {
	facts := func(brand, online, names string) map[string]any {
		return map[string]any{"brand": brand, "online": online, "modelNames": names}
	}
	return map[string]map[string]any{
		"claude":      facts("Anthropic", domain.OnlineYes, "claude,opus,sonnet,haiku,fable"),
		"codex":       facts("OpenAI", domain.OnlineYes, "gpt,codex,o3,o4"),
		"antigravity": facts("Google", domain.OnlineYes, "gemini"),
		"omp":         facts("", domain.OnlineByModel, ""),
		"shell":       facts("", domain.OnlineNo, ""),
	}
}

// seedOffLimits adds the facts to the program records, and how they are asked. What a record
// says already stays.
func seedOffLimits(ctx context.Context, s *Store) error {
	asked := helperProgramFacts()
	for id, facts := range harnessFacts() {
		maps.Copy(facts, asked[id])
		rec, err := s.Get(ctx, domain.Ref{Kind: "harness", ID: id})
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		patch := map[string]any{}
		for name, value := range facts {
			if _, has := rec.Props[name]; !has {
				patch[name] = value
			}
		}
		if len(patch) == 0 {
			continue
		}
		if _, err := s.Patch(Automatic(ctx), rec.Ref(), patch); err != nil {
			return err
		}
	}
	return nil
}

// OffLimits is the list of what must not be started, as it is now.
func (s *Store) OffLimits(ctx context.Context) (domain.OffLimits, error) {
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: domain.OffLimitsSetting})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return domain.OffLimits{}, err
	}
	harnesses, err := s.List(ctx, domain.Query{Kind: "harness", IncludeArchived: true})
	if err != nil {
		return domain.OffLimits{}, err
	}
	profiles, err := s.List(ctx, domain.Query{Kind: "profile", IncludeArchived: true})
	return domain.NewOffLimits(domain.FormatValue(rec.Props["value"]), harnesses, profiles), err
}

// MayStart is the one gate in front of every agent program and model that Bright starts. A
// list that cannot be read lets nothing through.
func (s *Store) MayStart(ctx context.Context, start domain.ProgramStart) error {
	list, err := s.OffLimits(ctx)
	if err != nil {
		return fmt.Errorf("the list of what is off limits could not be read, so nothing was started: %w", err)
	}
	return list.Check(start)
}

// StartRules is the gate and the note for agents, for what starts panes.
type StartRules struct{ store *Store }

// StartRules gives the rules as they are at each moment.
func (s *Store) StartRules() StartRules { return StartRules{store: s} }

func (r StartRules) MayStart(start domain.ProgramStart) error {
	return r.store.MayStart(context.Background(), start)
}

// NoteFor is what an agent has to hear that was told the list told, and the list now.
func (r StartRules) NoteFor(told string) (note, now string) {
	list, err := r.store.OffLimits(context.Background())
	if err != nil {
		return "", told
	}
	return list.NewsSince(told)
}

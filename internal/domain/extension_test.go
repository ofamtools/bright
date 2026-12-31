package domain

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
)

func TestExtensionCatalogJSONParsing(t *testing.T) {
	raw := []byte(`{
		"name": "git",
		"title": "Git Extension",
		"version": "1.2.0",
		"description": "Git helpers",
		"actions": [
			{
				"id": "status",
				"title": "Git Status",
				"description": "Show git status",
				"outputMode": "snippet",
				"params": [
					{"name": "short", "type": "bool", "default": true}
				]
			},
			{
				"id": "git.sync",
				"title": "Sync Branch",
				"params": [
					{"name": "remote", "required": true}
				]
			}
		]
	}`)

	spec, err := ParseExtensionCatalogJSON("mabuchii-git", "/usr/local/bin/mabuchii-git", raw)
	if err != nil {
		t.Fatalf("ParseExtensionCatalogJSON: %v", err)
	}
	if spec.ID != "ext-git" {
		t.Fatalf("expected ID ext-git, got %q", spec.ID)
	}
	if spec.Name != "git" || spec.Binary != "mabuchii-git" || spec.Path != "/usr/local/bin/mabuchii-git" {
		t.Fatalf("unexpected metadata: %+v", spec)
	}
	if spec.Status != ExtensionStatusReady || !spec.Enabled || spec.ActionCount != 2 {
		t.Fatalf("unexpected status/count: %+v", spec)
	}
	if spec.Actions[0].ID != "git.status" || spec.Actions[0].Noun != "git" || spec.Actions[0].Verb != "status" {
		t.Fatalf("expected normalized action id git.status, got %+v", spec.Actions[0])
	}
	if spec.Actions[0].OutputMode != CLIActionOutputSnippet {
		t.Fatalf("expected snippet outputMode, got %q", spec.Actions[0].OutputMode)
	}
	if spec.Actions[1].Params[0].Type != "string" {
		t.Fatalf("expected default param type string, got %q", spec.Actions[1].Params[0].Type)
	}

	// Bare array format is also supported and derives name/title from binary.
	bare, err := ParseExtensionCatalogJSON("mabuchii-deploy", "/bin/mabuchii-deploy", []byte(`[{"name":"rollout","description":"Deploy release"}]`))
	if err != nil {
		t.Fatalf("bare catalog parse: %v", err)
	}
	if bare.ID != "ext-deploy" || bare.Title != "Deploy" || len(bare.Actions) != 1 || bare.Actions[0].ID != "deploy.rollout" {
		t.Fatalf("unexpected bare extension spec: %+v", bare)
	}

	if _, err := ParseExtensionCatalogJSON("mabuchii-bad", "/bin/mabuchii-bad", []byte(`{not json`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if _, err := ParseExtensionCatalogJSON("mabuchii-empty", "/bin/mabuchii-empty", []byte(`   `)); err == nil {
		t.Fatal("expected error for empty JSON")
	}

	// Non-mabuchii-* binary (e.g. o-json-v3) with pages, bindings, and nouns.
	rich, err := ParseExtensionCatalogJSON("o-json-v3", "/usr/local/bin/o-json-v3", []byte(`{
		"name": "o-json-v3",
		"title": "JSON Studio",
		"actions": [{"id": "format", "title": "Format JSON"}],
		"pages": [{"id": "pg-json", "title": "JSON Studio", "pageKind": "extension", "args": ["--readonly"]}],
		"bindings": [{"key": "F", "action": "json.flatten", "label": "Flatten"}],
		"nouns": [{"kind": "json_schema", "plural": "JSON Nodes", "icon": "{}"}]
	}`))
	if err != nil {
		t.Fatalf("ParseExtensionCatalogJSON o-json-v3: %v", err)
	}
	if rich.ID != "ext-o-json-v3" || len(rich.Pages) != 1 || rich.Pages[0].Binary != "/usr/local/bin/o-json-v3" {
		t.Fatalf("unexpected rich pages: %+v", rich)
	}
	if len(rich.Bindings) != 1 || rich.Bindings[0].Mode != "minor.tool.o-json-v3" {
		t.Fatalf("unexpected rich bindings: %+v", rich.Bindings)
	}
	if len(rich.Nouns) != 1 || rich.Nouns[0].Kind != "json_schema" || rich.Nouns[0].MinorMode != "minor.json_schema" {
		t.Fatalf("unexpected rich nouns: %+v", rich.Nouns)
	}
}

func TestCLIActionParseAndRoundTrip(t *testing.T) {
	rec := Record{
		Kind: "cli_action",
		ID:   "cli-deploy-env",
		Props: map[string]any{
			"title":      "Deploy Environment",
			"actionId":   "deploy.env",
			"command":    "deploy --env $env --tag ${tag}",
			"outputMode": "interactive",
			"enabled":    true,
			"params":     `[{"name":"env","type":"string","required":true,"enum":["staging","prod"]},{"name":"tag","type":"string","default":"latest"}]`,
			"tags":       []string{"ops", "deploy"},
		},
	}

	spec := ParseCLIAction(rec)
	if spec.ActionID != "deploy.env" || spec.OutputMode != CLIActionOutputInteractive || !spec.Enabled {
		t.Fatalf("unexpected parsed CLIActionSpec: %+v", spec)
	}
	if len(spec.Params) != 2 || spec.Params[0].Name != "env" || !spec.Params[0].Required || len(spec.Params[0].Enum) != 2 {
		t.Fatalf("unexpected params: %+v", spec.Params)
	}

	actionSpec := spec.ToActionSpec()
	if actionSpec.ID != "deploy.env" || actionSpec.Noun != "deploy" || actionSpec.Verb != "env" || len(actionSpec.Params) != 2 {
		t.Fatalf("unexpected ActionSpec projection: %+v", actionSpec)
	}

	props := spec.ToProps()
	roundTrip := ParseCLIAction(Record{Kind: "cli_action", ID: spec.ID, Props: props})
	if roundTrip.Command != spec.Command || roundTrip.OutputMode != spec.OutputMode || len(roundTrip.Params) != 2 {
		t.Fatalf("round-trip mismatch: %+v", roundTrip)
	}
}

func TestCLIActionExpandCommand(t *testing.T) {
	params := []catalog.ParamSpec{
		{Name: "env", Type: "string", Required: true, Enum: []string{"dev", "staging", "prod"}},
		{Name: "envName", Type: "string", Default: "primary"},
		{Name: "tag", Type: "string", Default: "v1"},
	}

	expanded, err := ExpandCLIActionCommand(
		"deploy --env $env --name $envName --tag ${tag} --alt {{tag}} --home $HOME",
		params,
		map[string]any{"env": "staging", "envName": "blue-$tag"},
	)
	if err != nil {
		t.Fatalf("ExpandCLIActionCommand: %v", err)
	}
	want := "deploy --env staging --name blue-$tag --tag v1 --alt v1 --home $HOME"
	if expanded != want {
		t.Fatalf("expanded command mismatch:\n got: %q\nwant: %q", expanded, want)
	}

	// Missing required parameter errors clearly.
	if _, err := ExpandCLIActionCommand("deploy --env $env", params, nil); err == nil || !strings.Contains(err.Error(), "missing required parameter") {
		t.Fatalf("expected missing required parameter error, got %v", err)
	}

	// Enum violation errors clearly.
	if _, err := ExpandCLIActionCommand("deploy --env $env", params, map[string]any{"env": "invalid"}); err == nil || !strings.Contains(err.Error(), "invalid value") {
		t.Fatalf("expected enum error, got %v", err)
	}

	// $args JSON expansion works when template references $args.
	jsonExpanded, err := ExpandCLIActionCommand("mabuchii-git sync $args", nil, map[string]any{"branch": "main"})
	if err != nil {
		t.Fatalf("ExpandCLIActionCommand $args: %v", err)
	}
	if jsonExpanded != `mabuchii-git sync {"branch":"main"}` {
		t.Fatalf("unexpected $args expansion: %q", jsonExpanded)
	}
}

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
	want := "deploy --env 'staging' --name 'blue-$tag' --tag 'v1' --alt 'v1' --home $HOME"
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

	// $args JSON expansion works and is shell-quoted when template references $args.
	jsonExpanded, err := ExpandCLIActionCommand("mabuchii-git sync $args", nil, map[string]any{"branch": "main"})
	if err != nil {
		t.Fatalf("ExpandCLIActionCommand $args: %v", err)
	}
	if jsonExpanded != `mabuchii-git sync '{"branch":"main"}'` {
		t.Fatalf("unexpected $args expansion: %q", jsonExpanded)
	}
}

func TestCLIActionExpandCommandShellQuotingAndInjection(t *testing.T) {
	cases := []struct {
		name     string
		template string
		args     map[string]any
		want     string
	}{
		{
			name:     "unquoted semicolon and command substitution",
			template: "echo {{msg}}",
			args:     map[string]any{"msg": "foo; touch /tmp/pwn && $(id) | `uname`"},
			want:     "echo 'foo; touch /tmp/pwn && $(id) | `uname`'",
		},
		{
			name:     "unquoted single quote escaped",
			template: "echo $msg",
			args:     map[string]any{"msg": "it's $(id); rm -rf /"},
			want:     `echo 'it'\''s $(id); rm -rf /'`,
		},
		{
			name:     "double-quoted sole placeholder avoids double-quoting artifact",
			template: `ls "{{path}}"`,
			args:     map[string]any{"path": `my dir/"$(id)"; touch /tmp/pwn`},
			want:     `ls 'my dir/"$(id)"; touch /tmp/pwn'`,
		},
		{
			name:     "double-quoted embedded placeholder stays literal",
			template: `echo "hello {{name}}!"`,
			args:     map[string]any{"name": `world"$(id)'` + "`ls`"},
			want:     `echo "hello "'world"$(id)'\''` + "`ls`'" + `"!"`,
		},
		{
			name:     "double-quoted mixed env var and placeholder",
			template: `ls "$HOME/{{sub}}"`,
			args:     map[string]any{"sub": "a; touch /tmp/pwn"},
			want:     `ls "$HOME/"'a; touch /tmp/pwn'`,
		},
		{
			name:     "double-quoted escaped quote before placeholder",
			template: `echo "say \"{{msg}}\""`,
			args:     map[string]any{"msg": "$(id)"},
			want:     `echo "say \""'$(id)'"\""`,
		},
		{
			name:     "double-quoted literal without placeholders preserved",
			template: `echo "" "plain $HOME"`,
			args:     map[string]any{"msg": "unused"},
			want:     `echo "" "plain $HOME"`,
		},
		{
			name:     "single-quoted sole placeholder escapes inner single quotes",
			template: `echo '{{msg}}'`,
			args:     map[string]any{"msg": "a'; touch /tmp/pwn; echo 'b"},
			want:     `echo 'a'\''; touch /tmp/pwn; echo '\''b'`,
		},
		{
			name:     "single-quoted embedded placeholder escapes inner single quotes",
			template: `echo 'hi {{name}}!'`,
			args:     map[string]any{"name": "O'Brien $(id)"},
			want:     `echo 'hi O'\''Brien $(id)!'`,
		},
		{
			name:     "newline injection stays inside single quotes",
			template: "echo ${msg}",
			args:     map[string]any{"msg": "line1\ntouch /tmp/pwn"},
			want:     "echo 'line1\ntouch /tmp/pwn'",
		},
		{
			name:     "bare dollar respects identifier boundary",
			template: "echo $env $env_extra ${env}",
			args:     map[string]any{"env": "prod"},
			want:     "echo 'prod' $env_extra 'prod'",
		},
		{
			name:     "escaped dollar placeholder is not expanded",
			template: `echo \$env $env`,
			args:     map[string]any{"env": "prod"},
			want:     `echo \$env 'prod'`,
		},
		{
			name:     "args json payload with single quotes is shell-quoted",
			template: "tool run $args",
			args:     map[string]any{"branch": "main'; touch /tmp/pwn #"},
			want:     `tool run '{"branch":"main'\''; touch /tmp/pwn #"}'`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExpandCLIActionCommand(tc.template, nil, tc.args)
			if err != nil {
				t.Fatalf("ExpandCLIActionCommand: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got:\n  %q\nwant:\n  %q", got, tc.want)
			}
		})
	}

	if _, err := ExpandCLIActionCommand("echo $msg", nil, map[string]any{"msg": "bad\x00value"}); err == nil || !strings.Contains(err.Error(), "NUL") {
		t.Fatalf("expected NUL byte rejection, got %v", err)
	}
}

package setup

// SkillMarkdown is the embedded agent skill installed by `bright setup sync`
// and printed on demand by `bright skill`.
const SkillMarkdown = `---
name: bright
description: Interact with the bright TUI, multiplexer, SQLite data graph, custom TUI pages, tasks, questions, services, and pipelines via CLI and MCP when running inside a bright pane ($BRIGHT_PANE_ID).
---

# bright — Agent Playbook

When ` + "`$BRIGHT_PANE_ID`" + ` is set, you are running inside a live **bright** terminal pane.
Run ` + "`bright prime`" + ` at session start to inspect your live pane, active task tree, and linked artifacts.

## Environment Variables Injected Into Panes
- ` + "`$BRIGHT_PANE_ID`" + ` — this pane's ID (auto-used as ` + "`paneId`" + ` on created pages/artifacts)
- ` + "`$BRIGHT_TASK_ID`" + ` — active task ID (auto-used as ` + "`taskId`" + ` when set)
- ` + "`$BRIGHT_BIN`" + ` — path to the installed ` + "`bright`" + ` binary
- ` + "`$BRIGHT_RUN_ID`" + `, ` + "`$BRIGHT_STEP_ID`" + `, ` + "`$BRIGHT_ARTIFACTS_DIR`" + ` — set during pipeline stages

## Custom TUI Pages (` + "`page`" + ` noun)
Publish rich reports, audits, dashboards, or guides as first-class custom TUI pages (` + "`g v`" + ` or ` + "`g j`" + ` in bright):

### 1. Markdown Page
` + "```bash" + `
bright page create \
  --title "Architecture Audit" \
  --slug "arch-audit" \
  --kind markdown \
  --summary "Key findings and next steps" \
  --body "# Audit\n\n- Finding 1\n- Finding 2" \
  --pinned
` + "```" + `

### 2. Declarative Blocks Page (with Live SQLite Queries)
Supported block types: ` + "`heading`" + `, ` + "`text`" + `, ` + "`callout`" + `, ` + "`kv`" + `, ` + "`table`" + `, ` + "`checklist`" + `, ` + "`code`" + `, ` + "`records`" + ` (live store query!), ` + "`divider`" + `.

` + "```bash" + `
bright page create \
  --title "Release Dashboard" \
  --slug "release-dash" \
  --kind blocks \
  --blocks '[
    {"type":"callout","title":"Status","text":"All gates green","tone":"success"},
    {"type":"kv","title":"Build","items":[{"key":"Version","value":"v0.3.27"},{"key":"CI","value":"PASS","tone":"done"}]},
    {"type":"table","title":"Checks","columns":["Suite","Result"],"rows":[["go vet","PASS"],["archtest","PASS"]]},
    {"type":"checklist","title":"Launch","items":[{"label":"Tag release","done":true},{"label":"Upgrade daemon","done":false}]},
    {"type":"records","title":"Active Tasks","kind":"task","limit":10}
  ]'
` + "```" + `

Update an existing page in place (or pass the same ` + "`--slug`" + ` to ` + "`page create`" + `):
` + "```bash" + `
bright page update --id arch-audit --body "# Updated Audit\n..."
bright page list --json
` + "```" + `

## Core CLI & MCP Surface (100% Catalog Parity)
Every catalog action works identically via ` + "`bright <noun> <verb> [--flag val]`" + ` and MCP (` + "`bright mcp serve`" + ` / ` + "`bright mcp call <action> '<json>'`" + `):

- **Inspect catalog:** ` + "`bright help`" + ` · ` + "`bright mcp list`" + `
- **Tasks & subtasks:** ` + "`bright task create --title \"...\"`" + ` · ` + "`bright task add_subtask --id <task> --title \"...\"`" + ` · ` + "`bright task complete --id <task>`" + `
- **Questions (owner decisions):** ` + "`bright question ask --title \"...\" --details \"...\" --choices \"Option A,Option B\" --task-id \"$BRIGHT_TASK_ID\"`" + `
- **Documents, links & snippets:** ` + "`bright record create --kind document --props '{\"title\":\"...\",\"body\":\"...\"}'`" + ` · ` + "`bright link attach_task --id <link> --task-id <task>`" + `
- **Relations (graph):** ` + "`bright relation add --from-kind page --from-id <id> --edge attached_to --to-kind task --to-id \"$BRIGHT_TASK_ID\"`" + `
- **Custom nouns:** ` + "`bright noun define --kind <name> --plural \"...\" --properties '[...]'`" + `
- **Services:** ` + "`bright service create --title \"Dev Server\" --url http://localhost:3000 --port 3000 --pid 12345`" + `
- **Web UI:** ` + "`bright web open`" + ` · ` + "`bright web url`" + ` · ` + "`bright web serve`" + `
- **Panes:** ` + "`bright pane list`" + ` · ` + "`bright pane run_shell --command \"go test ./...\"`" + ` · ` + "`bright pane snapshot --id <pane>`" + `
- **Pipelines:** ` + "`bright pipeline report_artifact --path <file>`" + ` · ` + "`bright pipeline complete_step --summary \"...\"`" + `
`

// PrimePointerBlock is the compact marker-delimited guidance inserted into
// global agent instruction files by `bright setup sync`.
const PrimePointerBlock = `<!-- bright:begin -->
## Bright Live Guidance
When ` + "`BRIGHT_PANE_ID`" + ` is set, run ` + "`bright prime`" + ` at session start for live pane, task tree, and CLI/MCP context.
Run ` + "`bright skill`" + ` for the full bright playbook (custom TUI pages via ` + "`bright page create`" + `, questions, tasks, panes, and MCP).
<!-- bright:end -->`

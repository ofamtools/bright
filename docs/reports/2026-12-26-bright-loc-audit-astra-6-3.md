# Mabuchii at 52,126 lines — what has to move, what has to disappear

> [!NOTE]
> **Original Prompt (`task-1dbc5f23`):**
>
> do a review of bright to see why the size of the codebase has exploded and what concepts and data can be extracted and what subsystems can be formed and what subsystems or packages can be extracted into separate reusable libraries to enable composition and return the size of bright's codebase back to a managable size (<40,000-60,000 LOC) without sacrificing functionality or behavior. have astra 6.3, opus 5.6, and neon all act as orchestrators to do their own necessary research and provide their own independant reports that include explanatons of intermediate steps, which design principles they would apply, why, before/after and pros/cons. have them use the following skills: `/data-and-contracts` `/data-first-design` `/consolidation-audit` `/principle-foundational-thinking`

Independent review · Astra 6.3 · Mabuchii v0.3.135 · b44d946fd3bb6ca2a37d5851c66bafb8e67b271e · task-1dbc5f23 · lane-b26f1d4f

## 1. Executive verdict and budget

**Start with the cost of adding one more page.** A new checklist shipped its own tree, fold and scrolling machinery even though Tasks had already solved much of that interaction. The product also acquired real new responsibilities. Treating all of this growth as redundant would put working behavior at risk.

**Proposal.** Keep Mabuchii responsible for assembling the product, its workflows, records, defaults, device and daemon wiring. Deliver the same executable and default experiences. Aim for **52,126 non-test Go lines in the Mabuchii repository**. Under this allocation the arithmetic requires 160,296 lines in separately maintained modules and a further 56,142 net lines of Go eliminated through data and reuse. That leaves **212,422 Go lines maintained across the family**, plus definitions, assets and tests. A 40–60k ceiling for the whole family has no support in this evidence.

**Fact.** The local checkout is exactly the requested tag. Counted all tracked Go files by physical newline, including blank lines, comments, fixtures, prototypes, platform variants and tooling. Only the filename suffix _test.go separates tests. 1,006 production-side files plus 527 test files. Directory inventory in Appendix A. Package paths below are relative to internal/ except cmd/bright.

**DIFF · current vs proposed ownership.** First two numbers measured. Last three are design allowances, never realized savings. Each source row balances as Go today = Mabuchii + external + net reduction. Count adapters and new engines in their destinations.

| Pool | Go today | Tests | Mabuchii | External | Net cut |
| --- | --- | --- | --- | --- | --- |
| Shell | 38,802 | 29,589 | 14,000 | 11,000 | 13,802 |
| Pages | 74,859 | 24,570 | 13,500 | 35,000 | 26,359 |
| Gallery | 33,357 | 1,038 | 357 | 33,000 | 0 |
| Actions | 30,315 | 14,131 | 7,200 | 13,000 | 10,115 |
| Records | 32,366 | 8,564 | 6,500 | 20,000 | 5,866 |
| Canvas | 7,001 | 1,671 | 500 | 6,501 | 0 |
| Sessions | 12,294 | 5,171 | 3,000 | 9,294 | 0 |
| Automation | 18,397 | 9,423 | 3,500 | 14,897 | 0 |
| Git | 9,565 | 2,442 | 1,500 | 8,065 | 0 |
| Documents | 10,539 | 4,132 | 1,000 | 9,539 | 0 |
| Checks | 1,069 | 2,134 | 1,069 | 0 | 0 |
| Total | 268,564 | 102,865 | 52,126 | 160,296 | 56,142 |

<!-- loc-chart:start -->
> **Graphs (3 views):** [Chart 1 · LOC Allocation by Pool](#chart-1-loc-allocation-by-pool) — *Stacked Allocation (Mabuchii + External + Net Cut) · Production Go vs. Tests by Pool · Remaining Mabuchii Target LOC by Pool*
<!-- loc-chart:end -->


**Assumptions to challenge first.** Pages must retire 26,359 lines by replacing repeated navigation, drawing and assembly with definitions. Shell must retire 13,802 through one host, projection and effect path. Actions must retire 10,115 through definitions and routing. Records must retire 5,866 through defaults and property convergence. These are top-down targets. Even the entire 5,772 lines in 34 store/seed*.go files include necessary migrations. No row is a measured deletion opportunity. The zero-cut rows assume relocation with no net growth.

**Sensitivity.** Moving only the budgeted modules leaves 108,268 lines. Realizing only half the net cuts leaves 80,197. There are 7,873 lines of headroom under a strict 60,000 limit. If the gallery stays in this repository the plan lands at 85,126. Publish both repository and family totals at each checkpoint, including module versions, generated Go, definition rows, bytes and test counts. No credit for a nested module still in the checkout, a build tag or moving code into strings.

## 2. Why Mabuchii grew

**Fact · DIFF by release.** Identical count on Git tree blobs, grouped by first internal directory. A zero means no files at that path. Earlier responsibilities could have lived elsewhere.

| Non-test unless noted | v0.3.0 | v0.3.45 | v0.3.90 | v0.3.135 |
| --- | --- | --- | --- | --- |
| All Go excluding tests | 26290 | 86896 | 166738 | 268564 |
| Tests | 6830 | 26833 | 66936 | 102865 |
| page | 0 | 15343 | 44144 | 74859 |
| proto | 0 | 27908 | 33355 | 33357 |
| app | 9812 | 13428 | 23532 | 31935 |
| dispatch | 3329 | 6628 | 14358 | 24050 |
| domain | 639 | 1890 | 10848 | 18175 |
| store | 3416 | 4783 | 8277 | 14191 |
| pipeline | 1315 | 1665 | 3929 | 10903 |
| mdweb | 0 | 0 | 0 | 8298 |

<!-- loc-chart:start -->
> **Graphs (5 views):** [Chart 2 · Mabuchii Growth Over Time](#chart-2-bright-growth-over-time) — *Proportional Wall-Clock Time + Trend Fits · Growth Velocity (LOC Added per Hour) · Semi-Log Scale (Exponentiality Check) · Evenly-Spaced Release Tags (v0.3.0 → v0.3.135) · Subsystem Breakdown (page, proto, app, dispatch, ...)*
<!-- loc-chart:end -->


Endpoint diff v0.3.0 to v0.3.135 with rename detection off gives +255,394 and −13,120 production lines, net +242,274. Tests +96,265 and −230, net +96,035. These are endpoint changes, not cumulative commit churn.

- **Repeated feature cost.** Of the last 101,826 new net lines, page accounts for 30,715, dispatch 9,692 and app 8,403. app/page_host.go:85–137 installs 39 page IDs and five overlay entries in Go. The host already knows how to drive page.Page, yet a new layout still has a path to a constructor, private behavior and routing.
- **New capabilities.** mdweb alone added 8,298 since .90. It owns HTTP handling, polling, path confinement and atomic writes (mdweb/server.go:126–190,300–328,558). These are engineering responsibilities that remain after extraction.
- **Bundled experiments.** Gallery grew only two lines since .90. It is live product surface. app/app.go:100,115 supplies gallery.All by default. proto/gallery/gallery.go:14–17 orders Work, Neon, Astra, Opus and Fable sets. Removing proto would break that default.
- **Coupling.** Counting distinct first internal path segments in quoted import lines across non-test files gives app 23 peers and dispatch 21. mdweb and vt have zero. view imports page for contracts such as Graph (view/view.go:10–28), while subpackages under page consume view. This is a module extraction constraint even though Go packages build separately.
- **Literal reuse check.** A sliding window of 12 exact consecutive lines across distinct files found 454 distinct repeated windows. Union of all covered file-line locations including originals was 3,325 lines (1.24%). Within page alone, 266 windows cover 1,486 lines. Whitespace, comments and imports retained. This measures literal matches only. It neither prices semantic duplication nor establishes safe deletions.
- **Fresh replication.** The .134 to .135 diff added checklists/{fold,outline_scroll,tree_layout}.go under page, 509 + 283 + 378 = 1,170 lines. The six corresponding Tasks and Checklists files total 2,238. Tasks outline_scroll.go:214–270 and Checklists :184–240 match verbatim. The shared invariant is visible even where names differ.

## 3. Design principles and decision rules

| Principle | Consequence for Mabuchii | Why |
|---|---|---|
| Data and contracts | Trace one input through definition, state, effect and response before moving it | A shared name can conceal different failure behavior |
| Data-first design | Model a submission, a forest, a viewport and a run with independent queries | Their answers remain useful outside the first procedure |
| Consolidation audit | Compare shape, invocation, mechanics, config, glue and bypasses | Require a shared invariant, clean variation, simpler callers and a convergence target |
| Foundational thinking | Freeze access patterns and ownership before extracting code | Two actors changing one cursor, map or run would invalidate a snapshot |
| Transparency and enabling | Make definitions, provenance, defaults, guards and outcomes inspectable and editable | Owners can recombine intermediate capabilities without a developer |
| Instances as data and universal composition | One loader for built-in, user and extension definitions, unrestricted property paths and reusable subtrees | A change to one page should normally be a definition change |
| Encapsulation | Private state, method-only access, immutable data at explicit boundaries, static and behavioral checks | Cross-package movement must not create shared mutable internals |

Preserve every editable Property, including identity, timestamps, status and relations. Use typed controls and fuzzy references everywhere. All nouns and pages expose atomic, mid-level and complete actions as composable records. A nested action remains callable independently. Preserve one modal container, focus trapping, context isolation and one renderer per surface. Layout alternatives use settings within that renderer. If a proposed model seems to require an exception, document the unresolved behavior and stop that migration for owner clarification.

## 4. What becomes data, and what stays executable

**Fact · contract card.** A Record carries kind, ID, props and time (domain/record.go:33–76). NounSchema and PropertySpec describe interpretation, including history, target, options and suggestions (domain/schema.go:33–85). Store owns persistence. A page consumes Snapshot and returns ordered effects through Do. Facts and Draw promise no mutation (page/page.go:15–22,115–145). app/page_host.go:209–214 wraps a live App and reads time on demand. Treating that wrapper as a frozen cross-thread value today would be unsafe.

**One concrete behavior loop · Fact**

```mermaid
flowchart LR
  Key["O or Ctrl+E"] --> Intent["table focus · edit_cell"]
  Intent --> Data["selected record + column + property spec"]
  Data --> Bool["boolean · Patch then Status"]
  Data --> Enum["enum · Pick"]
  Enum --> Reply["apply_cell_pick"]
  Bool --> Host["host executes effects in order"]
  Host --> Store["Store.Patch"]
  Store --> Result["record or error"]
  Result --> Refresh["refresh cache · optional Finished"]
  Refresh --> Draw["next projection"]
```

Normal-mode bindings (page/data/data.go:75–76,487–490) require table focus. Empty rows or columns return no effects. An undeclared raw bool also toggles. An enum with options stores the pending ref and property and marks the current choice (572–611). app/page_host.go:371–378,472–480 handles a failure status when requested, refreshes and sends Finished only for a named action. A separate Status follows the bool Patch even on failure. Preserve event order in fixtures. The final visible message on a live terminal is unverified. Store.PatchIf performs the check with the write and retries conflicts up to 50 times. A no-op preserves updatedAt (store/patch.go:40–108). Keep this one write path.

### Ranked consolidation decisions

**Proposal · prioritize inconsistency impact times reachable peers divided by migration effort.** Relative judgments, not measured time. Each row passes only for the named invariant. Pilot first, compare outputs, replace other callers, delete superseded code in the same vertical slice.

| Rank · lens | Invariant and existing target | Variation and simpler change | Pilot and cost |
|---|---|---|---|
| 1 · mechanics, partial adoption | Two outline implementations share line visibility and ancestry | Row spans and parent projections replace sibling algorithms | Checklists then Tasks · medium |
| 2 · parallel shapes, glue | Three editors enumerate one record through AllProperties and ValueSpec | Presence, order and focus replace field builders | Edit then history and pins · medium |
| 3 · configuration | Both seed sources describe the same schema | Versioned definitions replace constructors | Queue then other nouns and settings · medium |
| 4 · invocation, glue | CLI and MCP require the same effective action set | Projection and transport remain independent | Queue discovery then dispatch · medium |
| 5 · configuration, partial adoption | Hosted pages share Page, View.Bind and key matching | Layout, slots and intent recipes replace registrations | One record surface then overlays · high |
| 6 · invocation, mechanics | Verb and pipeline steps already share StepSpec | Explicit source precedence replaces implicit fallback | Pure resolution then nested runs · high |

### A. Forest and viewport

**Fact.** 47 non-test files in 37 of 51 page directories directly import page/list. The denominator includes support packages. This is evidence of reuse, not 14 defective pages. list/list.go:13–44,58–95 handles row selection and variable heights.

| Dimension | Tasks | Checklists |
|---|---|---|
| SAME · index | page/tasks/fold.go:23–67 | page/checklists/fold.go:69–111 |
| DIFF · parentId | raw string | trimmed before lookup |
| DIFF · selected content | compact with right detail, outline_scroll.go:76–99 | blank spacer or expanded body, outline_scroll.go:70–86 |
| SAME · line motion | settle and trySubScroll :207–309 | corresponding methods :177–276 |

**Proposal.** One immutable Forest per input revision answers Parent, Children, Ancestors, DescendantCount and VisibleRows. Encode raw path versus trimmed path in the source definition. Preserve source order, missing and self-parent rejection, cycle cutting and separate completion rules. Reuse this index in folding, breadcrumbs and click targeting. Give each mounted surface its own line viewport in page/list. Settle accepts spans, focus identity, available cells, caret and sticky reservation. TopLine, VisibleRange and the consumed-motion result serve drawing, keyboard and mouse. Delete sibling settling and indexing loops. Converting a line offset to a row index prematurely loses intra-row scrolling. Keep those units explicit.

### B. Property presentation and submission history

| Dimension | Edit | Change preview | Pinned editor |
|---|---|---|---|
| SAME · field builder | app/forms.go:107–199 | app/change_sets.go:70–178 | app/page_pins.go:396–478 |
| DIFF · input | refreshed if available | clone with old overlay | refreshed plus priority |
| DIFF · default | nil uses default | explicit old nil wins | pageKind defaults to markdown |
| DIFF · focus or order | setting or binding focus | requested field | page or noun first |

**Fact.** domain/record.go:355–377 enumerates properties. domain/value_view.go:24–61 branches on setting.value, accepts comma options and falls back on metadata decoding failure. The pinned editor repeats labels, enum options and reference targets. Updating the schema alone can leave a different editor description.

**Proposal.** Extend the existing property projection with ordered schema fields, all actual properties and relation values, metadata source paths, focus expression and an add-property action. A setting's value definition maps type to valueType and choices to options using the same path resolver available to every property. Preserve fallback and distinguish absent, explicit null, empty and false. A form definition owns order, never omission.

Capture a FormSubmission with subject, field group, submitted subset, retained values, applicable definitions, conditions and revision. One instance answers Fields, Value, Origin, Choices, Changes and Completeness in any order. Show uses Value and Origin, Edit uses Fields and Choices, history uses Changes, and tables use the identical typed presenter. Queries have no permanent effects. Commit is a separate Patch. Historical definition capture is proposed. Existing preview uses current schemas, so label unavailable historical rules unknown and preserve that fallback. Cost is versioned context and explicit null semantics. Gain is a single explanation for the value in any surface.

### C. Definitions and defaults

| Dimension | File source | Go source |
|---|---|---|
| SAME · destination | store/builtin_records.go:13–52 | store/seed.go:17–34 |
| DIFF · declaration | builtin_records/trusted_folders.json:1–9 | store/seed_queue.go:17–28 |
| DIFF · maintenance | strict decoder, fresh values | constructors and constants |

**Fact.** SeedDefaults combines both. The file reader copies settings by key and appends nouns. Unknown fields cause a decode failure. ensureCounted creates only on ErrNotFound (store/seed.go:486–503). Guarded migrations such as the old star binding at :45–55 are distinct from defaults. Large constructor regions begin at :503,1880,1945,2186,2239,2274.

**Proposal.** Import queue.starts as an enum with its existing option values and by-key default, queue.pauseSec as numeric with seconds and the resolved default. Serialize the evaluated definitions once and verify normalized equality. Expand the same record loader to themes, modes, harnesses, schemas, actions, bindings and views. Preserve source order, existing edits and deliberate upgrades. Expose source, revision, diagnostic path and effective value. At startup seed missing values. On a successful edit publish the next consistent snapshot, retaining the last valid snapshot on invalid input with an inspectable error. This reload policy is proposed. Use typed editors, not hand-authored JSON. Definition validation and migration tooling become real maintenance costs.

### D. Actions and adapters

| Dimension | CLI | MCP |
|---|---|---|
| SAME · execution | cli/cli.go:104–120 via extras helper | mcp/server.go:157–158 |
| DIFF · discovery | AllActionSpecs at cli/cli.go:266 | own merge at mcp/server.go:73–93 |
| DIFF · boundary | flags, extra props, stdin, output | tool schemas and arguments |

**Fact.** catalog.list returns the base catalog (dispatch/handlers.go:133–135). dispatch/verbs.go:180–249 excludes collisions with built-ins, sorts live entries by ID and honors ui.dynamic_verbs. No store disables live projection, a setting read error defaults on, a failed verb list yields no dynamic entries. dispatch/dispatcher.go:171–205 checks NotBuilt before ref resolution and applies defaults before non-nil arguments, retaining empty strings only where specified. The literal text “switch actionID {” occurs 40 times under non-test dispatch.

**Proposal.** One generation of the catalog answers Base, Effective, Resolve, Parameters, Bindings and Help. Derive discovery from it without changing base-only requests. Keep action ID, tier, mode, argument schema, target paths, guards, reply projection and ordered steps in records (catalog/catalog.go:13–64). Only atomic implementations and genuine I/O need Go registration. Attach stable handler keys once. Preserve lookup precedence and existing errors.

**Pilot.** queue.hold repeats the default true in catalog/queue_actions.go:81–86 and dispatch/queue_actions.go:35–37. The latter also maps on/off to different messages. The grouped list at dispatch/handlers.go:62 routes nine IDs. queue/take.go:257–260 patches held. Define one required queue reference, optional bool with true default, patch mapping and two response texts. Preserve false, error and history. Migrate all nine before removing the grouped switch. queue.take additionally needs runId or BRIGHT_RUN_ID and returns Done (dispatch/queue_actions.go:21–32,53–55). Never flatten that into a generic success string. This removes synchronization points at the price of explicit result schemas.

### E. Page instances, bindings and dialogs

| Dimension | Hosted Page | Bound View |
|---|---|---|
| SAME · input | page/page.go:107–145 snapshot | view/view.go:19–28 source |
| DIFF · assembly | Go Spec.New, Keys, KeysFirst | layout, use, each, when, on |
| DIFF · failure | dialog stack precedes modal map, app/page_host.go:158–163 | missing nested view fails Bind, view/view.go:71–93 |

**Proposal.** A page record references a source query, layout subtree, bindings, focus path, traits and action recipes. For the Data example, encode normal mode, table focus, O and Ctrl+E as two existing bindings to the same edit intent. Preserve priority, count termination and context order (catalog/bindings.go:9–36, app/page_host.go:169–205). A modal uses that same subtree with overlay and focus traits. Save any subtree as a template. Let each value path, including traversed refs, feed any widget or verb. Replace the finite source list in view/node.go:9–27,62–69 with discoverable source capabilities and ordinary queries. Keep useful path diagnostics. Reuse Bound.Spots, Only, Len and Dots (view/bound.go:76–113) for selection, filtering and hints. Generalize source access before replacing the registration maps. Cost is debugging resolved definitions, so every slot must explain its source and selected action.

### F. Step selection and execution

| Dimension | Verb | Pipeline |
|---|---|---|
| SAME · normalized output | dispatch/verbs.go:109–123 StepSpec | pipeline/steps.go:51–85 StepSpec |
| DIFF · no linked rows | empty or failed load tries steps then composes | previously linked empty stays empty |
| DIFF · ordering | preserve parsed order | relation order then ID, named then inline only if never linked |

**Proposal.** Give a StepPlan an ordered list of sources, a history predicate, explicit argument expressions and independently queryable Origin, OrderedSteps and Inputs. Preserve the static composition inheritance rule for blank or record steps without variable references, child values winning (dispatch/verbs.go:322–375). Keep RunSequence, ordered invocation, warnings, last answer, cancellation and failure propagation. Declarative pipelines own retries and sequencing where supported. Durable execution owns run identity, checkpoints and cancellation. An empty plan must never resurrect deleted work. The extra provenance makes fallback auditable.

### Illustrative definition changes

**Proposal only.** These are human-readable projections of definition records, not new syntax owners must type. Every referenced expression, component, action and template remains inspectable through the same record tools.

| SAME behavior | Today | Proposed editable definition |
|---|---|---|
| Queue hold | catalog default plus branch and Patch | Input on defaults true · target selected queue · held takes on · message selected by on |
| Tree ancestry | Two parent loops | Tasks parent path parentId · Checklists parent expression trim(parentId) · one forest |
| Pinned page | Go priority array | First fields pinned, title, summary, pageKind, body, taskId, projectId, unread · append remaining properties |
| Table edit | Two page.Key literals | Mode normal · guard focus==table · keys O and Ctrl+E · same edit intent with count termination |
| Pipeline steps | Fallback in stepRecordsOf | Linked steps by order and ID · stop on prior link history · named source · inline steps |

**Pilot accounting.** For each peer, record the original files and line spans, remaining product code, new shared engine and adapters, definition count and bytes, moved tests and parity evidence. A deleted 100-line branch replaced with 60 new engine lines and 20 adapter lines would save 20 Go lines, even if the engine lives outside Mabuchii. This example illustrates accounting only.

## 5. Cohesive subsystems inside Mabuchii

**Proposal · assign one writer before moving any package.** Public signatures below describe the intended seam. Existing exported record shapes are inputs at serialization boundaries. Callers receive private immutable values or independent snapshots. No shared writable maps or callbacks that hold a store lock while invoking a page.

| DIFF · current concentration | Future owner | Input, answer and permitted mutation |
|---|---|---|
| store/seed.go:17, catalog/catalog.go:96, app/page_host.go:85 | Definitions | Load ordered sources into a revision. Resolve a noun, template, theme, mode or action with provenance. Publish revisions atomically |
| domain/record.go:33, store/store.go:195,413,598,701 | Workspace graph | Own records, links, history and epochs. Query and Related return snapshots. Create, PatchIf and Relate alone in their respective write paths |
| app/cache_refresh.go:18–48 | Projection | Index by ref, parent and reverse edges. Cache by epoch, selector, search, project, theme and text revision. Invalidate affected projections while preserving order |
| page/page.go:15, view/view.go:72 | Interaction | Each mount owns its selection, folds, scroll, edit buffer and pending answer. Do changes state. Facts, layout and drawing consume the same frame |
| app/page_host.go:371, dispatch/dispatcher.go:171 | Invocation | Resolve intent against the selected definition revision. Execute effects once in order. Return typed answer, error, warning, UI effect and history correlation |
| pipeline/runner.go:11–39, queue/keeper.go:48 | Work execution | Keeper owns admission, runner owns durable run and step state. Schedules and signals request starts. UI receives acknowledgments and later events |
| mux/backend.go:8–25, daemon/start_run.go:24–38 | Sessions | Daemon owns PTYs and process lifetime. Each client owns its wait and screen buffers. Input and resize are commands. Frame reads return independent data |
| gittrack/tracker.go:48, signals/hook_parse.go:124, transcript/reader.go:34 | Evidence ingestion | Adapters translate repository, hook and transcript observations into attributed events. Graph writer commits them. A reader cursor belongs to one stream |
| cmd/bright, app/app.go:100–115, setup/setup.go:120–138 | Product assembly | Supply providers, product definitions, paths, launch and compatibility policy. No duplicated renderer or business branch in this root |

**Boundary example.** A user can inspect a queue, choose a queue through a reference picker, inspect held, invoke the hold action, or compose it into a larger workflow. The catalog supplies arguments and the projected answer. Graph Patch returns a record or error. Only a later admission decision can start work. A client disconnect is not a run cancellation. daemon/start_run.go:24–38 reuses RunID across reconnects. pipeline/start.go:83–98 detaches NoWait from caller cancellation. Keep each side effect owned once, including on retry.

**Do not merge · failed consolidation gates**

| Peers | Failed gate | Keep distinct |
|---|---|---|
| Row cursor vs virtual line | Different coordinate invariant | page/list/list.go:70–95 and page/tasks/outline_scroll.go:207. Share span math, preserve row and line answers |
| Historical preview vs live commit | Different write semantics | app/change_sets.go:70–75 and store/patch.go:40–64. Share the projected value, never a mutating read |
| CLI stdin vs MCP tool conversion | Transport inputs differ | cli/cli.go:109–120 and mcp/server.go:73–93. An adapter with transport flags adds complexity |
| In-process sequence vs durable run | Lifetime and retries differ | dispatch/verbs.go:341–375 and pipeline/runner.go:19–39. Share planning only where semantics agree |
| Terminal parser vs PTY owner | Different state and failure boundaries | vt/terminal.go:127–176 and mux/backend.go:8–25. Bytes and cells can travel without a process |
| Gallery artwork vs general UI | No common rule for visual identity | proto/component.go:39–68. Share inputs, surfaces and component lifecycle. Preserve every design |

## 6. External composition plan

**Proposal · modules first, separate repositories after consumer proof.** Names are working names, not claims about existing o-family packages. Compare each candidate with existing family APIs before creating a new module. The numeric columns allocate the original pools in §1. No pre-existing dependency source is counted. Each row is one budget even when it contains multiple packages.

| Source pool · Go now | Proposed distribution · external Go | Mabuchii Go | Public contract and use | Benefit / cost |
|---|---|---|---|---|
| Documents 10,539 | docserve 8,298 + transcript 1,241 | 1,000 | NewHandler(Config), ServeHTTP, Close. Separately Open(tool,path), Read, Session | Reuse document hosting and agent readers. Maintain path isolation and format fixtures |
| Canvas 7,001 | surface 6,501 | 500 | Parse(layout), Bind(record,source,facts), Bound.Spots, Draw, edit buffer | One renderer across tools. Width and focus semantics become API |
| Gallery 33,357 | gallery pack 33,000 | 357 | Sets with fresh Component instances, Hints, Handle, Tick, Draw | Independent examples available to consumers. Content still ships and costs maintenance |
| Records 32,366 | graph 20,000 | 6,500 | Ref, Schema, PropertySet, Query, Snapshot, PatchIf, Related, Subscribe. SQLite behind a driver | Shared record and history semantics. Backward storage compatibility is expensive |
| Actions 30,315 | actions 13,000 | 7,200 | Catalog revision, Resolve, Binding match, Invoke(ctx,request) returning Result and error | Consistent discovery. Adapter errors and defaults need conformance fixtures |
| Sessions 12,294 | terminal and sessions 9,294 | 3,000 | Terminal.Write, Resize, Snapshot. Backend.Spawn, SendLine, SnapshotCells, Detach. Separate telemetry sampler | Reusable console. OS behavior and reconnects require native checks |
| Git 9,565 | worktrees 8,065 | 1,500 | Observe(repo), Reconcile(snapshot), ClaimFor, diff and event sink. Inject Git and hosting clients | Portable repository tools. Lock and provider semantics need integration tests |
| Automation 18,397 | runs and events 14,897 | 3,500 | StepPlan, RunSequence, Starter.Start, Advance, Cancel, queue admission and event source | Durable orchestration. Versioned journal and replay obligations |
| Pages 74,859 | interaction 35,000 | 13,500 | Forest, line viewport, FormSubmission, typed picker, reusable region and overlay host, Mount and Do | Reusable TUI behavior. Domain-specific workflows must stay in data or in Mabuchii |
| Shell 38,802 | host adapters 11,000 | 14,000 | Event loop, scoped input, response delivery, CLI and MCP projections, HTTP mounting | Less host glue. Dependency on public adapter contracts |
| Checks 1,069 | none | 1,069 | Retain Mabuchii policies and contract fixtures | Keeps product acceptance local |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 3 · External Composition vs. Mabuchii Core](#chart-3-external-composition-vs-bright-core) — *External Modules vs. Mabuchii Core*
<!-- loc-chart:end -->


**Evidence for the seams.** mdweb/server.go:126,181,190 and vt/terminal.go:127,154,176 already have narrow entry points. proto/component.go:39–68 specifies unconsumed Esc, host-owned Ctrl+G, false Tick implying unchanged drawing and inactive focus restrictions. gitwork/merge_folder.go:30 and gittrack/reconcile.go:35 expose claim and reconciliation, but the latter accepts a concrete store. pipeline/engine.go:96 also takes a store and backend. These need caller-owned interfaces before relocation. The gallery is a reusable content distribution, not 33,000 lines of generic engine savings.

**Dependency direction · proposal.** Arrows mean imports. Lower modules accept narrow ports implemented at assembly. Keep leaf cell and key types independent of catalog and graph. Split the current page.Graph reference out of the rendering dependency before packaging view.

```mermaid
flowchart TD
  Mabuchii --> Host
  Mabuchii --> Gallery
  Mabuchii --> Runs
  Mabuchii --> Worktrees
  Mabuchii --> Sessions
  Mabuchii --> Docserve
  Mabuchii --> Transcript
  Host --> Interaction
  Host --> Actions
  Interaction --> Surface
  Interaction --> Graph
  Gallery --> Surface
  Surface --> Cells
  Sessions --> Cells
  Runs --> Actions
  Actions --> Values
  Graph --> Values
  Worktrees --> Values
```

Values and Cells are subpackages within the graph and terminal budgets. Surface consumes a source interface without importing the page host. Runs call injected commands. Worktrees emit observations without importing Mabuchii's store. Host callbacks return snapshots or explicit requests. No library imports Mabuchii or chooses a product noun. Designate one owner per public contract, pin module versions and test the current and preceding supported consumer with workspace overrides off. Additive compatibility first, explicit migration for a breaking schema, previous module pins for rollback. A second consumer is evidence for splitting release ownership, never a prerequisite to expose a useful query.

## 7. Migration and verification

**Proposal · order of completion.** These checkpoints charge each pool once, when fully migrated. Early pilots do not earn a second credit. The totals are conditional budgets, not forecasts. Move small slices in separate reversible commits. Keep production on one implementation, with old behavior captured as test data.

| Phase | Mabuchii Go after | What it unlocks | Exit evidence and rollback |
|---|---:|---|---|
| 0 · baseline | 268,564 | Prove reachability, remove only demonstrated dead code, freeze contracts and fixtures | No dead-code credit assumed. Capture commands, definitions, DB samples, screen cells, effects, timing and allocations. Revert fixture-only changes independently |
| 1 · documents | 259,025 | Independent module build and versioning | Compare reads, writes, malformed files, jailed paths, handler cleanup and transcript boundaries. Revert import and pin |
| 2 · canvas | 252,524 | Extract cell interfaces and value projection | Compare Unicode cell widths, wrap, palette, star gutter, aligned columns, missing nested views, selection and hit regions. Revert one surface |
| 3 · gallery | 219,524 | First external consumer of surface | Same built-in sets, order, fresh instances, hints, animation and keyboard escape behavior. Restore former bundle pin |
| 4 · records | 193,658 | One definition and Property pipeline | Pilot queue defaults then Edit, historical preview and pins. Compare fresh, edited and upgraded databases, repeat seeding, identity changes, links, no-op and conflicts. Keep old-readable format and backup |
| 5 · actions | 170,543 | One catalog and route per capability | Compare base and live discovery, disabled dynamic verbs, collisions, empty args, queue.hold false and failure output. Revert registry slice and definition revision together |
| 6 · sessions | 161,249 | Detach process lifetime from UI | Local and remote input, partial writes, resize, scrollback, detach and reconnect, race checks. Restore compatible client pin without killing panes |
| 7 · Git | 153,184 | Isolate external effects | Temporary repos with dirty trees, rename, conflicting claims, provider failure. Compare emitted events. Revert adapter, preserve claims |
| 8 · automation | 138,287 | One step model and durable runner | Linked-empty and never-linked, retries with same ID, cancellation, queue hold, restart and no duplicate writes. Drain at a compatible checkpoint before reverting runner |
| 9 · pages | 76,928 | Convert proven mechanics to definitions | Pilot outline early, finish Checklists then Tasks, table, Show and overlays. Compare key by key, tiny and wide screens, mouse, sticky rows, inline edits and focus return. Revert individual definition and mount together |
| 10 · shell | 52,126 | Only product assembly and adapters remain | Compare end-to-end workflows, history, setup, CLI/MCP/TUI results and version skew. Restore previous compatible release and definition set |

<!-- loc-chart:start -->
> **Graphs (2 views):** [Chart 4 · Migration Phase Burndown (Phases 0–10)](#chart-4-migration-phase-burndown-phases-0-10) — *Migration Waterfall (Per-Phase Cuts) · Step-Down Burndown Curve*
<!-- loc-chart:end -->


**First slice before large moves.** Capture the two outlines on identical empty, tall, cyclic, missing-parent and whitespace-parent inputs. Record focus ID, first line, visible range, consumed key, caret and rendered cells. Extract the existing settling rule internally. Migrate Checklists and then Tasks including mouse and modal uses. Delete both redundant bodies as each caller switches. Measure lines deleted minus new engine, glue and definitions separately. Functionality change expected at every slice is zero. A mismatch blocks that slice, including an apparently beneficial bug fix.

**Feasibility checkpoint.** In parallel planning, measure one schema conversion, one page family and one action family. Inventory remaining peers by behavior and count eligible repetitions. Extrapolate only over verified matching contracts, subtract shared engine and adapter growth once, and replace the four net-cut assumptions in §1. A miss of 7,874 or more reaches or exceeds 60k unless another verified cut offsets it. If a module has no sound independent boundary, retain it and report the higher count. Never hide drift by changing the denominator.

**Acceptance standard.** Keep all 102,865 test lines accounted for by destination and behavior. Contract suites travel with modules and product-level scenarios stay in Mabuchii. Test count is not a behavior measure. Retain explicit coverage for every key, mode, guard, hint, error, undo, graph edge, action tier, config precedence and observable response. Include normal and insert mode, task inline editing, all property types, modal context isolation and no raw IDs or JSON entry. Preserve real failure semantics separately from successful outputs.

Use the existing TestStrictEncapsulationBoundaries, TestSurfaceParity and TestNoBindingClashes (archtest/architecture_test.go:21,60,127). Extend AST and definition checks to guard private state, non-increasing access debt, data-only instances and no bypasses. Pair them with behavioral fixtures and the isolated Tasks frame budget (app/dots_views_test.go:20). During implementation use focused checks, serial heavy verification for changed packages at completion, race coverage for concurrent ownership, and Mabuchii's single full release gate. No suites were run for this read-only audit.

## 8. Before and after

| Dimension | Today · fact | Proposed outcome and tradeoff |
|---|---|---|
| DIFF · Mabuchii Go | 268,564 | 52,126 conditional |
| DIFF · family Go in scope | 268,564 in Mabuchii | 212,422 across Mabuchii and extracted modules |
| SAME · product | Gallery, records, keys, actions, tools, persistent runs | Same shipped features, effects, ordering and failure behavior required |
| DIFF · architecture | Shared primitives plus repeated page and host policy | Definitions plus private engines. More schema evolution work |
| DIFF · developer velocity | A peer can copy an entire outline | Existing capability becomes a definition edit. New mechanics require API coordination |
| DIFF · test surface | 102,865 test lines in one tree | Shared conformance plus product scenarios and version combinations |
| DIFF · delivery | Single Go module in go.mod:1–10 | Pinned modules and compatible rollbacks. More release coordination |
| SAME · accountability | Mabuchii owns user outcomes | Mabuchii retains end-to-end acceptance regardless of module ownership |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 5 · Before vs. After Footprint](#chart-5-before-vs-after-footprint) — *Mabuchii Repo vs. Family Footprint*
<!-- loc-chart:end -->


**Decision.** Fund the outline, property and queue pilots first. Start the lowest-coupling library proof with document hosting. Defer a commitment to 52,126 until the four reduction pools have measured conversion rates. Zero loss is a release criterion, not an observed result of this design review.

## Appendix A · exact package-directory ledger

97 tracked Go directories. Parent rows count direct files only. G and T are physical non-test and test LOC. Files G and T are corresponding counts. All paths except cmd/bright are beneath internal/. Pool names map directly to §1. Inventory comes from tracked paths and per-file newline counts at the named commit.

| Directory | Pool | G | T | Files G | Files T |
| --- | --- | --- | --- | --- | --- |
| agenthook | Shell | 118 | 64 | 1 | 1 |
| app | Shell | 31935 | 26382 | 112 | 118 |
| archtest | Checks | 737 | 2012 | 4 | 9 |
| buildinfo | Shell | 672 | 134 | 5 | 3 |
| catalog | Actions | 4560 | 25 | 38 | 1 |
| checker | Checks | 302 | 122 | 2 | 1 |
| cli | Shell | 1160 | 940 | 3 | 6 |
| cmd/bright | Shell | 1379 | 608 | 6 | 3 |
| coordination | Automation | 1327 | 480 | 6 | 3 |
| daemon | Sessions | 3820 | 2218 | 18 | 18 |
| dispatch | Actions | 24050 | 13413 | 76 | 69 |
| domain | Records | 18175 | 3783 | 85 | 37 |
| ghcli | Git | 180 | 108 | 1 | 1 |
| gittrack | Git | 5528 | 1188 | 23 | 7 |
| gitwork | Git | 2700 | 682 | 11 | 3 |
| keymap | Actions | 1705 | 693 | 6 | 6 |
| mcp | Shell | 274 | 232 | 1 | 1 |
| mdweb | Documents | 8298 | 3679 | 23 | 12 |
| mux | Sessions | 3570 | 1715 | 19 | 18 |
| page | Pages | 1315 | 0 | 15 | 0 |
| page/activity | Pages | 1267 | 736 | 3 | 2 |
| page/agents | Pages | 3229 | 2143 | 8 | 9 |
| page/asks | Pages | 1489 | 216 | 5 | 1 |
| page/branches | Pages | 2956 | 293 | 9 | 1 |
| page/bypane | Pages | 2216 | 564 | 8 | 3 |
| page/checklists | Pages | 3374 | 834 | 7 | 1 |
| page/checkouts | Pages | 2320 | 210 | 8 | 1 |
| page/commitlist | Pages | 82 | 0 | 1 | 0 |
| page/composer | Pages | 853 | 306 | 3 | 1 |
| page/config | Pages | 563 | 314 | 3 | 2 |
| page/confirm | Pages | 393 | 84 | 1 | 1 |
| page/coordination | Pages | 556 | 145 | 2 | 1 |
| page/custom | Pages | 518 | 118 | 2 | 1 |
| page/data | Pages | 2106 | 1231 | 5 | 4 |
| page/diff | Pages | 281 | 143 | 2 | 1 |
| page/feed | Pages | 3301 | 1503 | 7 | 6 |
| page/filelist | Pages | 617 | 0 | 4 | 0 |
| page/files | Pages | 2803 | 919 | 6 | 3 |
| page/focus | Pages | 1229 | 531 | 4 | 2 |
| page/form | Pages | 1865 | 556 | 3 | 1 |
| page/helpers | Pages | 992 | 216 | 4 | 1 |
| page/input | Pages | 324 | 308 | 2 | 1 |
| page/keybind | Pages | 143 | 0 | 1 | 0 |
| page/list | Pages | 288 | 506 | 2 | 1 |
| page/messages | Pages | 476 | 0 | 2 | 0 |
| page/noise | Pages | 349 | 0 | 1 | 0 |
| page/nouns | Pages | 2183 | 322 | 4 | 1 |
| page/picker | Pages | 709 | 257 | 3 | 1 |
| page/pipelines | Pages | 1442 | 670 | 4 | 2 |
| page/prompts | Pages | 1583 | 625 | 3 | 1 |
| page/prs | Pages | 695 | 0 | 3 | 0 |
| page/pull | Pages | 604 | 0 | 2 | 0 |
| page/questions | Pages | 1845 | 917 | 7 | 3 |
| page/queues | Pages | 2870 | 428 | 10 | 1 |
| page/readlog | Pages | 255 | 0 | 1 | 0 |
| page/replay | Pages | 2270 | 751 | 5 | 1 |
| page/reply | Pages | 229 | 178 | 1 | 1 |
| page/result | Pages | 1708 | 0 | 9 | 0 |
| page/runs | Pages | 3726 | 330 | 15 | 2 |
| page/sandbox | Pages | 810 | 317 | 2 | 1 |
| page/schedules | Pages | 256 | 137 | 1 | 1 |
| page/searchbox | Pages | 170 | 42 | 2 | 1 |
| page/show | Pages | 912 | 753 | 5 | 3 |
| page/system | Pages | 634 | 39 | 2 | 1 |
| page/talk | Pages | 889 | 42 | 5 | 1 |
| page/tasks | Pages | 11564 | 6518 | 31 | 22 |
| page/today | Pages | 632 | 222 | 2 | 1 |
| page/topics | Pages | 922 | 0 | 3 | 0 |
| page/value | Pages | 151 | 0 | 1 | 0 |
| page/whatsnew | Pages | 1895 | 146 | 7 | 1 |
| pipeline | Automation | 10903 | 6128 | 41 | 26 |
| proto | Gallery | 136 | 0 | 1 | 0 |
| proto/astra | Gallery | 1952 | 143 | 7 | 3 |
| proto/fable | Gallery | 7705 | 490 | 27 | 3 |
| proto/gallery | Gallery | 17 | 0 | 1 | 0 |
| proto/neon | Gallery | 11102 | 109 | 32 | 2 |
| proto/opus | Gallery | 11985 | 151 | 40 | 2 |
| proto/prototest | Gallery | 460 | 145 | 2 | 1 |
| queue | Automation | 1461 | 741 | 6 | 3 |
| render | Canvas | 2204 | 469 | 10 | 6 |
| scheduler | Automation | 271 | 74 | 1 | 1 |
| setup | Shell | 2630 | 920 | 9 | 3 |
| shelltest | Checks | 30 | 0 | 1 | 0 |
| signals | Automation | 4435 | 2000 | 12 | 7 |
| store | Records | 14191 | 4781 | 78 | 41 |
| sysmon | Sessions | 2221 | 540 | 9 | 1 |
| sysstats | Sessions | 847 | 195 | 4 | 1 |
| textedit | Canvas | 690 | 661 | 2 | 3 |
| topics | Documents | 417 | 88 | 1 | 1 |
| transcript | Documents | 1264 | 223 | 6 | 2 |
| transcript/faketalk | Documents | 72 | 0 | 1 | 0 |
| turntext | Documents | 488 | 142 | 2 | 1 |
| view | Canvas | 4107 | 541 | 16 | 2 |
| vt | Sessions | 1836 | 503 | 6 | 7 |
| watch | Git | 358 | 216 | 1 | 1 |
| watch/github | Git | 799 | 248 | 3 | 2 |
| web | Shell | 634 | 309 | 1 | 2 |
| Total | All | 268564 | 102865 | 1006 | 527 |

<!-- loc-chart:start -->
> **Graphs (3 views):** [Chart 6 · Appendix A Top 20 Package Directories](#chart-6-appendix-a-top-20-package-directories) — *Top 20 by Production Go LOC · Top 20 by Test LOC · Top 20 by File Count (Prod + Test)*
<!-- loc-chart:end -->


## Appendix B · evidence limits

Independent static review with three research tracks, verified against the same checkout. The directory census is exhaustive. Contract traces sample high-impact peers. Literal matches include non-executable lines. No claim of full call-graph coverage, runtime parity, historical definition recovery, release speedup or proven reuse in another repository. Live extensions, owner databases and external consumers were outside the source audit. No repository edits, builds, installs or releases.

<!-- loc-charts-appendix:start -->
---

## Appendix B · Charts & Visual Analysis

All charts below are generated directly from the exact figures in the tables above (with exact `git` commit timestamps for wall-clock growth curves). Every multi-view section shows the primary chart inline plus switchable alternate views.

- [Chart 1 · LOC Allocation by Pool](#chart-1-loc-allocation-by-pool) (3 views)
- [Chart 2 · Mabuchii Growth Over Time](#chart-2-bright-growth-over-time) (5 views)
- [Chart 3 · External Composition vs. Mabuchii Core](#chart-3-external-composition-vs-bright-core) (1 view)
- [Chart 4 · Migration Phase Burndown (Phases 0–10)](#chart-4-migration-phase-burndown-phases-0-10) (2 views)
- [Chart 5 · Before vs. After Footprint](#chart-5-before-vs-after-footprint) (1 view)
- [Chart 6 · Appendix A Top 20 Package Directories](#chart-6-appendix-a-top-20-package-directories) (3 views)

### Chart 1 · LOC Allocation by Pool

*Source table:* [1. Executive verdict and budget](#1-executive-verdict-and-budget)

![Astra 6.3 LOC Allocation by Pool](charts/astra/t1-budget-stacked.svg)

<details><summary>Switch graph view: Production Go vs. Tests by Pool</summary>

![Astra 6.3 Production vs Tests](charts/astra/t1-prod-vs-tests.svg)

</details>

<details><summary>Switch graph view: Remaining Mabuchii Target LOC by Pool</summary>

![Astra 6.3 Mabuchii Target by Pool](charts/astra/t1-bright-target.svg)

</details>

### Chart 2 · Mabuchii Growth Over Time

*Source table:* [2. Why Mabuchii grew](#2-why-bright-grew)

![Astra 6.3 Wall-Clock Growth](charts/astra/t2-growth-wallclock.svg)

<details><summary>Switch graph view: Growth Velocity (LOC Added per Hour)</summary>

![Astra 6.3 Growth Velocity](charts/astra/t2-growth-velocity.svg)

</details>

<details><summary>Switch graph view: Semi-Log Scale (Exponentiality Check)</summary>

![Astra 6.3 Semi-Log Growth](charts/astra/t2-growth-semilog.svg)

</details>

<details><summary>Switch graph view: Evenly-Spaced Release Tags (v0.3.0 → v0.3.135)</summary>

![Astra 6.3 Growth by Version Step](charts/astra/t2-growth-total.svg)

</details>

<details><summary>Switch graph view: Subsystem Breakdown (page, proto, app, dispatch, ...)</summary>

![Astra 6.3 Subsystem Growth](charts/astra/t2-growth-subsystems.svg)

</details>

### Chart 3 · External Composition vs. Mabuchii Core

*Source table:* [6. External composition plan](#6-external-composition-plan)

![Astra 6.3 External vs Mabuchii Ownership](charts/astra/t14-external-vs-bright.svg)

### Chart 4 · Migration Phase Burndown (Phases 0–10)

*Source table:* [7. Migration and verification](#7-migration-and-verification)

![Astra 6.3 Migration Waterfall](charts/astra/t15-migration-waterfall.svg)

<details><summary>Switch graph view: Step-Down Burndown Curve</summary>

![Astra 6.3 Migration Burndown](charts/astra/t15-migration-burndown.svg)

</details>

### Chart 5 · Before vs. After Footprint

*Source table:* [8. Before and after](#8-before-and-after)

![Astra 6.3 Before vs After](charts/astra/t16-before-after.svg)

### Chart 6 · Appendix A Top 20 Package Directories

*Source table:* [Appendix A · exact package-directory ledger](#appendix-a-exact-package-directory-ledger)

![Astra 6.3 Top 20 by Production LOC](charts/astra/t17-top20-prod.svg)

<details><summary>Switch graph view: Top 20 by Test LOC</summary>

![Astra 6.3 Top 20 by Test LOC](charts/astra/t17-top20-tests.svg)

</details>

<details><summary>Switch graph view: Top 20 by File Count (Prod + Test)</summary>

![Astra 6.3 Top 20 by Files](charts/astra/t17-top20-files.svg)

</details>

<!-- loc-charts-appendix:end -->

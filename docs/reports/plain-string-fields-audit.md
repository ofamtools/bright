# Plain Text Fields of All Nouns

What each property of each noun of Bright holds, what was plain text without a reason, and what should come next. Counted from the nouns of a new, empty database.

## In short

- **65 nouns** with **974 properties**.
- **36 properties** were short text and now say what they hold: a date, a command, a search.
- **23 long texts** are Markdown now, with files and records as pills.
- **275 are still short text.** For 140 that is right or depends on the record. The other 135 could say more.
- **The next types that are worth it:** `model`, `branch`, `commit`, `action`, `glyph`.

## The types, and how often each is used

Each type is a record of the noun **Form Fields**. The type of a property is the ID of such a record, so a new one is a new record and no code.

| Type | Name | Before | Now | What it holds |
|---|---|--:|--:|---|
| `string` | Short Text | 308 | 275 | A name or a few words. It can have several lines, but it is meant to be short |
| `ref` | Record | 167 | 169 | Another record. The property says of which noun |
| `bool` | On or Off | 100 | 101 | A switch |
| `enum` | One Choice | 81 | 82 | One of the options of the property |
| `int` | Number | 70 | 70 | A whole number. A property can name its unit and its limits |
| `text` | Long Text | 88 | 66 | Text of any length, exactly as it was written |
| `datetime` | Date and Time | 36 | 62 | A moment |
| `json` | List or Group | 55 | 57 | Several values, or values with names. Each entry has its own form |
| `markdown` | Markdown | 0 | 23 | Text of any length that is shown with its headings, lists and links, and with files and records as pills |
| `dir` | Folder | 19 | 19 | A folder on the disk. The file picker offers folders |
| `color` | Color | 13 | 13 | A color, shown as a sample |
| `file` | File | 12 | 12 | A file on the disk. The file picker offers files |
| `tags` | Tags | 7 | 7 | Any number of tags |
| `url` | Link | 6 | 6 | An address on the web |
| `command` | Command | 0 | 5 | A line for the shell |
| `date` | Date | 0 | 4 | A day without a time |
| `path` | File or Folder | 2 | 2 | A place on the disk, file or folder. The file picker offers both |
| `query` | Search | 0 | 1 | A filter, written as in a search field |
| `multi_enum` | Several Choices | 0 | 0 | Any number of the options of the property |

`Before` has 64 nouns. `Now` has one more: Form Fields itself.

## Which nouns the references point to

| Noun | Properties |
|---|--:|
| task | 29 |
| pane | 25 |
| project | 20 |
| run | 17 |
| worktree | 10 |
| repo | 9 |
| lane | 9 |
| harness | 8 |
| release | 4 |
| noun | 4 |
| pipeline | 4 |
| queue_entry | 3 |
| turn | 3 |
| queue | 3 |
| step | 2 |
| message | 2 |
| decision | 2 |
| view | 2 |
| profile | 2 |
| answer | 1 |
| setting | 1 |
| checklist | 1 |
| checklist_item | 1 |
| extension | 1 |
| dir | 1 |
| form_field | 1 |
| theme | 1 |
| prompt | 1 |
| document | 1 |
| topic | 1 |

## Changed in this version

| Noun | Property | Before | Now |
|---|---|---|---|
| change | releasedAt | string | **date** |
| checklist | description | text | **markdown** |
| checklist_item | body | text | **markdown** |
| cli_action | command | string | **command** |
| command | command | string | **command** |
| context | body | text | **markdown** |
| decision | details | text | **markdown** |
| decision | answer | text | **markdown** |
| decision | notes | text | **markdown** |
| dir | modifiedAt | string | **datetime** |
| document | body | text | **markdown** |
| file | modifiedAt | string | **datetime** |
| lane | summary | text | **markdown** |
| link | summary | text | **markdown** |
| page | body | text | **markdown** |
| page | newsAt | string | **datetime** |
| page | seenAt | string | **datetime** |
| page | tabClosedAt | string | **datetime** |
| pane | command | string | **command** |
| pane | sweptDate | string | **date** |
| pane | lastHookAt | string | **datetime** |
| pr | createdOn | string | **datetime** |
| pr | askedAt | string | **datetime** |
| pr | pushedAt | string | **datetime** |
| pr | myReviewAt | string | **datetime** |
| pr | changedAt | string | **datetime** |
| pr | seenAt | string | **datetime** |
| pr | snoozedUntil | string | **datetime** |
| project | description | text | **markdown** |
| prompt | body | text | **markdown** |
| question | details | text | **markdown** |
| question | answer | text | **markdown** |
| queue | startNowAt | string | **datetime** |
| queue_entry | stateSince | string | **datetime** |
| queue_entry | tellAgainAt | string | **datetime** |
| queue_entry | handedInAt | string | **datetime** |
| queue_entry | askedAt | string | **datetime** |
| queue_entry | readyAt | string | **datetime** |
| queue_entry | sendingAt | string | **datetime** |
| repo | trackedAt | string | **datetime** |
| run | summary | text | **markdown** |
| scope | filterQuery | string | **query** |
| service | command | string | **command** |
| step | command | string | **command** |
| summary_report | outline | text | **markdown** |
| summary_report | body | text | **markdown** |
| summary_report | summary | text | **markdown** |
| task | body | text | **markdown** |
| task | notes | text | **markdown** |
| task | todayDate | string | **date** |
| topic | description | text | **markdown** |
| turn | response | text | **markdown** |
| turn | summary | text | **markdown** |
| turn | sweptDate | string | **date** |
| turn | wholeAt | string | **datetime** |
| turn | stoppedAt | string | **datetime** |
| turn | hookAt | string | **datetime** |
| worktree | deleteAfter | string | **datetime** |
| worktree | mergedAt | string | **datetime** |

An older database gets the same types once. Only properties that are still plain text change, so a type that you chose stays. No saved value is changed.

## Still short text

| Sort | Properties | Better type |
|---|--:|---|
| A name or a few words. Short text is right | 93 | keep |
| A model of an AI program. A list per program | 7 | model |
| One of a fixed set of words, but the set is not in the noun | 35 | enum with its options |
| The ID of another record, kept as text | 31 | ref |
| A git commit or a checksum | 16 | commit |
| A git branch | 12 | branch |
| One sign for the screen | 5 | glyph |
| The name of a color of the theme | 2 | color_name |
| An action of the catalog | 9 | action |
| A key or a condition for a key | 6 | key and when |
| Several things in one text, with commas | 5 | list of ref |
| Arguments for a program | 7 | command, once it is checked |
| Free words of a program, or a value whose sort depends on the record | 47 | keep |

### A name or a few words. Short text is right

- **title**: answer, attachment, change, check_in, checklist, checklist_item, cli_action, clipboard, code_file, command, context, data_version, decision, dir, document, extension, file, form_field, harness, image, integration, lane, link, message, mode, noun, page, pane, pipeline, pomodoro, pr, profile, project, prompt, provider_usage, question, queue, queue_entry, release, release_part, repo, rule, run, schedule, scope, seed, service, setting, slack_message, snippet, summary_report, system_source, task, theme, topic, trusted_folder, turn, verb, video, view, worktree
- **filename**: attachment
- **label**: binding
- **note**: check_in, message
- **groupTitle**: decision, question
- **batchTitle**: decision, question
- **basename**: dir, file
- **name**: extension, filter_mode, step, tag
- **ext**: file
- **brand**: harness, profile
- **topic**: link
- **plural**: noun
- **slug**: page
- **summary**: page, release
- **repo**: pr
- **account**: pr
- **author**: pr, slack_message
- **group**: prompt
- **accountLabel**: provider_usage
- **taskTitle**: run
- **channel**: slack_message
- **headline**: summary_report
- **shortLabel**: verb

### A model of an AI program. A list per program

- **model**: harness, pane, profile, prompt, step, summary_report
- **helperModel**: harness

### One of a fixed set of words, but the set is not in the noun

- **mimeType**: attachment, clipboard, image
- **state**: checklist_item
- **source**: clipboard, decision, pane, provider_usage, turn
- **language**: code_file, snippet
- **format**: code_file, document, image
- **captureSource**: code_file, document, link, pane, pr, question, service, snippet, turn
- **wants**: decision
- **effort**: harness
- **reviewDecision**: pr
- **myReview**: pr
- **mergeable**: pr
- **plan**: provider_usage
- **lastStatus**: schedule
- **category**: setting
- **todayHealth**: task
- **hookEvent**: turn
- **resolution**: video
- **shape**: view

### The ID of another record, kept as text

- **mode**: binding, dir, file, harness, verb
- **sourceRef**: context
- **sourceProp**: context
- **groupId**: decision, question
- **batchId**: decision, message, question
- **placeId**: decision
- **targetKind**: filter_mode, mode, rule, summary_report
- **labelProp**: noun
- **parentProp**: noun
- **opensOn**: noun
- **property**: rule
- **currentStep**: run
- **defaultPage**: scope
- **loopBackTo**: step
- **sourceId**: summary_report
- **targetId**: summary_report
- **targetRef**: summary_report
- **harness**: summary_report, turn
- **sessionId**: turn
- **noun**: verb

### A git commit or a checksum

- **commit**: answer, change, queue_entry, release, release_part
- **sha256**: attachment, clipboard, image
- **headCommit**: pr, worktree
- **readyCommit**: queue_entry
- **failsOnCommit**: queue_entry
- **tag**: release
- **checksum**: release
- **copySum**: release
- **baseCommit**: worktree

### A git branch

- **branch**: answer, lane, pr, queue_entry, release_part, run, worktree
- **base**: pr, release
- **defaultBranch**: repo
- **baseBranch**: worktree
- **mergedInto**: worktree

### One sign for the screen

- **icon**: noun, profile, project, scope, topic

### The name of a color of the theme

- **badge**: filter_mode
- **color**: noun

### An action of the catalog

- **action**: binding, rule, schedule, step
- **actionId**: cli_action, verb
- **extensionAction**: cli_action
- **onCompleteAction**: pomodoro
- **defaultAction**: tag

### A key or a condition for a key

- **key**: binding
- **when**: binding, mode, verb
- **minorMode**: noun
- **defaultKey**: verb

### Several things in one text, with commas

- **modelNames**: harness
- **reviewers**: pr
- **commenters**: pr
- **worksOn**: tag
- **otherNames**: topic

### Arguments for a program

- **binary**: extension, harness
- **interactiveArgs**: harness
- **batchArgs**: harness
- **modelArgs**: harness
- **answerArgs**: harness
- **extraArgs**: profile

### Free words of a program, or a value whose sort depends on the record

- **answer**: answer
- **files**: answer
- **version**: change, data_version, extension, release, seed
- **open**: change
- **feature**: change, lane
- **token**: check_in
- **location**: code_file
- **recommended**: decision, question
- **default**: decision, question
- **size**: file
- **unit**: form_field
- **example**: form_field
- **envVar**: integration
- **channelOrScope**: integration
- **wave**: lane
- **waitingFor**: lane
- **from**: message
- **reviewAsked**: pr
- **reviewTeam**: pr
- **costUsd**: provider_usage
- **offeredAt**: queue_entry
- **failsOn**: queue_entry
- **remote**: repo
- **releaseVersion**: repo
- **fromValue**: rule
- **toValue**: rule
- **value**: setting
- **chosen**: setting
- **expect**: step
- **nextStep**: summary_report
- **rowsAt**: system_source
- **careIf**: system_source
- **todayProgress**: task
- **mergedFrom**: topic
- **promptSource**: turn
- **verb**: verb
- **duration**: video
- **seeded**: view
- **notMovedOn**: worktree
- **moveOnError**: worktree

## Which types to add next

| Type | Would replace | Why it was not done now |
|---|--:|---|
| `model` | 7 | The list of models depends on the program, so it needs a picker of its own |
| `ref` | 31 | A reference must name an existing record. Saved values that do not would be refused |
| `enum` | 35 | The options have to be collected from the code that writes them |
| `commit` | 16 | It should open the commit, which needs the folder of the repo |
| `branch` | 12 | It should offer the branches of the repo of the record |
| `action` | 9 | The catalog of actions is no noun with records yet |
| `key, when` | 6 | A key needs a field that waits for the key press |
| `glyph` | 5 | It needs a picker for signs |
| `color_name` | 2 | `color` is a hex value today; these are names from the theme |

## How it was counted

A small program opened an empty database, let Bright write its nouns, and listed every property with its type, once before the change and once after it. The sorts of the text that is left go by the name of the property, so a single one can stand in the wrong sort.

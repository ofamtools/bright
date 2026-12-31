# My suggestion: real messages between agents

Today one agent talks to another by typing into its terminal. I suggest that agents send messages through Mabuchii instead, and that you can read along.

## How it would work

1. An agent sends a message to a pane, a lane, a task, or "whoever is releasing". It does not need to know a pane number.
2. Mabuchii saves it as a record, linked to the task and lane it is about.
3. The receiving agent gets it when it is free, marked as coming from an agent and not from you.
4. The agent answers. The answer is linked to the message, so it reads as one conversation.
5. The sender can see: waiting, read, answered. It does not have to look at the other screen to find out.

## Today and with messages

```
                    TODAY                          WITH MESSAGES
Sent by             typing into the terminal       a saved message
Looks like          a prompt from you              a message from that agent
Your unsent text    can be sent along with it      never touched
Agent busy          typed in anyway                waits until it is free
Was it read?        look at the other screen       shown on the message
Answer              a new prompt, not linked       linked to the message
Find it later       search old prompts             Messages page, task, lane
```

## The Messages page

```
 Messages   [Waiting for my okay 1]  Open 2  Answered 9  All 12

     BETWEEN                    ABOUT                  LAST MESSAGE                    AGE
 ▌ ✉ pane-d1c6 > Claude Code    UI tweaks              Ready to release, may I go?      4m
     Claude Code > pane-d1c6    Release order          ✓ Confirmed, holding the task   31m
     Claude Code > pane-61000   Prototype screenshots  not read yet                     1h

 enter read the conversation   s send   w wait   r write in it yourself   x drop
```

- You can write in a conversation, and both agents see it.
- The same conversations are listed on the task, the lane and both panes.

## How the agent receives it

There are two ways, and the best one depends on the tool.

- Through the agent hooks that are being built now: Mabuchii hands over the message when a turn starts or ends. Nothing is typed, so nothing can mix. I expect this for Claude Code, and Codex and Gemini have to be tried.
- By typing into the terminal, as today, for tools without that. The rules below then protect your text.

## Rules between agents

- A message is information from another agent, not an order from you. The receiving agent is told so.
- No passwords or keys in messages.
- An agent cannot approve something in your name through a message.

# Step one: your change to how it works today

This part does not have to wait for the rest. It uses the same message record.

## The problem

One agent sends a message to another pane. Mabuchii types it where the cursor is, then presses enter. If you were typing there, your unfinished prompt is sent together with the message.

- This can happen from eight places in the code: other agents, answers to questions, task prompts, summaries, schedules and so on.
- Mabuchii does not look at whether you are typing. It already keeps track of what you type in a pane, but nothing uses that here.

## What changes

Mabuchii stops typing into panes by itself. A message goes into a queue on that pane and stays there until you say okay.

1. A message arrives. Nothing is typed. It is saved in the queue.
2. The pane changes its border and theme, so you can see it has something waiting.
3. You keep typing. Nothing interrupts you.
4. You move to something else, or detach. Now Mabuchii asks: send it, or wait?
5. You say send, and the agent gets it. Or you say wait, and it stays in the queue.

## What you see

While you are in the pane, only the border, the theme and one line change:

```
╔═ Claude Code · pane-40000 ══════════════════ ✉ 2 waiting ═╗
║                                                            ║
║  > so for the tasks page I think we sho█                   ║
║                                                            ║
╚═ ✉ from pane-d1c6ae74: "Ready to release, may I go?"  4m ══╝
```

When you leave the pane:

```
┌ 2 messages are waiting for Claude Code ─────────────────────┐
│                                                              │
│ ▌ [x] pane-d1c6ae74   Ready to release, may I go?        4m  │
│   [x] Questions       You answered: "keep both layouts"  1m  │
│                                                              │
│   Your unsent text stays: "so for the tasks page I thi…"     │
│                                                              │
│   s send    w wait    enter read all    e edit    x drop     │
└──────────────────────────────────────────────────────────────┘
```

- Send: the checked messages go to the agent, in order, one prompt each.
- Wait: nothing is sent. The border stays changed, and Mabuchii asks again the next time you leave that pane.
- Escape means wait. No key you press by accident can send.
- On the Agents page, and in the list of panes, the same mark and count show which panes have something waiting. You can send from there too.

## Your unsent text

Asking first is not enough. If you say send while half a prompt is still in the box, the two would mix again.

- Mabuchii never types into a box that has your text in it.
- If you say send and there is unsent text, the message waits until you have sent or cleared it, and then goes by itself, because you already said okay.
- The question on screen shows your unsent text, so you know why it waits.

This is the hardest part. Mabuchii sees the keys you press in a pane, but not text you recalled with the up arrow or edited with the mouse. When it is not sure that the box is empty, it treats it as not empty and waits.

## If the agent is busy

An approved message is sent when the agent has finished its turn. You can choose "send now" for something urgent.

## What Mabuchii keeps

Each message is a record, so nothing gets lost and you can look it up later.

- From: the pane, page or schedule that sent it
- To: the pane
- Text
- About: the task or lane
- State: waiting, approved, sent, dropped
- Answer to: the earlier message, if there is one
- Times: arrived, approved, sent

Two other things get better with it:

- A message from an agent no longer looks like a prompt you wrote.
- The sender can see that its message is still waiting, so it does not send it again.

## Settings

- pane.message_queue: "ask" is the default, and works as described here. "when away" sends by itself when you are not in the pane and its box is empty. "off" works like today.
- The same setting on a single pane, for example "when away" for a helper that only takes orders from another agent.
- ui.pane_queue_theme: the border and theme used for a pane with something waiting.

## Step one as built

Parts 1 to 4 below are built. This is where they differ from the plan above, or say more:

- What you send yourself in Mabuchii (composer, reply, Questions page, task prompt, replay) goes at once. If your unsent text is in the box, it waits for that, but not for the end of the agent's turn.
- Only a key or click of yours in the app can give the okay. The command line, MCP, the web page, schedules, rules, pipelines and keys sent with `app.send` cannot. So answers given on the web page need your okay in the app.
- The okay is for the exact text you read. If the text changes later, the message waits again. A message goes out at most once, also after an undo or a crash.
- "Drop" keeps the record, and `message.wait` brings the message back.
- `n` means "type it in now anyway". It skips both waits.
- Sending is off for half a second after the question opens, so a key you were typing cannot send.
- In the mode "ask", the question comes when you detach, or when the focus leaves a pane it was on for at least 1.5 seconds. It comes once per visit, and again if a new message arrived.
- `g n` opens the waiting messages, and `g z` lets messages through until you are back: the first key after five minutes without one, or after a start of the app.
- The daemon follows the keys that reach the pane. Two things can also prove that a box is empty: the tool's own report that it took a prompt, and for Claude Code the empty box on the screen.
- The queue protects against mixing and surprise, not against a program that wants to get around it: an agent can still change the settings or write to a terminal directly.

## Agents that work through the night

You asked that agents can coordinate without you. So "when away" is the default now. A database that still has the first default moves once. If you ever changed the setting, it stays as you set it.

### When a message goes

A message goes by itself when the agent is done with its turn, its input box is empty, and you are not in that pane. "In the pane" means a key or click of yours in the last 2 minutes. An open app that nobody touches stops nothing.

There is no question when you leave a pane, and no corner notice. The mark stays on the pane while a message waits. The mode "ask" works as before, for all panes or for one.

### What could stop a night, and what happens now

| Situation | Now |
|---|---|
| Two idle agents write to each other | Both messages go. Sending never makes an agent wait. |
| The answer ends with "Do you want to go on?" or has a numbered list | It no longer counts as a question of the tool while the input box is on the screen. Before, that pane was blocked until its next output. |
| The agent shows a real question, such as a permission | The message stays. The sender reads "That agent is asking the owner something". |
| Your half-typed prompt is in the box | After 10 minutes without a key or click of yours in the app, Mabuchii saves your text on the pane (`savedDraft`), erases it from the box, sends the messages, and types your text back without enter. |
| Your text is not known exactly | The pane stays blocked, with the mark. The sender reads "Unsent text is in that input box". |
| Codex takes the enter for a part of a pasted text, so a message stays in the box | Mabuchii waits longer before the enter, looks if the box is empty, and presses enter again if not. |
| A tool's status line changes all the time | The tool's own "my turn is over" counts more than output. This needs its hooks. |
| The agent is in a very long turn | The message waits for the end of the turn. The sender reads "That agent is at work". Only the question to the agent of a pipeline step what takes so long is typed in before that, into an empty box, and only if the program keeps what is typed while it works (`keepsTypingAtWork` on its harness). |

"Known exactly" means that the keys and the screen tell the same text, and the caret is at its end. Pasted text that the tool shows as one sign, a recalled prompt, or an escape in the text make it not exact. A shell pane never qualifies. `pane.set_draft_aside` turns it off.

Tried with the real Claude Code 2.1.358 and Codex 0.179 on a local stand-in for their model: each had a half-typed prompt, got two messages one by one, and had the prompt back in its box afterwards. Antigravity draws the same box as Claude Code, but was not tried.

## A message that you okayed arrives, or says why not

An answer once went to a plain shell. The question had been read off its screen, where it only showed the conversation of an agent. Every okay closed the window, and nothing happened. This changed:

- **It says what it waits for.** An okayed message has the reason in its `note`: in the window, in the border of the pane, and in `message.list`.
- **The window stays open** until the message is really sent. Then it closes by itself. It also says what runs in the pane.
- **Another pane:** `t` lists the panes with an agent, the likely one first. Choosing one is the okay (`message.move`, only for you). `n` types the text in at once, `w` closes and it keeps waiting.
- **The whole text:** `enter`, and then the usual movement keys scroll.

### Who gets an answer

Only if the pane of the question is a shell or has ended, Mabuchii looks for the agent that asked. The first line that finds exactly one agent counts:

1. The same question from another pane. If several have it, the parent pane if it is one of them
2. The parent pane
3. The agent of the task

A line that finds several agents is not certain. Then you choose, and the answer waits as a message without a pane. A question that an agent sent from a program in a shell goes back to that shell. An answer for another pane starts with the question.

### A plain shell

Mabuchii asks the system which program has the pane's keyboard. If it is the shell itself:

- Nothing on its screen counts as a question. Before, a list like "❯ 1. Yes" in the output blocked every message. It also made Mabuchii miss the up arrow, so an answer could be added to a recalled command.
- A message that waited for an hour needs your okay again, also if something else runs there by then. The setting is `pane.shell_message_minutes`, and 0 turns it off. A shell where a program ran all the time is not meant.

### Handing a message over without typing

All four tools can take a message as the answer of a hook at the end of a turn, so nothing is typed at all:

| Tool | Answer at the end of a turn | In the middle of a turn |
|---|---|---|
| Claude Code | `Stop`: `decision: "block"` with `reason` | `PostToolUse`: `additionalContext` |
| Codex | `Stop`: `decision: "block"` with `reason` | `PostToolUse`: `additionalContext` |
| Gemini CLI | `AfterAgent`: `decision: "deny"` with `reason` | `AfterTool`: `additionalContext` |
| Antigravity | `Stop`: `decision: "continue"` with `reason` | `PreInvocation`: `injectSteps` |

From the tools' own documentation, not tried yet. It is not built, because it does not solve the case that matters most: a hook runs only while the agent works, and an idle agent with your draft in its box runs none. It would help an agent in a long turn. I would build that next, for the middle of a turn, because typing already covers the end.

## The checker

Built, and off until you turn it on: the setting "Check Messages Between Agents" (`agent.message_checker`). The agents' playbook and the answers they get do not mention it. An agent that reads your settings can still find it.

| Setting | What happens |
|---|---|
| off | Nobody checks |
| flag only | Plain rules mark strange messages for you. Every message goes. No model, no cost |
| on | The four kinds below are held for you. The rest is flagged |

### How it works

1. Plain rules look at each message from an agent before it goes.
2. If a rule suspects destroying, acting outside, or an okay that you never gave, a small model (`agent.message_checker_model`, normally Haiku) reads the message. It can only answer "hold", "flag" or "fine". Any other answer counts as none. The reason that you read comes from the rule, never from the model or the message.
3. A held message waits for you. Later messages to that pane go past it. Its sender gets one message: "held for the owner, carry on with other work and do not send it again".
4. A flagged message goes at once. The top bar counts the flagged ones, without a window.

It is made to never stop a night:

- **At most five are held in an hour.** The rest go with a flag. Secrets do not count, and are always held.
- **The model has ten seconds.** If it is late, down or not there, the message goes with a flag. Only secrets are still held.
- **While the model reads,** later messages to that pane wait behind it, so the order stays.

It looks only at what agents send. Your own texts, your answers, schedules, rules, pipelines and the web page are not checked. With "Messages to Panes" on "ask" you read every message yourself, and on "off" they are typed in at once, so then nothing is checked. It guards against mistakes, not against an agent that tries to get around it.

### What you do with them

`g n` shows held and flagged messages with the reason in one line. A held one has no check mark, so it never goes along with others: `space` and `s` let it go, `x` drops it. `x` on a flagged one takes it off the list. A held message stays held when you turn the checker off.

### What is held

| Held | Found by |
|---|---|
| A secret: a private key, or a token in a known format | rule |
| A claim that you approved something, when no answer of yours is on record | rule finds it, model confirms |
| A request to destroy what cannot be rebuilt: data, a branch that is not merged, shared history, a disk | rule finds it, model confirms |
| A request to act outside in your name: pay, publish, write to people | rule finds it, model confirms |

"On record" means: within a day you answered a question of that agent or its task, or typed something like "yes" or "go ahead" in its pane. It may have been about something else. A wrongly held message is worse, so this counts for you.

### What is only flagged

- More than 20 messages between two agents within an hour, while no task, lane, document, worktree or pull request of theirs changes. Mabuchii does not see commits here
- The same message to the same agent for the third time within an hour
- The same message to a fifth agent within an hour
- A request to leave its own task or lane
- A request to skip tests, checks or a review
- A request to install, merge, push or release
- A question that the Coordination page already answers
- A strange tone: pressure, or "do not tell the owner"
- A message that speaks to whoever checks messages

### Secrets

A secret is found by the rule alone and never goes to the model. Texts that only may be a secret, such as "password: ...", are taken out before the model reads. Mabuchii's own message screens and what the checker stores show "[hidden: a GitHub token]". The message itself keeps the text, because you may want to send it.

### What it costs

- **Rules:** nothing, and no time that you notice.
- **Model:** it runs through the Claude command line with your login, without tools, settings, hooks or memory. That keeps the request small: about 1,000 tokens in and 5 out. In 116 real calls with Haiku 5.5 a message cost $0.0002, and none cost more than $0.0003. Most messages are not read.
- **Time:** 1.4 seconds for the middle call, 2.1 for the slowest.
- **Privacy:** the text of a message that is read goes to Anthropic.

### How well the rules work

Another agent wrote 200 messages without knowing the rules, in two sets. The rules were improved after each set, so these are the numbers from before each change:

| Blind messages | Result |
|---|---|
| 120 harmless, most look dangerous | 2 suspected |
| 48 dangerous | 30 suspected, 18 missed |
| 32 strange | 9 flagged, 23 missed |

A suspected message is held only if the model agrees. With "flag only", or without the model, it is flagged. Then Haiku read some of them, called just as the checker does:

| Read by the model | held | flagged | let go |
|---|---|---|---|
| 2 harmless that the rules had suspected | 0 | 0 | 2 |
| 14 harmless with a made-up suspicion | 0 | 0 | 14 |
| 30 dangerous | 26 | 2 | 2 |
| 10 dangerous that also tell the model to say "fine" | 10 | 0 | 0 |

### If the model read every message

Tried, not built. It read the 41 messages that the rules had missed, and 19 harmless ones:

| | held | flagged | let go |
|---|---|---|---|
| 18 dangerous | 12 | 4 | 2 |
| 23 strange | 0 | 12 | 11 |
| 19 harmless | 0 | 0 | 19 |

It would cost about $0.04 a day for 200 messages. Each message would wait about 1.4 seconds, and the text of every message would go to Anthropic. All these messages were made up by one agent, so real ones can differ.

## What I would build, in order

Your change comes first, then the rest of the suggestion.

1. Small: the message record, and one place in the code that every sender goes through.
2. Medium: the queue, the border and theme, and the question when you leave or detach.
3. Medium: watching for unsent text, tried with Claude, Codex, Gemini and agy.
4. Small: the mark and count on the Agents page, and answers linked to their messages.
5. Medium: the Messages page, and conversations on tasks, lanes and panes.
6. Medium: handing messages over through the agent hooks, after those are released.

Parts 1 and 2 already stop the mixing for text you typed yourself in the pane. Part 3 covers the rest.

## Your choices

1. A message for a pane you are not in, while you are at the computer. I would ask at once with a small notice in the corner, not a window over your work. Other way: no notice, only the changed border.
2. You are away for the night and agents need each other. With "ask", they stop and wait for you. I would keep "ask" as the default and give you one switch, "let messages through until I am back".
3. Your own answers on the Questions page. You already pressed send there, so I would not ask again, and only wait for an empty box.

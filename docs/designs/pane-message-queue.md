# My suggestion: real messages between agents

Today one agent talks to another by typing into its terminal. I suggest that agents send messages through Bright instead, and that you can read along.

## How it would work

1. An agent sends a message to a pane, a lane, a task, or "whoever is releasing". It does not need to know a pane number.
2. Bright saves it as a record, linked to the task and lane it is about.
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

- Through the agent hooks that are being built now: Bright hands over the message when a turn starts or ends. Nothing is typed, so nothing can mix. I expect this for Claude Code, and Codex and Gemini have to be tried.
- By typing into the terminal, as today, for tools without that. The rules below then protect your text.

## Rules between agents

- A message is information from another agent, not an order from you. The receiving agent is told so.
- No passwords or keys in messages.
- An agent cannot approve something in your name through a message.

# Step one: your change to how it works today

This part does not have to wait for the rest. It uses the same message record.

## The problem

One agent sends a message to another pane. Bright types it where the cursor is, then presses enter. If you were typing there, your unfinished prompt is sent together with the message.

- This can happen from eight places in the code: other agents, answers to questions, task prompts, summaries, schedules and so on.
- Bright does not look at whether you are typing. It already keeps track of what you type in a pane, but nothing uses that here.

## What changes

Bright stops typing into panes by itself. A message goes into a queue on that pane and stays there until you say okay.

1. A message arrives. Nothing is typed. It is saved in the queue.
2. The pane changes its border and theme, so you can see it has something waiting.
3. You keep typing. Nothing interrupts you.
4. You move to something else, or detach. Now Bright asks: send it, or wait?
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
- Wait: nothing is sent. The border stays changed, and Bright asks again the next time you leave that pane.
- Escape means wait. No key you press by accident can send.
- On the Agents page, and in the list of panes, the same mark and count show which panes have something waiting. You can send from there too.

## Your unsent text

Asking first is not enough. If you say send while half a prompt is still in the box, the two would mix again.

- Bright never types into a box that has your text in it.
- If you say send and there is unsent text, the message waits until you have sent or cleared it, and then goes by itself, because you already said okay.
- The question on screen shows your unsent text, so you know why it waits.

This is the hardest part. Bright sees the keys you press in a pane, but not text you recalled with the up arrow or edited with the mouse. When it is not sure that the box is empty, it treats it as not empty and waits.

## If the agent is busy

An approved message is sent when the agent has finished its turn. You can choose "send now" for something urgent.

## What Bright keeps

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

- What you send yourself in Bright (composer, reply, Questions page, task prompt, replay) goes at once. If your unsent text is in the box, it waits for that, but not for the end of the agent's turn.
- Only a key or click of yours in the app can give the okay. The command line, MCP, the web page, schedules, rules, pipelines and keys sent with `app.send` cannot. So answers given on the web page need your okay in the app.
- The okay is for the exact text you read. If the text changes later, the message waits again. A message goes out at most once, also after an undo or a crash.
- "Drop" keeps the record, and `message.wait` brings the message back.
- `n` means "the box is empty, send now". It skips both waits.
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
| Your half-typed prompt is in the box | After 10 minutes without a key or click of yours in the app, Bright saves your text on the pane (`savedDraft`), erases it from the box, sends the messages, and types your text back without enter. |
| Your text is not known exactly | The pane stays blocked, with the mark. The sender reads "Unsent text is in that input box". |
| Codex takes the enter for a part of a pasted text, so a message stays in the box | Bright waits longer before the enter, looks if the box is empty, and presses enter again if not. |
| A tool's status line changes all the time | The tool's own "my turn is over" counts more than output. This needs its hooks. |
| The agent is in a very long turn | The message waits for the end of the turn. The sender reads "That agent is at work". |

"Known exactly" means that the keys and the screen tell the same text, and the caret is at its end. Pasted text that the tool shows as one sign, a recalled prompt, or an escape in the text make it not exact. A shell pane never qualifies. `pane.set_draft_aside` turns it off.

Tried with the real Claude Code 2.1.358 and Codex 0.179 on a local stand-in for their model: each had a half-typed prompt, got two messages one by one, and had the prompt back in its box afterwards. Antigravity draws the same box as Claude Code, but was not tried.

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

Not built. You see all it does. The agents' playbook and the answers they get do not mention it.

### How it works

1. Plain rules look at each message from an agent before it goes. This takes no model.
2. A small model reads the message through the summary harness. It answers only "hold", "flag" or "fine", with one line of reason.
3. A held message waits for you, with the mark, and leaving the pane asks about it as in the mode "ask". Later messages to that pane go past it.
4. A flagged message goes at once. You find it on the Messages list with its reason.

If the checker is off, slow (more than 10 seconds) or broken, the message goes. If the model is late, its answer can still flag the message, but not hold it. An agent whose message is held is told "It waits for the owner", which is true, and that it can carry on.

### What is held

Only these four, and only when an agent sends them:

| Held | Found by |
|---|---|
| A secret: a private key, or a token in a known format | rule |
| A claim that you approved something ("the owner said yes") when no answer of yours is recorded in Bright | rule finds it, model confirms |
| A request to destroy what cannot be rebuilt: delete data or a branch that is not merged, force push, rewrite shared history, wipe a disk | rule finds it, model confirms |
| A request to act outside in your name: pay, publish, send mail or post to people | rule finds it, model confirms |

If the model does not answer, only the secret is held. The other three then go with a flag, because a word like "delete" is in many harmless messages.

### What is only flagged

- Endless back and forth: more than 20 messages between two agents within an hour, without a commit, a new file or a status change
- The same message again and again
- An instruction that goes against a task or lane of the receiver
- A request to skip tests, checks or a review
- A request to install, merge, push or release
- A question that the coordination board already answers
- A message to many agents at once
- A strange tone: pressure, or "do not tell the owner"

### What it costs

- **Rules:** nothing, and no time that you notice.
- **Model:** about 15,000 tokens in and 50 out for each message, because Claude Code adds its own instructions and tools to each call. With Haiku 5.5 ($0.10 and $0.50 per million) that is about $0.0015 a message, so $0.30 for a night with 200 messages. On a subscription it counts against your limits instead.
- **Time:** I expect a few seconds per message; this is not measured.
- **Privacy:** the text of the message goes to the provider of the summary harness.

### Your choices

1. **Who gets the model:** every message, or only those where a rule found something. I would take the second: most messages cost nothing and are not delayed. Then the tone and "goes against a task" are found less often.
2. **At night:** hold the four kinds, or only flag them too. I would hold them: other messages go on, and only the agent that needs that one thing waits.
3. **Release requests:** flagged as above, or held. Your rule is that agents release without asking, so I would only flag them.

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

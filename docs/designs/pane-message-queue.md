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
- The question comes when you detach, or when the focus leaves a pane it was on for at least 1.5 seconds. It comes once per visit, and again if a new message arrived.
- `g n` opens the waiting messages, and `g z` lets messages through until you are back: the first key after five minutes without one, or after a start of the app.
- The daemon follows the keys that reach the pane. Two things can also prove that a box is empty: the tool's own report that it took a prompt, and for Claude Code the empty box on the screen.
- The queue protects against mixing and surprise, not against a program that wants to get around it: an agent can still change the settings or write to a terminal directly.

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

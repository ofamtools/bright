# Messages between panes: wait for my okay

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

## What I would build, in order

1. Small: the message record, and one place in the code that every sender goes through.
2. Medium: the queue, the border and theme, and the question when you leave or detach.
3. Medium: watching for unsent text, tried with Claude, Codex, Gemini and agy.
4. Small: the mark and count on the Agents page, and answers linked to their messages.

Parts 1 and 2 already stop the mixing for text you typed yourself in the pane. Part 3 covers the rest.

## Your choices

1. A message for a pane you are not in, while you are at the computer. I would ask at once with a small notice in the corner, not a window over your work. Other way: no notice, only the changed border.
2. You are away for the night and agents need each other. With "ask", they stop and wait for you. I would keep "ask" as the default and give you one switch, "let messages through until I am back".
3. Your own answers on the Questions page. You already pressed send there, so I would not ask again, and only wait for an empty box.

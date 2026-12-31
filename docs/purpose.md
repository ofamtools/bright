# What Mabuchii is for

Read this before you design or build anything in Mabuchii, or work inside it.

**Mabuchii keeps track of everything, so that it is easy to find things out later and easy to act on them.** Keeping the record is only the first half. The point is what the record makes possible.

In the owner's words:

> One of the purposes of keeping track of everything is to build systems that make it easy to find out information and easy to do actions based on keeping track of the data.

## What this means for a design

1. **Record it.** If something happened, was decided, or has to happen, it is a record with links, not a line in a chat or a file in a temp folder.
2. **Link it.** A record says which task, lane, worktree, pane and project it belongs to. Links go both ways.
3. **Make it findable by someone who knows nothing.** A new agent or the owner next week must find it without being told an ID: "which handoffs are waiting for me", "why was this reset".
4. **Make it actionable where it is shown.** A record offers its next useful step in place: start, take over, restore, test, answer.
5. **Let Mabuchii do it when it can.** What the app can see for itself (a new worktree, a merge, a pane that stopped) it records by itself. Agents only add what Mabuchii cannot know: why, how to test it, what comes next.
6. **Keep the history.** Every action leaves an item with who did it and a note, and anything destructive keeps a copy.

## Questions to ask of every feature

- What does Mabuchii already know that would save the user or the agent a step here?
- What will somebody want to know about this next week, and can they find it?
- Who is waiting for this, and does Mabuchii tell them?
- Would it still work if the agent forgot to do its part?

## For agents working inside Mabuchii

- Look before you ask or redo: earlier decisions, questions and answers, notes and history are in Mabuchii.
- Leave things so that another agent can carry on: links set, status true, next step written down.
- Do not carry messages by hand between agents, and do not make the owner do it, when a record can.

Example of a design made this way: `docs/designs/handoffs-design.html`.

# Console: /clear also removes the topic's history

## lyric · 2026-12-10 23:39
console, `/clear` need to clear the history as well.

## factory · 2026-12-10 23:39
The owner's words above are from a conversation on 2026-12-10.

What was found in the code:
- In the Console, `/clear` is handled in `cmd/mistermorph/consolecmd/local_runtime.go`: it refuses while the topic has a pending approval, resets the context checkpoint and the coder sessions of the conversation, and answers "Session reset.". The topic's stored messages stay, and the chat view still shows them.

What it asks for, in short:
- After `/clear` in a Console topic, the topic's stored messages are removed as well, and the chat view is empty without a reload.
- The topic itself stays: its name, workspace, pin and place in the list.

Open points, to decide while building and record in the plan:
- What else is kept per topic besides messages (task records, activity, attachments in the file cache, a Solo thread's link to its source) and which of it goes with the history.
- Journal entries already written are left alone unless the code shows they are part of the topic's history.
- Whether `/reset` (an alias in the channels) and the other channels' `/clear` change: the owner named the Console only.
- What the command answers once the view is empty, and what a second client that has the topic open sees.

## factory · 2026-12-10 23:44
Moved to `backlog/` on the owner's word ("move them to backlog"). Not built.

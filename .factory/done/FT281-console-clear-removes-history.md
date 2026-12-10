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

## factory · 2026-12-11 00:44
Built outside the factory, in a conversation with the owner, and committed to `master` on their word ("commit to master and move them to done"): commit `2019c194`, pushed, no tag. No factory branch, plan or review.

`/clear` in the Console now drops the topic's finished messages from the store (one `task_replace` event) as well as the model's context; the view keeps the command and its answer. The topic stays. Tasks still running stay. An older test that required the history to stay was changed.

Tests: `gofmt`, `go vet ./...`, `go test ./...`, `nsh check` and `web/console-nsh/scripts/test.sh` (248 files) passed.

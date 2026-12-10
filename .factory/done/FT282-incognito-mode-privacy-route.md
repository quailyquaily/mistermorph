# Incognito mode for a topic, with a `privacy` model route

## lyric · 2026-12-10 23:39
add a `privacy` model route.

add an incognito mode. if user enable this mode in the new topic page, enter this mode to start the topic, all history in this topic will be removed after exit the mode. and no journal will be recorded in this mode as well. and this mode will use the `privacy` model route by default (switch to it if this route's llm profile is available, but user still can switch to other profile)

in this mode, show a different chat view design. the mode's button is an icon button at the top right.

## factory · 2026-12-10 23:39
The owner's words above are from a conversation on 2026-12-10, where they came as points 2 to 4 of one message (point 1, `/clear`, is its own item). Asked when a topic counts as exited, the owner chose "Only an explicit press": the topic stays until the incognito button (or a Leave button) is pressed again, and other topics can be visited and come back from meanwhile. There is no design document: the owner chose to send this to the factory without one, so the look is the coder's to decide within the Console's existing components and tokens.

What was found in the code:
- Model routes are named in `internal/llmutil/routes.go` (`main_loop`, `decision`, `awareness`, `think`, `plan_create`, `image`, `transcription`) and documented in `assets/config/config.example.yaml`. `/think` shows how a Console task takes another route (`resolveConsoleTaskRoute` in `cmd/mistermorph/consolecmd/local_runtime.go`).
- The Console's chat is `web/console-nsh/pages/chat/` (`ChatPage.tsx`, `chatController.ts`).

What it asks for, in short:
- A `privacy` route in the route map, the config template and wherever the Console lists routes. Unset, it falls back like `think` does.
- On the new-topic page, an icon button at the top right turns incognito on. A topic started with it on is an incognito topic.
- In an incognito topic: nothing is written to the journal; the model is the `privacy` route's profile when that route has a usable one, and the person can still switch to another profile.
- Leaving the mode by an explicit press removes the topic and all its history.
- An incognito topic's chat view looks different from a normal one, so the two cannot be mistaken.

Open points, to decide while building and record in the plan:
- Everything else a topic leaves behind, and whether incognito stops or removes it: long-term memory writes, context checkpoints, coder sessions, task records, usage and credit records, logs, attachments in the file cache. Files the agent writes into a workspace are the person's own and stay.
- Whether an incognito topic shows in the topic list, in Solo and in search while it lives, and how it is marked there.
- What happens to incognito topics left when the app closes or crashes, since exit is an explicit press: they stay until left, or are removed at the next start. Say which, and why.
- What a pending approval, a running task or a scheduled job in the topic does to leaving.
- Console chat only: the channels are not asked for.
- The look was not designed. After building, look at the incognito view and the button in a browser at desktop and phone widths, in light and dark, and say in the report what was and was not looked at.

## factory · 2026-12-10 23:44
Moved to `backlog/` on the owner's word ("move them to backlog"). Not built.

## factory · 2026-12-11 00:44
Built outside the factory, in a conversation with the owner, and committed to `master` on their word ("commit to master and move them to done"): commit `2019c194`, pushed, no tag. No factory branch, plan or review.

A `privacy` route (`llm.routes.privacy`), and incognito topics started with the top-right button of the new-topic page: kept in memory only (no journal events, snapshots or topics projection), no memories written, no decision pre-check, on the privacy route unless a profile is picked, erased when left by pressing the button again (asked first). The Console goes dark while one is on screen. Not looked at: phone width, the desktop and Android apps, starting from a dark theme. Left on disk while a topic lives: a context checkpoint after compaction, cached attachments (the attachments stay after leaving).

Tests: `gofmt`, `go vet ./...`, `go test ./...`, `nsh check` and `web/console-nsh/scripts/test.sh` (248 files) passed.

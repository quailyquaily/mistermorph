---
branch: factory/FT424-composer-attachment-only-send-and-empty-file-share-draft
round: 1
---
# Allow attachment-only sends in AI composer and leave file-only incoming shares blank

## factory · 2027-01-02 19:39

Two closely related UX bugs affect sending and sharing images/files in the Console and mobile app AI composer:

1. **Picking/uploading an image or file still forces the user to type text before sending**:
   - `ChatComposer.tsx:1042` (`const sendEmpty = computed(() => trimmedEmpty() && !(props.fileItems ?? []).length)`) already renders the Send button in its active filled-primary state as soon as a file or image is attached with an empty text box.
   - However, pressing Send (or Enter) silently does nothing because `submitTask` in `web/console-nsh/pages/chat/chatController.ts:5046` immediately aborts with `if (!task || untracked(sending) || (!direct && untracked(composerFilesPending))) return false;`.
   - Even if the frontend check were relaxed alone, the Go backend currently rejects empty `task` strings with HTTP 400 (`"missing task"`) or `"empty task"` even when `file_references` are attached.

2. **Sharing images or files from another app into Morph App pre-fills unwanted boilerplate text in the composer**:
   - In `web/console-nsh/pages/chat/chatController.ts:2461-2464` (`attachShare`), when an incoming OS share carries files/images without text (`words === ""`), it injects `t("chat_share_default_message")` (`"Please review the attached files."` / `"请查看附件。"`):
     ```ts
     const words = shareText(share);
     const draft = String(untracked(taskInput) || "");
     if (!draft.trim()) setTaskInput(words || t("chat_share_default_message"));
     ```
   - Users sharing a screenshot or file into Morph either want to hit Send right away or type their own instruction without first selecting and deleting default boilerplate text.

### Verified Code Locations Across Stack

- **Frontend Console (`web/console-nsh`)**:
  - `pages/chat/chatController.ts`:
    - `submitTask` (around line 5038): `if (!task || ...)` blocks empty `task` even when `!direct` and ready `composerFiles` exist.
    - `attachShare` (around line 2449): `setTaskInput(words || t("chat_share_default_message"))` pre-fills default boilerplate when `words` is empty.
  - `components/chat/ChatComposer.tsx`:
    - `sendEmpty` (line 1042): verify Send button disabled/busy state when files are still `uploading` or `failed` vs when at least one file is `ready` and none are `uploading`.
  - `components/chat/` transcript rendering (`ChatHistory` / user message bubble):
    - Verify that a user message with `text: ""` and `files.length > 0` renders cleanly (showing the attached image/file cards without an empty blank text paragraph or broken spacing, and handling copy/edit affordances sensibly).
- **Go Runtime & Console Backend**:
  - `internal/daemonruntime/server_routes_tasks.go:171-175`: `POST /tasks` rejects `req.Task == ""` without checking `len(req.FileReferences) == 0`. (Keep rejecting when **both** `req.Task == ""` and `len(req.FileReferences) == 0`, and keep requiring non-empty text on `POST /tasks/{id}/replace` if message editing remains text-required or preserve existing `FileReferences` semantics.)
  - `integration/runtime_api.go:191-193`: check `SubmitTaskRequest` validation for `Task == ""` when `len(req.FileReferences) > 0`.
  - `internal/daemonruntime/console_store.go:778` & `cmd/mistermorph/consolecmd/away_recap.go:718`: already support `item.Task == "" && len(item.FileReferences) > 0` — verify all other store/history readers match.
  - `cmd/mistermorph/consolecmd/local_runtime.go`, `local_runtime_bus.go`, `console_file_references.go`, `coder_topic.go`, and `internal/channelruntime/taskruntime/runtime.go`:
    - `taskruntime.Runtime.prepareRun` (`internal/channelruntime/taskruntime/runtime.go:610-613`) currently fails with `empty task` when `strings.TrimSpace(req.Task) == ""`. When `req.Task == ""` but the turn carries attachments (`CurrentMessage` parts / image paths / `consoleFileReferencesPromptBlock`), the agent engine and direct coder path (`coder_topic.go:337`) must run normally using the attached image parts and/or file-reference prompt context without fabricating fake text in the stored `TaskInfo.Task` user transcript!
    - Topic naming (`seedConsoleTopicTitle` in `local_runtime_bus.go:233` and `maybeRefreshTopicTitle` / `generateConsoleTopicTitle` in `local_runtime.go:3790`): when the first turn of a new topic has `task == ""` and `len(FileReferences) > 0`, seed/derive a sensible title from the attached filename(s) (or first turn's assistant reply / attachment summary) instead of failing or leaving broken empty titles.

### Required Changes

1. **Support attachment-only task submission end-to-end (Frontend + Backend)**:
   - In `chatController.ts` (`submitTask`), allow submitting when `task === ""` if `!direct` and there is at least one `ready` attachment in `composerFiles` (with zero `uploading` attachments, and still enforcing `draftImageLimitMessage`). If any attachment is still uploading or zero attachments are `ready` while `task === ""`, do not submit (and ensure `ChatComposer` button styling reflects whether submission is actually ready).
   - Store and display `task: ""` on the user's chat history item when no text was typed — never inject hidden placeholder words into the user's visible message bubble. Verify user message bubble layout renders attachment-only messages cleanly without stray empty text spacing.
   - Update `POST /tasks` (`internal/daemonruntime/server_routes_tasks.go`), `integration/runtime_api.go`, `cmd/mistermorph/consolecmd/` (`local_runtime.go`, `local_runtime_bus.go`, `coder_topic.go`), `internal/channelruntime/taskruntime/runtime.go`, and `agent/` (if needed) so a task with `Task == ""` and `len(FileReferences) > 0` (or `CurrentMessage` media parts) executes cleanly across normal LLM topics, vision image attachments, non-image file attachments, Solo mode, and direct coder topics, and names new topics cleanly from the attachment(s).
   - Keep rejecting requests where **both** `Task == ""` and `len(FileReferences) == 0` (and keep `/think` without prompt or attachments well-defined).

2. **Leave composer text empty on file/image-only shares into Morph App**:
   - In `web/console-nsh/pages/chat/chatController.ts` (`attachShare`), when `words` (`shareText(share)`) is empty, leave `taskInput` untouched (`""` on a fresh draft; existing draft text preserved if non-empty) instead of setting `t("chat_share_default_message")`.
   - When `words` is non-empty (e.g. a shared URL, text selection, or files shared with a caption/subject), continue inserting `words` into the draft as before.
   - Clean up unused `chat_share_default_message` locale entries if nothing else references them (verify with grep across `web/console-nsh`).

3. **Tests**:
   - Update `web/console-nsh/tests/chat-share-target.test.tsx`: verify sharing files/images without text leaves the composer input empty (`""`) and pressing Send immediately submits `task: ""` with `file_references` and releases the shared files.
   - Add Console `nsh test` coverage in `web/console-nsh/tests/chat-attachments.test.tsx` (or a dedicated test) for picking/pasting an image or file and sending directly with empty text (both Enter key and Send button), verifying the user bubble shows only the attachment without blank text gaps and that Send is blocked while upload is still in progress or failed with no ready files.
   - Add Go unit/integration tests in `internal/daemonruntime`, `cmd/mistermorph/consolecmd`, and `internal/channelruntime/taskruntime` covering `POST /tasks` and full task execution with `task: ""` + image and non-image `file_references` (including new topic title seeding and direct coder topics), plus confirming `task: ""` with no `file_references` still returns HTTP 400.

### Acceptance

- Selecting, pasting, dropping, or sharing an image/file into the AI composer allows immediate sending with empty text, both via the Send button and Enter.
- Sharing images/files without caption text into Morph App leaves the composer text input empty (`""`).
- User chat bubbles for attachment-only messages show only the attachments with clean layout, and new topics started from an attachment-only send receive a clean non-empty title.
- Both `factory.toml` `test` (`gofmt`, `go vet ./...`, `go test ./...`) and Console checks (`nsh check` and `web/console-nsh/scripts/test.sh`) pass.

## factory · plan · 2027-01-02 22:25

**Behaviour**: Empty composer text + at least one ready attachment (none uploading/failed) submits task:"" with file_references via Send or Enter; user bubble shows only attachments, stored text stays "". Empty text with only uploading/failed or zero attachments does not submit. File/image-only shares leave the composer empty; shares with words insert words as before. POST /tasks accepts task:"" iff file_references present; both empty stays 400; replace/edit stays text-required. Empty-task runs execute iff the turn carries actual content (CurrentMessage media parts or validated file-reference prompt context). New topics from attachment-only first turns seed their title from the first filename (basename without extension).
**Design**: Frontend readiness owned by composerFiles statuses (shared ready-attachment predicate in chatController + ChatComposer); backend readiness by validated FileReferences / CurrentMessage content. No new state or config. Topic-title seeding adds a file-based helper alongside seedConsoleTopicTitle.
**Scope**: chatController.ts, ChatComposer.tsx, i18n locales, server_routes_tasks.go, integration/runtime_api.go, consolecmd local_runtime/local_runtime_bus/coder_topic/console_file_references as needed, taskruntime/runtime.go, agent/ only if needed; Console and Go tests per Checking. Out: replace text requirement, new config keys, never paths.
**Decisions**: Ready = status "ready" with none pending (mixed ready+failed blocks empty sends); title seed = first filename stem; direct submitTask({text}) and message edits keep requiring text; think with neither text nor attachments stays rejected.
**Checking**: Go tests for POST /tasks, taskruntime content gate, and title seeding; Console chat-share-target and chat-attachments coverage; `nsh check`, `web/console-nsh/scripts/test.sh`, and factory test (gofmt, go vet, go test).

## factory · 2027-01-02 22:25

Built on `factory/FT424-composer-attachment-only-send-and-empty-file-share-draft` at `018fc78ce`.

What was built: Console composer/history hydration (`composerHasReadyAttachment` shared by sendDisabled/submitTask; ChatComposer sendEmpty aligned to ready status; chat-task-history now keeps attachment-only user rows on reload), file-only shares leave the draft empty and `chat_share_default_message` removed from all 7 locales, Go `POST /tasks` and integration submit accept empty task iff file_references present (replace stays text-required), taskruntime `prepareRun` accepts empty task iff CurrentMessage media/non-text parts or validated Task File References prompt context are present, consolecmd normal/Solo/direct-coder runs accept empty+files with stored Task staying "", and file-seeded topic titles (`seedConsoleTopicTitleFromFiles`, first filename stem) wired through creation and title refresh. Fixed a local bus-envelope rework: the in-process wakeup envelope gets a non-empty string while the real empty task is read from the pending job.

Decisions: ChatComposer uses the same ready predicate (fileItems expose status) and never morphs to Voice while files are attached; dotfile/extensionless stems fall back cleanly (".gitignore" -> "gitignore"); an attachment-only first turn keeps its file-seeded title without calling the naming LLM, refreshed on the first later text turn; direct text submits and message edits stay text-required.

Tests: factory test (gofmt clean, `go vet ./...`, `go test ./...`) passed in full; `nsh check` passed; `web/console-nsh/scripts/test.sh` 276/278 files passed, including chat-share-target, chat-attachments, chat-send-while-running. The 2 remaining failures reproduce unchanged on origin/master (`tests/chat-detail-panel.test.tsx`, `tests/chat-escape-stop.test.tsx`, both from master commit 71627d9d9) and were left untouched. Manager re-ran gofmt/vet plus the touched Go packages (`internal/daemonruntime`, `integration`, `internal/channelruntime/taskruntime`, `cmd/mistermorph/consolecmd`) — all passed.

Not checked: interactive visual rendering in a live desktop/mobile window was not eyeballed (verified via headless nsh test assertions). No non-pinned installs. No paths written outside the worktree and TMPDIR other than installs/shared caches.

## factory · review · 2027-01-02 22:40
head: 018fc78ce75e9587b0346692db59fcb61db017f6
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/local_runtime_bus.go:233: a topic pre-created untitled via POST /topics, then sent an attachment-only first message, gets no filename-seeded title; an untitled topic's first attachment message should also seed its title from the first filename.
- [P2] internal/channelruntime/taskruntime/runtime.go:1633: empty-data image parts, unknown part types, or a prompt block containing "file_references":[] pass the empty-task content gate; empty task should require actual media content or a valid file reference. The normal Console submit path already validates files, so impact is limited.
- [P3] cmd/mistermorph/consolecmd/local_runtime_topic_title.go:180: TopicTitleTasks filters out empty-body tasks, so the new attachment-name branch is unreachable there; manually regenerating a title for an attachment-only topic still reports no conversation content.
- [P3] web/console-nsh/tests/chat-detail-panel.test.tsx:909: wait for second chat-context-notice times out; confirmed reproducing on origin/master.
- [P3] web/console-nsh/tests/chat-escape-stop.test.tsx:354: wait for chat-composer-suggestions times out; confirmed reproducing on origin/master.

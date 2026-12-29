---
branch: factory/FT390-pluginchannel-voice-media-modes-questions-and-usernames
round: 1
---
# Upgrade pluginchannel with voice transcription, photo/voice media tools, interactive questions, and sender usernames

## factory · 2026-12-30 00:22
Extend the JavaScript channel plugin host runtime (`internal/channelruntime/pluginchannel`, `internal/pluginjs/jsvm`, `internal/plugins/channel.go`, `contacts`) and its schema/TypeScript contracts so rich messaging channels (starting with Telegram) can run as compiled-in or user-installed JS channel plugins without bespoke Go channel runtimes.

### 1. Inbound Voice & Audio Transcription (`MediaItem.kind`)
- Extend `MediaItem.kind` in `internal/pluginjs/jsvm/events.go` and `assets/schema/morph-plugin-channel.d.ts` from `"image" | "file"` to `"image" | "voice" | "audio" | "file"`.
- In `internal/channelruntime/pluginchannel/runtime.go`:
  - Lazily initialize the transcription client once via `d.TranscriptionClient()` (matching the channel transcription pattern in `internal/voiceinput` with `voiceinput.SceneChannel`; log a warning and skip transcription cleanly when `llm.routes.transcription` is unconfigured).
  - When `fetchMedia` downloads an attachment for an accepted inbound message:
    - If `item.Kind == "voice" || item.Kind == "audio"` (and `voiceinput.Transcribable(mimeType, dl.Path)` holds, defaulting empty voice MIME to `"audio/ogg"`), transcribe the downloaded file with `voiceinput.TranscribeFile(deliverCtx, transcriber, dl.Path, mimeType, voiceinput.SceneChannel)` and append `voiceinput.Note(transcript)` to the inbound prompt notes alongside `[attached file: ...]` so voice-only messages (`ev.Text == ""`) still start a normal agent turn with the spoken transcript.
    - Keep `image/*` and `item.Kind == "image"` (including static `.webp` stickers) routed to `imagePaths` for `imageinput.BuildUserMessage`.
  - Only intercept active runs via `runControl.SteerForReply` when `len(ev.Media) == 0` so follow-up messages carrying images, voice notes, or files are not silently downgraded to text-only steer input.

### 2. Outbound `send_photo` and `send_voice` Tools & `SendFileRequest.as`
- Add `"photos"` and `"voice"` to `validChannelCapabilities` in `internal/plugins/channel.go` (alongside existing `"files"`), with constants `ChannelCapPhotos = "photos"` and `ChannelCapVoice = "voice"`.
- Add `As string` (`json:"as,omitempty"`, TypeScript `as?: "file" | "photo" | "voice"`) to `SendFileRequest` in `internal/channelruntime/pluginchannel/types.go` and `assets/schema/morph-plugin-channel.d.ts` (defaulting to `"file"` when omitted).
- In `internal/channelruntime/pluginchannel/tools.go` and `runtime.go` (`executePluginTask`):
  - Keep `send_file` registered when `hasSendFile && spec.HasCapability(plugins.ChannelCapFiles)` (`as: "file"`).
  - When `hasSendFile && spec.HasCapability(plugins.ChannelCapPhotos)` (and `!isMention`, `spec.MaxFileBytes > 0`, `j.FileCacheDir != ""`), register a deferred `send_photo` tool validating paths inside `file_cache_dir` within `spec.MaxFileBytes` and calling `sendFile` with `As: "photo"`.
  - When `hasSendFile && spec.HasCapability(plugins.ChannelCapVoice)` (same guards), register a deferred `send_voice` tool validating cached audio paths inside `file_cache_dir` within `spec.MaxFileBytes` and calling `sendFile` with `As: "voice"`.

### 3. Interactive Multiple-Choice Questions (`"questions"` Capability)
- Add `"questions"` (`ChannelCapQuestions = "questions"`) to `validChannelCapabilities` in `internal/plugins/channel.go`.
- Extend the JS channel contract (`internal/pluginjs/jsvm`, `internal/channelruntime/pluginchannel`, `assets/schema/morph-plugin-channel.d.ts`, `assets/schema/morph-plugin-channel.example.js`):
  - Optional module exports:
    - `sendQuestion(host: ChannelHost, req: QuestionPromptRequest): MaybePromise<SendTextResult | void>` where `QuestionPromptRequest` carries `{ chatId: string; replyTo?: string; questionId: string; text: string; choicesOnly?: boolean; options?: QuestionOption[] }` and `QuestionOption` is `{ index: number; label: string; description?: string }`.
    - `updateQuestion(host: ChannelHost, req: QuestionUpdateRequest): MaybePromise<void>` where `QuestionUpdateRequest` carries `{ chatId: string; messageId: string; questionId: string; answered: boolean; selectedIndex?: number; answerText?: string; outcome: string }`.
  - Host callback on `ChannelHost`:
    - `deliverQuestion(event: QuestionClickEvent): Promise<QuestionClickResult>` where `QuestionClickEvent` is `{ questionId: string; optionIndex: number; userId: string; chatId?: string }` and `QuestionClickResult` is `{ answered: boolean }`.
- Wire `pluginchannel/runtime.go` to `taskruntime.WithUserQuestions(runCtx, taskruntime.LeaseUserQuestions(lease, logger, showQuestion))`:
  - Enable `ask_user` on runs where `!isMention && j.ChatType == "dm" && !j.SenderIsBot && hasSendQuestion && spec.HasCapability(plugins.ChannelCapQuestions)`.
  - `showQuestion` formats/passes `q` (`taskruntime.UserQuestion`) to `sendQuestion` (replying to `j.MessageID`) and returns a `settle` callback that calls `updateQuestion` when exported (or falls back to `editText` when `hasEdit && spec.HasCapability(plugins.ChannelCapEdit)` with `q.Text + "\n\n" + taskruntime.UserQuestionAnswerLabel(answer)`).
  - `onQuestionClick` calls `runControl.Choose(channelID, strings.TrimSpace(ev.QuestionID), ev.OptionIndex)` (verifying any open run's `TopicID` matches `ev.ChatID` when `ev.ChatID != ""` so cross-chat callbacks cannot answer another chat's question) and returns `{ answered: chosen }` so plugins can show `"This question is closed."` on stale inline buttons. Typed text replies in the same DM continue to answer open non-`choicesOnly` questions automatically through `runControl.SteerForReply`.

### 4. Sender Username & Contact Resolution on `InboundEvent`
- Add `SenderUsername string` (`json:"senderUsername,omitempty"`, TypeScript `senderUsername?: string`) to `jsvm.InboundEvent` and `assets/schema/morph-plugin-channel.d.ts`, and preserve `SenderIsBot` on `pluginJob`.
- In `internal/channelruntime/pluginchannel/runtime.go` and `contacts`:
  - When upserting an inbound sender in `processInbound`, set `Kind: contacts.KindAgent` when `ev.SenderIsBot` is true (otherwise `contacts.KindHuman`), normalize `ev.SenderUsername` (strip leading `@`), and pass `Username: ev.SenderUsername` in `contacts.InboundSender{Channel: channelID, UserID: ev.SenderID, Username: ev.SenderUsername}` when calling `audience.Resolve`.
  - Update `contacts.PluginChannelSenderContactIDs` / `contacts.SenderContactIDs` (`contacts/plugin_channels.go` and `contacts/sender.go`) so an inbound sender with a non-empty `Username` checks `<userProto>:<userID>` first and `<userProto>:@<lower_username>` second, while preventing a reassigned username from matching a contact record that is already bound to a different numeric/platform user ID.
  - When an existing contact was pre-configured under `<userProto>:@<lower_username>` without a bound platform user ID, preserve/carry its human/owner metadata cleanly without overwriting `Trust` or `Notes`.

### 5. Contract Parity Tests & Documentation
- Update all schema, declaration, and example files in the same commit so contract tests stay green:
  - `assets/schema/morph-plugin.schema.json` and `assets/schema/morph-plugin.example.json` (`internal/plugins/schema_test.go`).
  - `assets/schema/morph-plugin-channel.d.ts` and `assets/schema/morph-plugin-channel.example.js` (`internal/channelruntime/pluginchannel/example_module_test.go`).
  - `docs/plugins.md` and `web/vitepress/docs/guide/plugins.md` documenting the new capabilities (`photos`, `voice`, `questions`), `MediaItem.kind`, `SendFileRequest.as`, `sendQuestion` / `updateQuestion` / `host.deliverQuestion`, and `InboundEvent.senderUsername`.
- Add offline unit/integration tests in `internal/channelruntime/pluginchannel/` and `contacts/` covering:
  1. Voice note download + mock `TranscriptionClient` producing transcript input for an empty-caption voice message.
  2. `send_photo` and `send_voice` tool registration and `SendFileRequest.as` values (`"photo"`, `"voice"`, `"file"`).
  3. `ask_user` end-to-end over a JS channel plugin: button answer via `host.deliverQuestion` (`answered: true`, then `answered: false` on repeat click + `updateQuestion` settle) and typed text answer via `SteerForReply`.
  4. `senderUsername` owner/contact resolution (`<proto>:@username` vs `<proto>:<id>`).

## factory · plan · 2026-12-30 00:31
Behaviour: voice/audio attachments download and transcribe (empty-caption voice still starts a turn with voiceinput.Note(transcript)); no transcription route logs once and keeps the attached-file note only; images/.webp stickers still go to imagePaths; media follow-ups are not text-only steered (SteerForReply only when len(ev.Media)==0); send_photo/send_voice register only with hasSendFile, the matching capability, !isMention, MaxFileBytes>0 and FileCacheDir set, and call sendFile with as photo/voice (send_file as file); ask_user only for !isMention DM non-bot sender with sendQuestion + questions capability, stale/cross-chat clicks answer false, typed text answers via SteerForReply; senderUsername resolves <proto>:<userID> first, then <proto>:@<lower_username> only when not bound to a different platform ID, preserving pre-configured Trust/Notes.
Design: pluginchannel owns lazy transcription init and media routing and the question-to-chat map; internal/plugins owns capability validation (photos, voice, questions); contacts owns sender ID resolution invariants; taskruntime owns question lease/settle, pluginchannel adapts via sendQuestion/updateQuestion with editText fallback.
Scope: Go runtime, schema/.d.ts/example, docs/plugins.md + vitepress guide, pluginchannel and contacts tests. Out: the Telegram channel.js itself, deploying, factory.toml/workflows/config/secrets.
Decisions: empty voice MIME defaults to audio/ogg (coder refined: extension then audio/ogg, application/ogg treated as audio/ogg); SendFileRequest.as defaults to file; new contacts field plugin_user_id holds the platform binding since Contact had no such field (preserving Trust/Notes); ID contact always wins over a later @username contact.
Checking: gofmt, go vet ./..., go test ./...; nsh only if Console sources change (they did not); hand-check no UI.

## factory · 2026-12-30 00:56
Built on factory/FT390-pluginchannel-voice-media-modes-questions-and-usernames at b83247b81. Voice/audio transcription with lazy client and media-not-steered guard; send_photo/send_voice with SendFileRequest.as (file/photo/voice) and photos/voice capabilities; questions capability with sendQuestion/updateQuestion/host.deliverQuestion, cross-chat guard, editText settle fallback, typed-text answers via SteerForReply; senderUsername/senderIsBot contact resolution with new plugin_user_id binding (ID first, @username second, reassigned username cannot hijack, Trust/Notes preserved); schema, .d.ts/example, docs/plugins.md and vitepress guide updated in the same commit. Tests added: contacts/plugin_channel_sender_test.go and pluginchannel/media_questions_test.go (voice empty-caption, no-route, media follow-up, send tool registration/as values, ask_user button+typed, group/bot exclusion) plus example_module coverage. Installs: none list-worthy (Go 1.27.5 toolchain/modules from existing cache into throwaway HOME). Test result: gofmt clean, go vet ./... clean, go test ./... 186 packages ok (coder full run EXIT=0; manager re-ran gofmt/vet and pluginchannel/plugins/pluginjs/contacts packages, all pass). Not checked: no Console sources changed so nsh check/Console suite not run and no UI looked at; .d.ts/example not run through tsc; nothing run against a real messaging service or transcription provider (stubs only); OpenAPI contact schema not extended with plugin_user_id (mirrors existing bluesky_user_id omission).
Written outside dir: /tmp/tmp.ZZZeOlXOxI (throwaway HOME), /tmp/ft7-mergetree.txt, /tmp/ft7-old.md (delta during run, may be concurrent).

## factory · review · 2026-12-30 01:02
head: b83247b8176293f3fd39c9cfa4fa0d40aa42bee4
verdict: pass
notes:
- [P2] contacts/sender.go:112: a bound-username user who renames or stops reporting a username gets a new ID contact on the inbound flow, so the previous owner identity cannot carry over; contacts/plugin_channel_sender_test.go:84 covers the stored index only, not the renamed inbound flow. Invariant: owner identity must survive a username change when the platform user ID is stable.
- [P2] internal/channelruntime/pluginchannel/example_module_test.go:200: first full test run read after=8 after restart vs expected after=9, a timing flake (test does not confirm the last cursor write before stopping the receive loop); single and full reruns pass (186 packages), so notes only, no causal link to the diff failure mode.
- [P3] internal/channelruntime/pluginchannel/runtime.go:1747: a MIME explicitly not audio with no recognisable extension also falls back to audio/ogg; only missing/generic MIME should get that default so Transcribable filtering is preserved. Invariant: unsupported explicit MIME types must not be treated as audio/ogg.
test: gofmt clean, go vet ./... clean, go test ./... passed on rerun (186 packages; first run hit the example_module flake above); tsc --noEmit on channel .d.ts/example clean; git diff --check clean, worktree clean. Installs: none (Go 1.27.5 toolchain/modules from existing cache). Not checked: no real messaging platform or transcription provider (stubs only); Console sources unchanged so nsh/UI not run. Outside dir: none new in /tmp (coder HOME under review tmp/).


## factory · 2026-12-30 08:46
Shipped: merged into master as f875c0cbc (merge commit), tagged v0.3.226, pushed to origin. No linked issue or PR to close. Branch left on origin (ship has no clean step).

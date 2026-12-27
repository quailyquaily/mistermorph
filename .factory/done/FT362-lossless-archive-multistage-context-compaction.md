---
branch: factory/FT362-lossless-archive-multistage-context-compaction
round: 3
---
# Context compaction: lossless Markdown archives, kept-tail tool output clearing, `wireRatio` anti-thrash, and identifier/rule gap backstop

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

MisterMorph's context compaction (`agent/context_compaction_*.go`) currently runs a single-stage JSON checkpoint summary (`compactContext` in `agent/context_compaction_engine.go:382-570`) with a crude `(len(json)+2)/3` delta token heuristic (`estimateMessageTokens`, `agent/context_compaction_blocks.go:197-209`). Compared to production multi-stage harnesses, five gaps remain:

1. **Lossy folding without workspace-accessible archives**: once tool outputs and earlier messages are folded into `checkpointContent`, runs without `journal_search` (`morph run`, subagents, cron jobs, embedders) have no local archive file to `grep` or `read_file(start_line, end_line)` for exact historical lines, SHAs, or stack traces.
2. **All-or-nothing LLM summarization**: large stale tool outputs (`>= 600` chars) sitting in the kept tail force frequent full LLM summarizations even when clearing old tool payloads to archive pointers would reclaim >8,000 tokens without summarizing dialogue.
3. **Token estimation drift & compaction thrashing**: `(len(json)+2)/3` misestimates CJK and code/logs; switching model families mid-topic can under-estimate token expansion; and if steady-state context (large system prompt + discovered tools + pinned recent block) stays `>= trigger` right after compaction, preventive compaction can re-fire repeatedly without meaningful context growth.
4. **Silent identifier & standing-rule drops**: LLM summaries occasionally drop or abbreviate exact git SHAs, file paths, URLs, IDs, or short standing user rules (`must` / `never` / `不要` / `必须`).
5. **Lost mid-turn compaction on abort/failure**: if a multi-step turn compacts at step 5 and is canceled or errors at step 8, confirm and guarantee checkpoint persistence survives cut-short runs cleanly without leaving stale in-memory-only state.

### Required behaviour

#### 1. Stage 0 — Lossless Markdown compaction archive (`agent/context_compaction_archive.go`)

- Before folding `messagesToCompact` (or clearing old tool outputs in Stage 1), write a human- and `grep`-friendly Markdown archive file using `roots := pathroots.Resolve(ctx, e.engineToolsConfig.PathRoots)` (mirroring `persistCompactionImage` in `agent/context_compaction_images.go:193-231`):
  - **Location**:
    - When `roots.WorkspaceDir != ""`: `<workspace_dir>/.mistermorph/compaction-archives/<topic_or_run_slug>/<NNNN>-<UTC-ISO-stamp>.md` (alias `workspace_dir/.mistermorph/compaction-archives/...`).
    - Else when `roots.FileCacheDir != ""`: `<file_cache_dir>/compaction-archives/<topic_or_run_slug>/<NNNN>-<UTC-ISO-stamp>.md` (alias `file_cache_dir/compaction-archives/...`).
    - If neither root is configured (pure in-memory embedder with empty roots), skip disk archiving gracefully without failing compaction.
  - **Sequence & permissions**: 4-digit 1-based monotonic sequence `0001-...md` (`O_WRONLY|O_CREATE|O_EXCL`, dir `0o700`, file `0o600`).
  - **Formatting & binary stripping**:
    - Header with archive sequence, timestamp, message count, previous archive paths (up to 10), and `grep` / `read_file` usage note.
    - Render each archived message with role, index, tool call name + `tool_call_id` + arguments, and tool result (`tool_call_id`) using collision-safe dynamic backtick fences (`maxBackticks + 1`).
    - Strip inline binary/base64 blobs (`len > 4000` starting with `data:...;base64,` or base64-alphabet values under binary keys `data`, `image`, `base64`, `file_data`, `bytes`), replacing them with `[binary data omitted from archive: <N> chars]` (prepared images already have `[[ Context Image Reference ]]` paths).
    - Enforce caps: `2 MiB` per individual field value, `32 MiB` per archive file, and `512 MiB` total across `compaction-archives` (pruning oldest archive files by `ModTime`).
- **Archive references in checkpoint**:
  - Include the latest up to `10` archive alias paths in `checkpointContent.References.Files` (deduplicated, preserving earlier archive refs carried in the previous checkpoint) AND render a clear `compaction_archives` note inside the checkpoint envelope (`buildCheckpointMessage`, `agent/context_compaction_checkpoint.go:200-217`) instructing the model to inspect those archive files via `read_file` (`start_line`/`end_line`) or `grep`/`bash` whenever exact omitted details or cleared tool outputs are needed.

#### 2. Stage 1 — Old tool-output clearing in kept tail (`agent/context_compaction_toolclear.go`)

- Add a deterministic tool-output clearing pass that can both (a) run ahead of full LLM summarization to avoid an LLM summary call altogether if clearing drops context below `targetTokens`, and (b) trim large older tool outputs in the kept tail during a compaction:
  - **Protection rules**:
    - Always keep the **newest 3** tool result messages untouched.
    - Walking tool results newest-to-oldest, protect recent results up to `protectTokens = min(40000, targetLimit / 4)`.
    - Only clear completed text tool results beyond that boundary whose content length is **`>= 600` bytes**, have a non-empty `ToolCallID`, and contain no image parts.
    - Require a minimum net token saving of **`>= 8000` estimated tokens** (unless running under reactive `context_length_error` recovery where any positive saving helps); otherwise skip Stage 1 clearing.
  - **Archive-before-clear**: write the full original tool outputs to a Stage 0 compaction archive file *before* replacing each cleared tool message's content with:
    `[Output cleared to save context: <N> bytes. Full output saved in compaction archive <archive_alias_path>; search for tool_call_id <id> or re-run the tool if current state is needed.]`
  - Persist cleared `tool_call_id`s (or `ClearedThrough` metadata) on `ContextCheckpoint` (`agent/context_checkpoint_store.go:16-26`, backward-compatible JSON fields) so subsequent turns rebuilding history from the task store deterministically re-apply the same cleared placeholders without breaking prompt-cache prefix stability on turns where no new compaction occurs!

#### 3. Stage 2 — CJK-aware `wireRatio` calibration, cross-model reset, and anti-thrash state machine

- **Improved token estimator (`estimateMessageTokens`)**:
  - Account for CJK runes (`~2` runes/token) vs ASCII/UTF-8 (`~4` bytes/token), image parts (`1600` tokens placeholder when unmeasured), and per-message/tool-call framing overhead (`+10` per message, `+8` per tool call/result).
- **`wireRatio` calibration & cross-model reset**:
  - Anchor on the latest measured `Usage.InputTokens` (`st.lastMainInputTokens`) against the heuristic estimate of the exact messages sent in that request: when `measured > 0 && estimated >= 8000`, compute `wireRatio = clamp(float64(measured)/float64(estimated), 1.0, 3.0)`.
  - Persist `WireRatio` and `SourceModel` on `ContextCheckpoint` (and `runState`). When the active request model switches across tokenizer families (`SourceModel` family != current model family, e.g. `claude` vs `gemini` vs `gpt`/`o` vs `deepseek` vs `kimi`/`qwen`/`glm`), reset `wireRatio = 1.0`, take `max(anchoredEstimate, fullHeuristicEstimate)`, and clear any anti-thrash suspension.
- **Anti-thrash convergence state machine**:
  - Track `thrashState` (`""` -> `"verify"` right after preventive compaction -> `"suspended"` with `suspendedAtTokens`).
  - On the first measured LLM call after preventive compaction (`"verify"`): if `measured >= trigger`, transition to `"suspended"` at `suspendedAtTokens = measured` instead of re-compacting on the very next step/turn!
  - Re-arm (`"suspended"` -> `""`) only when: (a) context grows past `min(suspendedAt + min(50000, window/10), int(float64(window)*0.95))`, (b) usage drops `< triggerRatio - 0.10`, (c) model family changes, or (d) reactive `llm.IsContextLengthError(err)` fires.

#### 4. Stage 3 — Pre-summary `<identifiers>` extraction & deterministic post-summary gap backstop (`agent/context_compaction_gaps.go`)

- **Pre-summary identifier list**:
  - Before calling `e.requestCheckpoint`, scan `messagesToCompact` (plus the previous checkpoint) for up to `200` concrete handles (7-40 char git hex SHAs, file paths containing `/`, URLs `https?://...`, compound slugs/IDs in backticks) deduplicated by latest mention, and pass them in an `<identifiers>` section of the compaction prompt instructing verbatim preservation of active handles.
- **Deterministic post-summary gap backstop (zero extra mandatory LLM call)**:
  - After `parseCheckpointContent`, verify that:
    1. Open/in-progress handles from the previous checkpoint's `progress.in_progress` / `progress.pending` / `references` and the latest user intent that were missing or abbreviated in the new summary are automatically preserved in `checkpointContent.References` (or `IntermediateResults` / `Summary` hard-facts list, respecting `maxCheckpointJSONBytes`).
    2. Short standing user constraint lines (`<= 200` runes containing standing directives like `must`, `never`, `always`, `do not`, `必须`, `不要`, `禁止`, `切勿`, excluding one-off polite requests) from compacted `user` messages that have `< 60%` token overlap with `checkpointContent.UserIntent` + `Summary` are retained in a compact `constraints` field on `checkpointContent` (backward-compatible optional `[]string`, capped at `20` items / `2048` bytes) and rendered inside the checkpoint envelope.

#### 5. Cut-short persistence & reactive fallback

- Verify and guarantee with unit tests that when `compactContext` succeeds at step `k > 0` (saving to `st.checkpointStore`) and the run is subsequently canceled (`context.Canceled` / `/stop`), hits `DeadlineExceeded`, or fails on a later tool/LLM step, the saved `ContextCheckpoint` in `st.checkpointStore` remains persisted and valid for the next turn (`PrepareHistory` in `internal/contextcheckpoint/history.go`).
- If reactive compaction on `IsContextLengthError` sees `e.requestCheckpoint` itself fail with `IsContextLengthError`, fall back to deterministic truncation/archiving of the oldest compactable blocks (Stage 0 archive + deterministic structural checkpoint from extracted user intent, identifiers, and archive refs) so the turn recovers instead of fatally aborting.

### Scope guard

- Preserve byte-identical prompt-cache prefix invariance on turns where neither Stage 1 clearing nor Stage 2 summarization triggers (`FT346` invariant: `Messages[1..N]` stay byte-identical across non-compacting turns!).
- Keep `ContextCheckpoint` JSON backward-compatible with existing `topics/<key>/context_checkpoint.json` and `work_thread_prefix.json` files on disk.

### Acceptance

- [ ] Compaction writes lossless Markdown archives (stripping >4 KB binary/base64 blobs, enforcing 2 MiB/field, 32 MiB/file, 512 MiB store caps) and embeds up to 10 `<compaction_archives>` alias paths in the checkpoint.
- [ ] Kept-tail old tool-output clearing archives and replaces `>= 600`-byte tool outputs beyond the newest 3 results and `protectTokens`, persists cleared IDs across turns without breaking prompt-cache stability on non-compacting turns, and skips LLM summarization when clearing alone drops below target.
- [ ] CJK-aware `wireRatio` `[1.0, 3.0]` calibrates from measured `InputTokens`, resets on cross-model family switches, and `verify` -> `suspended` anti-thrash prevents back-to-back low-gain compactions when steady-state context exceeds trigger.
- [ ] Pre-summary `<identifiers>` injection and post-summary deterministic gap backstop preserve exact paths/SHAs/URLs and standing user rules (`must`/`never`/`不要`/`必须`), and reactive compaction falls back to deterministic archive-backed checkpointing if the summary request itself overflows.
- [ ] Cut-short mid-turn compactions remain durably persisted when a later step is canceled or errors.
- [ ] Existing `FT346` 10-turn byte-identical prefix tests, `gofmt`, `go vet ./...`, and `go test ./...` pass.
## factory · plan · 2026-12-27 00:28

Behaviour:
1. Before folding messagesToCompact (Stage 2) or clearing old tool outputs (Stage 1), write a lossless Markdown archive under workspace `</home/morph/morta/Codework/mistermorph>/.mistermorph/compaction-archives/<topic_or_run_slug>/<NNNN>-<UTC-ISO-stamp>.md`, else file-cache `</var/cache/morph_nest>/compaction-archives/<topic_or_run_slug>/<NNNN>-<UTC-ISO-stamp>.md`; with neither root, skip disk archiving gracefully. 4-digit monotonic sequence (O_EXCL, dir 0700/file 0600), header with seq/time/count/previous archives (10)/grep-read_file note, per-message role/index/tool name+call id+args/tool result id with dynamic backtick fences, binary stripping (>4000-char data:;base64, / base64 under binary keys -> placeholder), caps 2MiB/field, 32MiB/file, 512MiB total pruning oldest by ModTime. Latest <=10 archive alias paths go into checkpointContent.References.Files (deduped, carrying earlier refs) and a `compaction_archives` note in checkpoint envelope (buildCheckpointMessage) telling model to read_file/grep them for exact details.
2. Stage 1 toolclear (deterministic): keep newest 3 tool results; protect recent up to protectTokens=min(40000,targetLimit/4) walking newest-to-oldest; clear only completed text results beyond that with len>=600 bytes, non-empty ToolCallID, no image parts; require >=8000 estimated-token saving unless reactive context_length_error recovery (any positive saving). Archive full originals first (Stage 0), replace content with the specified "[Output cleared to save context: ...]" placeholder naming archive + tool_call_id. Persist cleared IDs/ClearedThrough on ContextCheckpoint (backward-compatible JSON) so rebuilds deterministically re-apply placeholders without breaking prompt-cache prefix on non-compacting turns. If clearing alone drops below targetTokens, skip the LLM summarization entirely.
3. Stage 2 estimation: CJK-aware estimateMessageTokens (~2 runes/token CJK, ~4 bytes/token ASCII, image 1600 placeholder, +10/msg, +8/tool call/result). wireRatio anchored on lastMainInputTokens vs estimate of exact sent messages when measured>0 && estimated>=8000, clamp [1.0,3.0]; persist WireRatio+SourceModel on ContextCheckpoint and runState; on model-family switch (claude/gemini/gpt-o/deepseek/kimi-qwen-glm) reset wireRatio=1.0, take max(anchored,full heuristic), clear anti-thrash suspension.
4. Anti-thrash: thrashState "" -> "verify" after preventive compaction -> on first measured call with measured>=trigger go "suspended" (suspendedAtTokens=measured) instead of re-compacting. Re-arm only: growth past min(suspendedAt+min(50000,window/10), int(window*0.95)); usage < triggerRatio-0.10; model family change; reactive IsContextLengthError.
5. Stage 3 gaps: before requestCheckpoint, scan messagesToCompact + previous checkpoint for <=200 handles (7-40 hex SHAs, paths with /, https?:// URLs, backtick slugs/IDs) deduped by latest mention, pass as <identifiers> section instructing verbatim preservation. After parseCheckpointContent, deterministically backstop: (a) open handles from previous progress.in_progress/pending/references and latest user intent missing/abbreviated in new summary -> preserve in References/IntermediateResults/Summary respecting maxCheckpointJSONBytes; (b) standing-constraint user lines (<=200 runes, must/never/always/do not/必须/不要/禁止/切勿, excluding one-off polite) with <60% token overlap vs UserIntent+Summary -> constraints []string on checkpointContent (optional, <=20 items/2048 bytes), rendered in envelope. Zero extra mandatory LLM calls.
6. Cut-short & reactive fallback: checkpoint saved at step k persists in checkpointStore across later cancel/deadline/error (assert via test w/ PrepareHistory path). If reactive compaction's requestCheckpoint itself fails IsContextLengthError, fall back to deterministic truncation/archiving of oldest blocks + structural checkpoint (user intent, identifiers, archive refs), no fatal abort.
Edge cases: empty/no roots (skip archive, still compact), first-run (no previous archives/checkpoint), archive write failure (log/skip, never fail compaction), oversized fields (truncate per caps), old checkpoint JSON without new fields (defaults).

Design:
- New files per item naming: agent/context_compaction_archive.go (archive writer+pruning+alias refs), agent/context_compaction_toolclear.go (clearing pass + cleared-ID persistence/reapply), agent/context_compaction_gaps.go (identifier extraction + gap backstop). wireRatio/thrash live in engine runState + checkpoint fields.
- State owner: engine runState for thrash/wireRatio live values; ContextCheckpoint (agent/context_checkpoint_store.go) is durable owner for WireRatio, SourceModel, ClearedToolCallIDs/ClearedThrough, Constraints — all optional/backward-compatible JSON (`omitempty`).
- Invariants: (a) FT346 byte-identical prompt-cache prefix on turns where neither clearing nor summarization triggers — clearing/suspension decisions must not mutate kept history unless a compaction event actually fires; reapplied placeholders must be byte-identical to what was persisted. (b) Archive-before-clear/fold always; archive failure never fails compaction. (c) Checkpoint JSON size cap respected by backstop insertions. (d) No history rewrite outside the compaction event.

Scope:
- In: agent/context_compaction_{archive,toolclear,gaps}.go + engine/checkpoint/blocks integration + tests; estimateMessageTokens replacement.
- Out: config keys (none specified — do not invent config), Console UI, journal_search changes, changes to FT346 append-only semantics beyond the invariants above.

Decisions:
- Thresholds/constants exactly as item specifies (600B, 8000 tokens, protectTokens formula, caps, 200 identifiers, 20/2048 constraints, [1.0,3.0] clamp, 8000 anchor floor) — no tuning.
- Archive-failure default: proceed without archive (log), because compaction must not fail on disk errors; placeholder then omits path only if no archive was written — note in report.
- Model-family mapping: small classifier over model id substrings (claude, gemini, gpt/o-series, deepseek, kimi/qwen/glm), unknown -> its own lowercased id family so unknown-to-known switch still resets.

Checking:
- Unit tests: archive write (seq, perms, caps, binary strip, prune, previous-refs, no-root skip, archive-failure tolerance); toolclear (newest-3 protection, protectTokens boundary, <8000 skip vs reactive, archive-before-clear placeholder, persisted reapply, skip-LLM-when-below-target); estimator (CJK vs ASCII, image, framing); wireRatio anchor/clamp/reset; thrash verify->suspended->rearm (all four conditions); gaps (identifier extraction incl. dedupe/latest, <identifiers> injection, open-handle backstop, standing-rule backstop <=200 runes/60% overlap, caps); cut-short persistence (cancel after compact at step k>0); reactive fallback when summary request overflows.
- Run factory test command: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` (throwaway HOME for scripted tests). Existing FT346 prefix tests must pass unchanged.
- Hand-check: none (no UI change).

## factory · 2026-12-27 01:07
Built on `factory/FT362-lossless-archive-multistage-context-compaction` at `d52634c72` (one commit on origin/master `9c02ea241`).

Stage 0 lossless Markdown archives (pathroots workspace/file-cache, 4-digit monotonic O_EXCL sequence, 0700/0600, dynamic backtick fences, binary/base64 stripping, 2MiB/field + 32MiB/file + 512MiB pruning caps; latest <=10 alias paths in References.Files + compaction_archives envelope note). Stage 1 deterministic kept-tail tool-output clearing (newest 3 + protectTokens=min(40000,targetLimit/4) protected, >=600B/no-image/non-empty ToolCallID, >=8000-token saving unless reactive; archive-before-clear with specified placeholder; ClearedToolCallIDs/ClearedThrough/ClearedToolPlaceholders persisted omitempty and deterministically re-applied; LLM summarization skipped when clearing alone drops below target). Stage 2 CJK-aware estimator (~2 runes/token CJK, ~4 bytes/token ASCII, image 1600, +10/msg +8/tool), wireRatio anchored clamped [1.0,3.0] at measured>0 && estimated>=8000, persisted WireRatio+SourceModel, reset on model-family switch, verify->suspended anti-thrash with the four re-arm conditions. Stage 3 pre-summary <identifiers> (<=200, deduped by latest mention) and post-summary deterministic gap backstop (open handles preserved; standing-rule constraints <=20/2048B, <60% overlap). Reactive fallback: deterministic archive+structural checkpoint if the summary request itself overflows. Cut-short: HistoryCoveredThrough + PrepareHistory fix so a checkpoint saved mid-turn survives cancel/deadline/error into the next turn.

Decisions: thresholds exactly as specified; archive stamp uses compact 20060102T150405Z UTC filenames (full RFC3339 in header); archive slug from topiccontext scope sanitized; Stage-1-only path persists a deterministic structural checkpoint when no prior checkpoint exists; CJK overlap via character bigrams; reactive release target baselined to at least TargetLimit (local rework, rationale in coder report); assistant history messages with tool calls but empty content no longer dropped (local rework in engine.go).

Installs: none.

Tests: factory test command passes (gofmt clean, go vet ./..., go test ./...), including new archive/toolclear/stage2/gaps/external tests and existing FT346 10-turn prefix tests. Manager re-ran the full command in the worktree (GOTOOLCHAIN=auto) — exit 0.

Not checked: live upstream LLM tokenizer behaviour across real provider endpoints (deterministic unit/integration mocks only). No UI changed, so no manual UI check applies.

## factory · review · 2026-12-27 01:13
head: d52634c72b250aba8f79365eaf123b7084a48910
verdict: fix
fix:
- [P1] agent/context_checkpoint_store.go:155, internal/contextcheckpoint/history.go:121: checkpoint saved mid-turn can still be lost on interrupt: (a) first-turn compression covering the current inbound message with no prior history leaves HistoryCoveredThrough empty, so next PrepareHistory finds no unsubmitted inbound and deletes the checkpoint; (b) a second compaction in the same turn overwrites a correct HistoryCoveredThrough with the inbound boundary carried by the old checkpoint. A checkpoint persisted at step k>0 must survive cancel/deadline/error into the next turn in both cases.
- [P1] agent/context_compaction_gaps.go:771,944: standing-rule extraction splits the raw JSON string by newline, but Console/Telegram user text is JSON-encoded in a `text` field (internal/chathistory/prompt.go:15,64) with escaped newlines, so a >200-char multi-line message containing a short standing-rule line (e.g. 禁止修改生产配置) is skipped whole; and JSON-wrapped tool records bypass the HasPrefix exclusion so tool output must/never text can enter Constraints. Extraction must decode channel JSON user text and exclude tool records, preserving real user rules.
- [P1] agent/context_compaction_archive.go:471: any >4000-byte valid JSON is decoded and re-serialized for binary stripping, changing whitespace, key order, escapes and dropping duplicate keys, so archives are not lossless for ordinary large JSON tool outputs (indented config, API responses, logs). Archive must preserve original text except for the specified binary/base64 replacement and explicit caps.
notes:
- [P2] agent/context_compaction_toolclear.go:393: when the history window no longer contains ClearedThrough but the checkpoint is still valid, stopAfterIdx stays -1 and later results reusing an old tool ID are also replaced; deterministic reapply must not clear new results.
- [P2] agent/context_compaction_archive.go:583: strings.ToLower can change UTF-8 byte length (e.g. İ) with inline data URIs, mixing pre/post offsets can truncate wrongly or slice out of range; archive anomalies must never affect compaction.
- [P2] agent/context_compaction_gaps.go:490: valid short SHAs like deadbeef/abcdefa/1234567 are excluded by an extra digit+letter requirement; spec is 7-40 char hex.
- [P2] agent/context_compaction_engine.go:874,1001: near the 64KiB checkpoint cap, appended archive refs and the duplicated-path envelope note can push over the cap and later trimming only constraints cannot fix it, failing compaction.
- [P2] agent/context_compaction_archive.go:138: existing symlinked archive dirs let MkdirAll/Chmod/create act outside the chosen root and chmod pre-existing dirs; new archive ops must stay inside the selected archive root.
- [P3] agent/context_compaction_archive_test.go:354: archive-failure test only asserts main request succeeds, which preventive-compaction failure also permits; assert checkpoint persisted / compressed messages used.
Tests: factory test command passed in review (gofmt clean, go vet, go test ./... exit 0). No P0. Sent back to new/ for fix round 2 (round 1 of max 3).

## factory · 2026-12-27 11:01
Fix round 2 built on `factory/FT362-lossless-archive-multistage-context-compaction` at `adf8f09c4`: merged `origin/master` (`ded54ffa3`, FT360/FT361/FT370, merge commit `df312bb88`, no conflicts), then one fix commit addressing all three P1 findings at root cause plus all P2/P3 notes.

P1-1 mid-turn checkpoint survival: `historyCoveredThroughForSelection` now skips the checkpoint slot when `hasCheckpoint` is true so a second same-turn compaction cannot overwrite `HistoryCoveredThrough` with the inbound boundary on the old checkpoint; legacy checkpoints seed `prevHistoryCovered` from `CoveredThrough`; first-turn mid-turn compactions with no prior history record `agent.ContextCheckpointHistoryStart` (`history:v1:start`), which `PrepareHistory` recognizes as non-outlived without filtering later history. Regression tests cover first-turn interrupt (canceled, deadline_exceeded, step_failure, bystander arrival) and multi-compaction same-turn interrupt.

P1-2 standing-rule extraction: structured `chathistory` envelope decoding (`current_message`, `chat_history_messages`, schema-checked `PromptMessageItem`/`ChatHistoryItem`) before line splitting, so JSON-wrapped multi-line user text with short rules (e.g. 禁止修改生产配置) is preserved; excludes `kind != "inbound_user"` tool records, tool-record intros, system/bot senders and non-chathistory structured JSON tool output. Unit and end-to-end `Engine.Run` tests added.

P1-3 lossless archives: removed generic JSON decode/re-serialize; in-place token scanner splices only >4000-char base64 under binary keys and `data:;base64,` URIs, preserving ordinary large JSON byte-for-byte (whitespace, key order, escapes, duplicate keys). Byte-identical round-trip tests added.

P2/P3 also fixed: toolclear reapply no longer clears reused IDs when `ClearedThrough` left the window; archive lowercasing is byte-preserving (`asciiLowerCopy`) with `recover()` guards so archive anomalies never affect compaction; 7-40 char hex SHAs accepted; checkpoint fitted to envelope budget near the 64KiB cap (`fitCheckpointContentToEnvelopeBudget`); symlinked archive dirs rejected / contained under the selected root and pre-existing `.mistermorph` permissions preserved; archive-failure test now asserts checkpoint persisted.

Decisions: `history:v1:start` marker cannot collide with real `history:v1:<sha256>` boundaries; top-level JSON without channel envelopes is schema-checked before extracting `text`, so tool-output JSON with a `text` field is not mistaken for user rules.

Installs: none.

Tests: factory test command passes (gofmt clean, `go vet ./...`, `go test ./...` exit 0), re-verified by manager in the worktree including the full suite. Not checked: live upstream LLM behaviour (mock clients only). No UI changed.

## factory · review · 2026-12-27 12:11
head: adf8f09c4682629e7559535001cbd1af319fba47
verdict: fix
fix:
- [P1] agent/context_compaction_engine.go:71,402,969: anti-thrash state does not survive across turns. With window 100000 and trigger 16000, a preventive compaction followed by a measured 18827 tokens should suspend at 18827 (re-arm at 28827), but thrashState/suspendedAtTokens live only in the current engineLoopState (and approval-resume snapshot), and the wireRatio calibrated by that measured call is never written back to the checkpoint (ContextCheckpoint has WireRatio/SourceModel but no thrash fields; initLoopCompactionState only restores WireRatio). A following Engine.Run at 18850 tokens re-invokes the summarizer. The same session must keep honoring the four re-arm conditions across turns, and the latest valid wireRatio must be retained.
notes:
- [P2] internal/contextcheckpoint/history.go:132: first-turn `history:v1:start` marker never expires once the original message normally enters history; with history sliding from [a,b] to [b,c], a checkpoint covering `a` is still kept. Preserve interrupt recovery without losing normal history-window expiry semantics.
- [P2] agent/context_compaction_archive.go:641: a long data URI embedded inside a single JSON string still causes the whole string to be re-encoded after recursive replacement (e.g. `\u003c`/`\u003e` become `<`/`>`), so the archive is not byte-preserved outside the specified binary replacement/caps.
- [P3] agent/context_compaction_stage2_test.go:165: existing anti-thrash tests verify the four re-arm conditions on a single engineLoopState but do not cover two consecutive Engine.Run calls sharing a checkpoint.
Round-1 P1 recheck: P1-1 resolved (`agent/context_checkpoint_store.go`, `internal/contextcheckpoint/history.go`; first-turn/same-turn interrupt tests pass), P1-2 resolved (`agent/context_compaction_gaps.go` channel-JSON decoding + tool-record exclusion tests pass), P1-3 resolved for ordinary large JSON (`TestCompactionArchivePreservesLargeIndentedJSONVerbatimAndStripsBinaryInPlace` passes; remaining embedded-string re-encode issue is the P2 above). Round-1 P2/P3 regression tests pass.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (exit 0) in coder review and manager re-run in throwaway HOME; targeted regression tests ran 3x. No installs. Not checked: live LLM metering/overflow (mock clients only). Sent back to new/ for fix round 3 (round 2 of max 3).

## factory · plan · 2026-12-27 15:00

Replan (fix round 3):
Root cause: anti-thrash state (thrashState, suspendedAtTokens) and the wireRatio calibrated from a measured call after preventive compaction live only in engineLoopState. At turn end they are discarded; ContextCheckpoint persists WireRatio/SourceModel only as written at compaction time, and initLoopCompactionState restores WireRatio but not thrash fields (they do not exist on the checkpoint). So the next Engine.Run re-compacts despite suspension, and a newer measured wireRatio is lost if no compaction rewrites the checkpoint.

What part of earlier plan this replaces: Design's durable-owner split — ContextCheckpoint must also durably own thrash state, and measured-call calibration must write back to the checkpoint store (not only to in-memory runState). Behaviour/Design/Scope/Decisions/Checking below replace the corresponding parts of the 2026-12-27 00:28 plan; everything else in that plan stands.

Updated Design:
- ContextCheckpoint (backward-compatible omitempty JSON): add thrash fields, e.g. ThrashState (`verify`/`suspended`, empty = none) and SuspendedAtTokens (int, 0 when not suspended). Keep WireRatio/SourceModel as the durable calibrated values.
- initLoopCompactionState restores thrashState/suspendedAtTokens from the loaded checkpoint (with existing model-family reset clearing them), exactly as it restores WireRatio.
- Write-back points: (1) when a measured call calibrates wireRatio (anchor in the measured-call path) and/or transitions thrashState verify->suspended or clears it on re-arm conditions observed outside a compaction, persist the updated checkpoint fields to st.checkpointStore promptly — do not wait for the next compaction. Preserve all other checkpoint fields; respect any existing save/load locking and checkpoint size caps. (2) Compaction-time writes (existing lines constructing ContextCheckpoint with SourceModel/WireRatio) must also carry current thrashState/suspendedAtTokens (verify after preventive compaction; cleared/reset on family switch).
- Invariants: FT346 byte-identical prompt-cache prefix on non-compacting turns unchanged (persisting checkpoint metadata must not rewrite kept history; checkpoint file is already rewritten at compaction today — a metadata-only write-back must not change message reconstruction bytes). Cross-turn tests: two consecutive Engine.Run calls sharing a checkpoint store; window 100000 trigger pattern from review (preventive compaction, measured 18827 >= trigger, suspendedAtTokens=18827, re-arm at 28827); next Run at 18850 must NOT re-invoke summarizer; then verify each re-arm condition (growth past ceiling, usage < triggerRatio-0.10, model-family change, reactive context-length error) still works across turns; verify latest wireRatio retained across turns (calibrated after compaction, read back next Run).

Updated Scope: agent/context_checkpoint_store.go (fields), agent/context_compaction_engine.go (restore + write-back + compaction writes), tests in agent/context_compaction_stage2_test.go and/or engine tests. No history.go changes unless strictly required for the P2 below; no config/UI.

Decisions: field names/types are manager defaults — coder may choose names consistent with existing json tags, must note them. Write-back timing: persist at the moment thrash/wireRatio changes on a measured call (simplest correct), not deferred to turn end (turn may be cut short). If checkpointStore is nil, in-memory behaviour unchanged. P2 notes in latest review: fix if root-cause-adjacent and low-risk (history:v1:start expiry; embedded data-URI string re-encode byte preservation in archive); otherwise note as left. P3 is the cross-turn test itself.

## factory · 2026-12-27 15:00
Fix round 3 built on `factory/FT362-lossless-archive-multistage-context-compaction` at `2b99611e1` (one fix commit on round-2 head `adf8f09c4`; `origin/master` already merged, no conflicts).

P1 (anti-thrash across turns): `ContextCheckpoint` now durably carries `ThrashState` (`thrash_state`) and `SuspendedAtTokens` (`suspended_at_tokens`), validated on load, alongside `WireRatio`/`SourceModel`. `initLoopCompactionState` restores them (cleared on model-family switch). Compaction-time writes persist verify/suspended state with the checkpoint; a new `persistCheckpointCompactionMetadata` write-back persists calibrated `wireRatio` and thrash transitions/clears promptly on measured calls and on non-compacting/cut-short/reactive paths, preserving all other fields, revision locking, and FT346 prefix invariance (write-backs only when a valid checkpoint already exists; `DeadlineExceeded` detaches cancel, `Canceled` does not).

Both P2 notes fixed: (a) `history:v1:start` now promotes once the covered message enters history and anchors to `history:v1:before:<first_boundary>` for interrupted first turns, so sliding-window expiry works again (test: `TestPrepareHistoryExpiresFirstTurnStartCheckpointOnceWindowSlides`); (b) embedded data URIs inside JSON strings are spliced in place via decoded-to-raw offset mapping, keeping surrounding escapes (`\u003c`, `\/`, surrogates) byte-identical (test: `TestCompactionArchivePreservesEscapesAroundEmbeddedDataURIAndNestedJSONInPlace`).

Cross-turn tests: two consecutive `Engine.Run` calls sharing a checkpoint (window 100000, trigger 16000, measured 18827 -> suspended at 18827, next Run at 18850 does not re-invoke the summarizer), all four re-arm conditions across turns, and post-compaction `wireRatio` retention across a cut-short turn — via strict JSON round-trip and on-disk `FileStore`.

Decisions: field names `thrash_state`/`suspended_at_tokens`; metadata write-back gated on an existing valid checkpoint so no checkpoint is fabricated for prefix-only runs; same-family `SourceModel` change alone does not trigger a write-back.

Installs: none (pinned go1.27.5 toolchain/modules fetched into throwaway HOME under TMPDIR).

Tests: factory test command passes (gofmt clean, `go vet ./...`, `go test ./...` exit 0), re-verified by manager in the worktree in a throwaway HOME; targeted suites also passed at -count=3 in coder run. Not checked: live upstream LLM tokenization / context-length responses (mock clients only). No UI changed.

## factory · review · 2026-12-27 16:15
head: 2b99611e119a6553b1235fd6f7fbf632f149e85c
verdict: pass
notes:
- [P2] agent/context_compaction_gaps.go:595,671: near the 64KiB cap the first trimming pass is called without requiredFiles, so it can drop already-validated image references that later passes cannot restore; capacity trimming must always preserve required file references.
- [P3] agent/context_compaction_archive.go:680,952: a JSON string containing only a long data URI plus surrounding whitespace is replaced whole after TrimSpace, losing the original whitespace and its escaping; only the binary content should be replaced.
- [P3] agent/context_compaction_engine.go:232: float error makes 20000*(0.80-0.10) evaluate as 14000.000000000002, so usage exactly 14000 wrongly re-arms; the re-arm condition must stay strictly below the threshold.
Tests: factory test command passed in coder review (179 packages ok, 21 no-test, 0 fail) and manager re-run in throwaway HOME (exit 0); targeted cross-turn/FileStore/mid-turn/archive/FT346 regressions passed at -count=3 (48/48). Prior P1s rechecked resolved: cross-turn anti-thrash/wireRatio persistence, history:v1:start expiry, embedded data-URI escape preservation, plus round-1 mid-turn survival, channel-JSON rule extraction, and lossless large-JSON archive. Installs: none. Not checked: live upstream tokenization/metering and context-overflow responses (mocks only); not all four re-arm conditions were re-verified via on-disk FileStore (strict JSON round-trip covered). No P0/P1; moved to ready/.

## factory · 2026-12-27 18:01
Merged into `master` at `6a6dc7ce20f19f012b5ab224c9ecf1eebb764386`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT362-lossless-archive-multistage-context-compaction` not deleted (ship has no `clean` action).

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

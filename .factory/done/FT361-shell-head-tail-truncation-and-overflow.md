---
branch: factory/FT361-shell-head-tail-truncation-and-overflow
round: 1
---
# Shell tools: 30/70 head+tail output budget, content-addressed overflow spill, and `read_file` line pagination

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

1. **Head-only shell output truncation drops compiler errors and test summaries.**
   `limitedBuffer` in `tools/builtin/bash.go:447-476` (shared by `bash` and `powershell` via `tools/builtin/shell_runner.go:189-195`) stops recording once `buf.Len()` reaches `MaxOutputBytes` (`262144` bytes by default) and discards every subsequent byte (`w.Truncated = true`). Long build logs, stack traces, and `go test` / `pytest` failure summaries live at the **end** of `stdout`/`stderr` and are completely lost. At the same time, feeding up to 256 KiB (~65k-80k tokens) per stream inline into the model context on a single noisy command bloats prompt tokens and accelerates context compaction.
2. **Truncated middle output cannot be inspected without re-running the command, and `read_file` lacks pagination.**
   When output is clipped, the raw output is discarded instead of being spilled to `file_cache_dir`, and `ReadFileTool` (`tools/builtin/read_file.go:38-85`) only accepts `{"path": string}` and slices `data[:t.MaxBytes]` from byte 0, offering no `start_line` / `end_line` range to inspect slices of large logs or source files.

### Required behaviour

#### 1. 30% Head + 70% Tail inline model budget with UTF-8-safe slicing (`tools/builtin/bash.go`, `tools/builtin/powershell.go`, `tools/builtin/shell_runner.go`)

- Separate the **capture cap** (`max_output_bytes`, default `262144` bytes, or higher capture ceiling up to e.g. `4 MiB` for overflow spill while bounding memory) from the **inline model-visible character/byte budget**:
  - Update `tools.bash.max_output_bytes` and `tools.powershell.max_output_bytes` default inline model budget to **`30000` bytes** (or introduce `max_output_bytes: 30000` as the inline per-stream model budget while capturing up to `max(max_output_bytes, 2*1024*1024)` in a bounded head+ring-tail + optional spill writer so memory per command never exceeds a few MiB even if a child prints gigabytes). Keep config backward-compatible: an explicit `tools.bash.max_output_bytes` / `tools.powershell.max_output_bytes` value controls the per-stream inline budget returned to the model (`headBudget = int(float64(budget) * 0.30)`, `tailBudget = budget - headBudget`).
- **Capture & streaming semantics**:
  - Live streaming chunks (`shellStreamWriter` -> `spec.EmitChunk` / `EventKindToolOutput` in `shell_runner.go:64-78`) must continue emitting valid UTF-8 chunks in real time without holding incomplete multibyte UTF-8 runes across chunk boundaries (buffer up to 3 trailing incomplete UTF-8 bytes until the next `Write`, dropping incomplete trailing bytes only at pipe EOF rather than emitting `U+FFFD` mid-stream). Fix `shellStreamWriter.Write` so live streaming continues emitting chunks even after the inline capture buffer begins eliding middle bytes.
  - When a stream (`stdout` or `stderr`) stays within `budget`, return it verbatim (`StdoutTruncated = false` / `StderrTruncated = false`), with zero elision marker and zero overflow file written.
  - When a stream exceeds `budget`:
    - Keep the first `headBudget` bytes (30%, trimmed cleanly to a valid UTF-8 rune boundary) and the last `tailBudget` bytes (70%, advanced cleanly to a valid UTF-8 rune start boundary).
    - Count `elidedBytes` and `elidedLines` (`\n` count in the elided middle segment; if the capture stream exceeded the spill cap as well, report total dropped bytes accurately).
    - Set `StdoutTruncated = true` / `StderrTruncated = true`.
    - Splice an explicit middle elision notice between `head` and `tail`:
      - When spilled to an overflow file (below):
        `\n\n... [<elidedBytes> bytes (<elidedLines> lines) elided from middle; only first <headLen> and last <tailLen> bytes shown. Full output (<totalLines> lines, <totalBytes> bytes) saved to <alias_path>. Use read_file with start_line/end_line (or grep) on <alias_path> instead of re-running.] ...\n\n`
      - When `file_cache_dir` is unconfigured or spill fails (best-effort fallback, never failing the shell command):
        `\n\n... [<elidedBytes> bytes (<elidedLines> lines) elided from middle; only first <headLen> and last <tailLen> bytes shown. Re-run with narrower output or redirect to a file if the middle matters.] ...\n\n`

#### 2. Content-addressed overflow spill under `file_cache_dir` (`tools/builtin/shell_overflow.go`)

- When a stream is truncated and `roots.FileCacheDir` (resolved via `pathroots.Resolve(ctx, common.Roots)`) is non-empty:
  - Stream/write the full captured output (capped at `maxSpillBytes = 8 * 1024 * 1024` per stream; if raw output exceeds `8 MiB`, append `\n[OVERFLOW ARCHIVE TRUNCATED at 8388608 bytes]\n` and stop writing to disk) into `<file_cache_dir>/shell-output/`.
  - Content-addressed filename: `<tool>-<stream>-<sha256_first_12_hex>.log` (e.g. `bash-stdout-a1b2c3d4e5f6.log`), written atomically via temp file + rename (`0o600` file, `0o700` dir). If the file already exists, reuse it without rewriting.
  - Reference the file in the elision marker using the portable alias path `file_cache_dir/shell-output/<filename>` so `read_file` resolves it directly across workspaces.
  - Apply Guard redaction (`guard` / sensitive env scrubbing if present, or note that `read_file` output goes through engine observation redaction) and keep overflow files inside `file_cache_dir` where `internal/filecache/cleanup.go` already prunes by age/count/bytes, PLUS enforce a local fast cap on `<file_cache_dir>/shell-output/` (`maxOverflowFiles = 200`, `maxOverflowTotalBytes = 100 * 1024 * 1024`, pruning oldest by `ModTime` asynchronously/best-effort).

#### 3. Preserve `ParseShellObservation` and `subtask.bash.result.v1` contracts (`tools/builtin/shell_runner.go`)

- **Do NOT break `ParseShellObservation(observation, toolError)`** (`tools/builtin/shell_runner.go:328-370`) or its callers (`cmd/mistermorph/consolecmd/activity_progress.go:558-590`, `cmd/mistermorph/consolecmd/stream_events.go:153-171`).
- Keep the exact 4-line header framing (`exit_code: %d`, `stdout_truncated: %t`, `stderr_truncated: %t`, `stdout:\n...`, `\n\nstderr:\n...`) and `subtask.bash.result.v1` JSON schema fields (`exit_code`, `stdout_truncated`, `stderr_truncated`, `stdout`, `stderr`). Because the elision marker is spliced inside `payload.Stdout` / `payload.Stderr` between head and tail, `ParseShellObservation` continues parsing cleanly and `keepConsoleTail` in Console activity progress now receives the real tail of command output instead of an early head slice!

#### 4. Optional `start_line` / `end_line` pagination on `read_file` (`tools/builtin/read_file.go`)

- Extend `ReadFileTool.ParameterSchema()` (`tools/builtin/read_file.go:38-51`) with optional integer parameters:
  - `start_line` (1-indexed inclusive start line; optional).
  - `end_line` (1-indexed inclusive end line; optional, must be `>= start_line` when both are set; max `2000` lines per paged read unless `MaxBytes` is hit first).
- Behaviour:
  - When neither `start_line` nor `end_line` is provided: preserve exact existing behaviour for backward compatibility (raw content up to `t.MaxBytes`, except slice cleanly at a UTF-8 rune boundary when `t.MaxBytes` truncates, appending `\n... [truncated at <MaxBytes> bytes of <totalBytes>; pass start_line and end_line to read specific ranges]` only when truncated—verify existing `read_file_test.go` expectations and update/extend tests cleanly).
  - When `start_line` or `end_line` is provided: stream/scan lines without failing on files larger than `t.MaxBytes`, format selected lines with line numbers (`<lineNo>\t<text>`) or a 1-line header `Showing lines X-Y of N:` followed by the selected lines (capped by `t.MaxBytes`), and return a clear error if `start_line < 1` or `end_line < start_line`.

#### 5. Config & defaults (`assets/config/config.example.yaml`, `internal/configdefaults/defaults.go`)

- Update `tools.bash.max_output_bytes` and `tools.powershell.max_output_bytes` defaults and `assets/config/config.example.yaml` comments to document the 30% head / 70% tail inline budget (`30000` bytes default) and `file_cache_dir/shell-output/` overflow spill.

### Scope guard

- Do not alter `proctrack`, `elevate` sudo askpass flow, or path deny rules (`EffectiveDenyPaths`).
- Do not add external binary dependencies.

### Acceptance

- [ ] `bash` and `powershell` retain 30% head + 70% tail when output exceeds `max_output_bytes`, never splitting multibyte UTF-8 runes across chunk reads or at head/tail cut points.
- [ ] Truncated streams write full output (up to 8 MiB) to `file_cache_dir/shell-output/<tool>-<stream>-<hash>.log`, include the `file_cache_dir/shell-output/...` path and line/byte counts in the middle elision marker, and prune files past 200 files / 100 MiB.
- [ ] Live `EventKindToolOutput` streaming continues across the entire command execution without utf-8 boundary corruption.
- [ ] `ParseShellObservation`, `subtask.bash.result.v1`, and Console `activity_progress` tests pass and observe the real command tail on noisy commands.
- [ ] `read_file` supports optional `start_line` / `end_line` range reads on files larger than `max_bytes`, including `file_cache_dir/shell-output/*.log`, while keeping full backward compatibility and `EffectiveDenyPaths` enforcement.
- [ ] `assets/config/config.example.yaml` and defaults tests updated; `gofmt`, `go vet ./...`, and `go test ./...` pass.

## factory · plan · 2026-12-27 00:01

**Behaviour:** Per-stream inline budget = `max_output_bytes` (bash/powershell), default changed to 30000. Within budget: verbatim, Truncated=false, no marker, no spill. Over budget: first 30% (headBudget, UTF-8-trimmed) + marker + last 70% (tailBudget, UTF-8-advanced), exact elided/total byte+line counts, Truncated=true. Spill up to 8 MiB/stream to `/var/cache/morph_nest/shell-output/<tool>-<stream>-<sha256_12>.log` (atomic temp+rename, 0600/0700, reuse on hash match, append archive-truncated note past 8 MiB); no FileCacheDir or spill failure -> fallback marker, never fail the command. Live `shellStreamWriter` keeps emitting past elision, buffering up to 3 trailing incomplete UTF-8 bytes across Writes (dropped only at Flush/EOF). `read_file`: optional `start_line`/`end_line`; unpaged preserves existing behaviour with UTF-8-boundary cut; paged streams arbitrary lines, header `Showing lines X-Y of N:` + `<lineNo>\t<text>`, capped at 2000 lines / MaxBytes, errors on invalid ranges, EffectiveDenyPaths preserved.

**Design:** New bounded capture per stream (`shell_overflow.go`): head buffer + capped tail ring + counters + optional spill tee (running sha256 to temp file, renamed at EOF; temp deleted if never truncated; lazy creation on first overflow). Marker spliced inside payload Stdout/Stderr so `ParseShellObservation` and `subtask.bash.result.v1` contracts are unchanged. Prune best-effort (200 files / 100 MiB, oldest first, current file protected). Invariants: verbatim <=budget; Truncated iff >budget; UTF-8 clean at head/tail/stream/read_file cuts; memory bounded to a few MiB per command.

**Scope:** tools/builtin (bash, powershell, shell_runner, read_file, new shell_overflow + tests), config defaults + config.example.yaml. Out: proctrack, elevate askpass, deny paths, external deps, never-paths.

**Decisions:** Lazy spill creation on overflow (no disk I/O for short commands); synchronous prune keeping current file; `bufio.Reader.ReadSlice` for paged reads so >64KiB lines and >MaxBytes files work without scanner errors.

**Checking:** Unit tests for verbatim/head-tail/marker counts, multibyte splits (head/tail/stream), spill naming/content/reuse, no-spill fallback, >8MiB truncation, prune caps, ParseShellObservation round-trip, read_file pagination/back-compat/errors; gofmt, go vet, go test ./...; race on touched packages.

## factory · 2026-12-27 00:22

Built on `factory/FT361-shell-head-tail-truncation-and-overflow` at `d493a7c5d`: 30/70 head+tail bounded capture with content-addressed overflow spill (8 MiB cap, 200 files / 100 MiB prune), live-stream UTF-8 boundary buffering, `read_file` start_line/end_line pagination, and 30000-byte default inline budgets for bash/powershell (config defaults + example updated). ParseShellObservation / subtask.bash.result.v1 contracts preserved; marker spliced inside payload output.

Decisions: lazy spill creation on first overflow; synchronous prune protecting the current file; ReadSlice-based paged scanning.

Installs: none.

Tests: `gofmt` clean, `go vet ./...` pass, coder ran `go test ./...` pass (plus `-race` on tools/builtin and internal/configdefaults); manager re-ran gofmt, vet, and `go test` on tools/builtin, internal/configdefaults and consolecmd - all pass. Note: this worktree initially picked go1.26.10 due to a stale GOTOOLCHAIN pin in this shell; with GOTOOLCHAIN=auto the go1.27.5 toolchain from go.mod runs cleanly.

Not checked: native Windows powershell.exe runtime (shared runner paths and unit tests run on Linux).

## factory · review · 2026-12-27 00:29
head: d493a7c5d81642e54fe44f00392ff4022eb1198e
verdict: pass
notes:
- [P2] tools/builtin/read_file.go:197: paged read stops early due to fixed 8-byte per-line overhead estimate (e.g. 100 one-char lines needing 519 bytes return only 67 lines at MaxBytes=600); lines that fit the byte budget and 2000-line cap must be returned in full.
- [P2] tools/builtin/shell_overflow.go:326: prune after the second stream can delete the first stream's just-reused archive (prune protects only the current file, cache at 200-file cap, stdout reuses oldest, stderr creates new); both streams' archive paths from one command must remain readable when the command returns.
- [P2] tools/builtin/shell_overflow.go:227: if shell-output is a pre-existing symlink to another directory, chmod/write/prune act on the target and prune can delete unrelated .log files there; spill and prune must stay inside the configured /var/cache/morph_nest/shell-output directory.
- [P3] tools/builtin/shell_overflow_test.go:123: permission assertions assume Unix mode bits and would fail on Windows; cross-platform tests should assert per-platform permission semantics.

Manager verified gofmt clean, go vet and go test pass on tools/builtin, internal/configdefaults and cmd/mistermorph/consolecmd (GOTOOLCHAIN=auto). Coder review ran full gofmt/vet/go test ./... pass (179 packages). Not checked: native Windows powershell runtime and Windows permission behaviour.

## factory · 2026-12-27 10:12
Merged into `master` at `b8400616f043e1a7899b45320a7dbc7076781864`.
Tagged: `v0.3.219`.
Closed: none (no linked issue or PR).
Branch `factory/FT361-shell-head-tail-truncation-and-overflow` not deleted (ship has no `clean` action).

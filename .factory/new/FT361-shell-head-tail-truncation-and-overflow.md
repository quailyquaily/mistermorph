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

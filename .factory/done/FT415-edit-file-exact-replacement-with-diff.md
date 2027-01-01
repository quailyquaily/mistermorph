---
branch: factory/FT415-edit-file-exact-replacement-with-diff
round: 1
---
# edit_file tool: exact replacement edits returning a line-numbered diff

## lyric · 2027-01-01 08:48

Morph can overwrite a whole file with `write_file` (`tools/builtin/write_file.go`, `mode: overwrite|append`) but has no targeted edit: patching one function means re-sending the entire file and usually re-reading it afterwards. Add an `edit_file` tool in the Oppi style (https://huggingface.co/blog/harness-hub/introducing-oppi-a-pi-plugin-optimized-for-the-har), fitted to Morph's existing path rules.

### Scope

1. New built-in tool `edit_file` (`tools/builtin/edit_file.go`, registered and wired exactly like `write_file`: same construction sites, config enable/max-bytes behaviour, deny/root resolution via `ResolveWritePath` semantics, and tool-catalog exposure). Parameters:
   - `file_path` (required): same resolution and safety rules as write_file (workspace/file-cache/file-state roots, aliases, deny paths).
   - `edits` (required, non-empty array): each item is `{"old": string, "new": string}` with optional `"replace_all": boolean` (default false).
   - Require `old` to be non-empty. Without `replace_all`, `old` must occur exactly once in the current text; zero or multiple occurrences is an error naming the edit index and occurrence count. With `replace_all`, every occurrence is replaced.
   - Apply edits sequentially against the evolving text, but write the file only if every edit succeeds (atomic: any failure leaves the file untouched). A missing file is an error, never a silent create.
   - Enforce the same byte limits as write_file on the result (and a sane cap on the number/size of edits); oversize is an error before writing.
2. Result: on success return JSON like write_file's, plus a unified-style diff of the change with line numbers (hunks with the usual `@@ -a,b +c,d @@` headers, `+`/`-` lines), capped so a huge edit cannot flood context (truncate the diff with an explicit note when it exceeds the tool's output budget). The diff lets the model verify the edit without re-reading the file.
3. Errors are plain, specific strings (edit index, expected/found counts, path) — the model must be able to correct `old` from the message alone.

### Acceptance

- Tests: single exact replacement succeeds and returns a diff whose `-`/`+` lines and line numbers match the change; multiple edits apply in order; `replace_all` replaces every occurrence; missing `old` and ambiguous `old` (2+ occurrences without `replace_all`) fail with the file byte-identical afterwards; a failing second edit writes nothing; empty `old`, empty `edits`, and a nonexistent file are errors; paths outside the allowed roots are refused as write_file refuses them.
- The tool surfaces wherever write_file surfaces (check registration, config defaults/example config if write_file has dedicated keys, and docs that enumerate built-in tools), without removing or changing write_file.
- Run the repository test command from factory.toml. No never paths.

### Out of scope

- Fuzzy/line-based matching, regex replacement, append mode, or creating new files. Changing write_file's overwrite behaviour.

## factory · plan · 2026-01-01 09:45
**Behaviour:** `edit_file` mirrors `write_file` construction, config and path resolution (`ResolveWritePath`). `file_path` required; `edits` required non-empty array of `{old, new, replace_all?}`. `old` non-empty; without `replace_all` it must occur exactly once in the evolving text, with `replace_all` every occurrence is replaced. Edits apply sequentially in memory; the file is written only if every edit succeeds. A missing file is an error, never a create. Disabled tool errors naming `tools.edit_file.enabled=true`.
**Design:** New `tools/builtin/edit_file.go` (`EditFileTool{Enabled, MaxBytes, Roots}`, same default 512 KiB as write_file). State is only the in-memory text during one call — atomicity across failures is the single-write-at-end invariant. Result JSON mirrors write_file plus `edits`, `replacements`, `diff` (unified hunks, `@@ -a,b +c,d @@`, 3 context lines) and `diff_truncated`; diff capped (32 KiB, truncated on a line end with an explicit note) so a huge edit cannot flood context. Errors name edit index, path, and found vs expected counts.
**Scope:** Tool + tests; wiring wherever write_file surfaces (static registration, tool catalog, config defaults/example/settings fields, param aliases, docs enumerating built-in tools). Out: fuzzy/regex matching, append, create, changing write_file, Console UI settings for the new tool.
**Decisions:** Independent `tools.edit_file.enabled/max_bytes` keys defaulting like write_file's (true / 512 KiB) so it surfaces wherever write_file does without coupling the two. Missing `new` treated per coder implementation and noted in the build report. `file_write_guard` left unchanged unless inspection shows it covers updates, since edit_file cannot create files.
**Checking:** New `edit_file_test.go` for every acceptance bullet (single/multiple/order, replace_all, missing & ambiguous old byte-identical afterwards, failing second edit writes nothing, empty old/edits, nonexistent file, outside-roots refusal, diff line numbers); registration mirror test; factory test command `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`; hand-check diff hunk numbers at first/middle/last lines.

## factory · 2026-01-01 09:52
Built on `factory/FT415-edit-file-exact-replacement-with-diff` at fec740fe2. New `edit_file` tool in `tools/builtin/edit_file.go` with tests: exact replacements applied sequentially in memory and written once, errors naming edit index/path/counts (ambiguous `old` also lists occurrence start lines), unified line-numbered diff capped at 32 KiB with explicit truncation note. Wired like `write_file`: static registration, tool catalog, config defaults (`tools.edit_file.enabled=true`, `max_bytes=524288`), settings fields, example config, param aliases, and docs (`docs/tools.md`, vitepress guides, AGENTS.md list).

Decisions beyond the plan: `edit_file` refuses `read_file` deny paths plus always-protected state files (its diff/errors reveal contents; `write_file` has no deny list) — this is stricter than write_file where tests compare refusal text. Missing `new` is an error (`""` deletes); `old == new` is an error. At most 100 edits; `max_bytes` caps the input file, each old/new, and the result, checked before writing. File mode preserved. Plugins: tool reaches hooks as `Edit`, and allowlist/`disabledTools` entries for `Edit`/`MultiEdit` now also cover it (three existing plugin test expectations updated). Tool-name repair maps `edit`, `multiedit`, `str_replace`, `replace_in_file`, `patch_file` to `edit_file` (bare `patch` not mapped). `file_write_guard` unchanged (edit_file cannot create files). No Console Settings toggle was added (out of scope); the tool is on by default via config.

Tests: factory command passed in full during the build (`gofmt` clean, `go vet ./...` ok, `go test ./...` exit 0, 178 packages ok, with the pinned Go 1.27.5 toolchain and a throwaway HOME); after one follow-up diff-escaping fix the targeted packages (`tools/...`, `toolsutil`, `toolschema`, `solo`) were re-run ok and re-verified by the manager (`gofmt`, vet and edit_file tests). Not checked: a live LLM calling the tool; the Console test suite (no Console files changed).

## factory · review · 2027-01-01 10:09
head: fec740fe26e0622ad6520a89826dc15e0502599f
verdict: pass
notes:
- [P2] tools/builtin/edit_file.go:156: a symlink inside an allowed root pointing outside it is checked against the deny list but not re-checked against the roots after EvalSymlinks; the lexical path is inside the root, so this matches write_file/read_file on base (neither re-checks the real path against roots) and does not break an existing guarantee — hardening it for edit_file only, as image tools and contacts_send_file already do for their paths, would be a consistent improvement, not a regression fix.
- [P2] tools/builtin/edit_file.go:208: os.WriteFile truncates the target first, so a mid-write failure (e.g. disk full) can leave it empty or partial; the requested atomicity is that a failed edit writes nothing, and write_file on base uses the same single WriteFile — a same-directory temp file plus rename preserving mode would harden this without changing the plan's single-write-at-end invariant.
- [P2] cmd/mistermorph/chatcmd/tui_activity.go:77: the chat snapshot reads the whole file with os.ReadFile before edit_file can refuse an oversize file; this is the pre-existing write_file snapshot path on base, extended to edit_file unchanged, so it is not a branch regression.
- [P2] tools/builtin/edit_file.go:180: strings.Count counts non-overlapping occurrences, so {'aa'} in "aaa" counts as one unique match; the overlapping-occurrence semantics are implicit and untested.
- [P3] tools/builtin/edit_file.go:536: the truncation note is appended after the 32 KiB body, so a truncated diff can exceed EditFileMaxDiffBytes by the note's length.
Review: coder (Codex) ran the full factory test command (gofmt clean, go vet, go test ./... — 178 packages ok) and git diff --check; the manager re-ran the edit_file tests. The coder raised the two items above as P1; the manager downgraded them to notes per the review rules (baseline parity with write_file/base and the P1 threshold), so the verdict is pass. No files changed, no installs, nothing written outside the worktree/TMPDIR.

## factory · 2027-01-01 14:11
Merged into master at fc7f274e2de599134f033eb542f3c564a76c5a9b. Tagged v0.3.232. Nothing closed (no linked issue or PR); factory/ branch not deleted (ship has no clean action).

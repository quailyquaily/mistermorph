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

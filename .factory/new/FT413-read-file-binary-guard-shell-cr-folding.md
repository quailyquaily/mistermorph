# read_file binary guard and shell output CR folding

## lyric · 2027-01-01 08:48

Port two Oppi harness details (https://huggingface.co/blog/harness-hub/introducing-oppi-a-pi-plugin-optimized-for-the-har) that Morph lacks. Verified against origin/master: `tools/builtin/read_file.go` returns raw bytes as text up to `tools.read_file.max_bytes` (default 256 KiB), and `tools/builtin/shell_overflow.go` already captures a 30% head + 70% ring tail with spill-to-file, but trims only partial UTF-8 at the cut and never folds `\r` progress updates.

### Scope

1. `read_file` binary/image guard (`tools/builtin/read_file.go`, both unpaged and paged paths):
   - Sniff content before returning text: read a bounded prefix (8 KiB is enough) and refuse when it contains a NUL byte or sniffs as a known binary/image type. Extension alone is not sufficient (renamed files) and must not be the only signal.
   - The refusal error names the path, its size when known, and the detected kind (e.g. binary or image/png), and tells the caller how to proceed (use the image/attachment tools for images; use bash for binary inspection). It must not return partial garbage bytes.
   - Genuine text is unaffected: UTF-8/ASCII text, including files with no trailing newline and large text files, reads and truncates exactly as before. Empty files are not binary.
2. Shell inline-output folding (`tools/builtin/shell_overflow.go` Finalize, shared by bash and powershell through `shell_runner.go`):
   - Fold carriage returns in the inline string returned to the model: within each line, content before a `\r` is overwritten by the segment after it, so progress bars (`10%\r20%\r100%`) collapse to the final segment instead of flooding context. The spill archive on disk stays byte-for-byte raw; totals and byte/line counts are unchanged.
   - When output is truncated, align the elision cuts to line boundaries: cut the head back to its last newline and advance the tail past its first newline (unless that would empty a side that has content), keeping the existing `trimUTF8Tail`/`trimUTF8Head` partial-rune handling and the elided-bytes/lines marker arithmetic correct.
   - Non-truncated output under budget gets the `\r` folding only; no other reformatting.

### Acceptance

- Tests: PNG magic bytes and a NUL-containing file are refused by read_file (paged and unpaged) with the path/type in the error and no binary bytes returned; plain text and a text file with CRLF line endings still read normally.
- Tests: shell capture of `a\rb\n` progress-style input yields the folded inline result while the spill file (when over budget) keeps the raw bytes; over-budget output starts/ends its kept head/tail on line boundaries and the marker's elided counts still sum to the true totals.
- Run the repository test command from factory.toml. No config keys, no prompt changes, no changes to never paths.

### Out of scope

- Changing the 30/70 split, the 30_000-byte inline budget, spill caps, or truncation limits. Cutting the system prompt or tool set down to Oppi's benchmark shape.

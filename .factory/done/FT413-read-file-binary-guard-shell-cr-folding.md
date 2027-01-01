---
branch: factory/FT413-read-file-binary-guard-shell-cr-folding
round: 1
---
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

## factory · plan · 2027-01-01 09:13
Behaviour: read_file sniffs the first 8 KiB before returning anything on both unpaged and paged paths (paged checks file start, not the page); NUL or known binary/image content is refused with path, size when known, detected kind, and guidance (image/attachment tools; bash for binary), returning no bytes. Genuine UTF-8/ASCII text, CRLF, empty files, and files with no trailing newline read and truncate exactly as before. Shell Finalize folds CRs in the inline string only (last segment per line wins; trailing CR before LF overwrites nothing so CRLF survives); spill file stays raw and totals/marker counts stay raw. When truncated, head is cut back to its last newline and tail advanced past its first newline unless that would empty a non-empty side, keeping trimUTF8 handling.

Design: one open per read with the sniffed prefix fed back into the reader (openTextFile + sniffBinaryKind in read_file.go); shellInlineText/foldCarriageReturns in shell_overflow.go applied to head/tail/non-truncated inline separately, so the marker is never folded. Invariants: no partial binary returned on either path; spill byte-for-byte raw; head+elided+tail equals true raw total; text readable despite starting like a signature (BM/ID3/%!PS-) when it is valid UTF-8 without control bytes.

Scope: tools/builtin/read_file.go, shell_overflow.go and their tests only. No config keys, no prompt changes, 30/70 split and budgets unchanged.

Decisions: DetectContentType plus explicit NUL check; text falling back to UTF-8/control-byte check so signature-like text is not refused; tail always skips to after its first newline per plan wording.

Checking: new tests in read_file_test.go / shell_overflow_test.go for PNG and NUL refusal (paged+unpaged), plain/CRLF text, CR folding with raw spill, line-boundary cuts and marker totals; factory test command must pass.

## factory · 2027-01-01 09:13
Built on factory/FT413-read-file-binary-guard-shell-cr-folding (69609fac7 read_file guard, 0eedd410b shell folding). read_file refuses binary/image content on both paths with path/size/kind in the error and no bytes returned; shell inline output folds CRs and aligns truncated cuts to line boundaries while the spill file stays raw and marker counts remain raw totals. Decisions: signature-like genuine UTF-8 text still reads; trailing CRs before LF overwrite nothing (CRLF preserved); marker "first/last N bytes" counts are raw counts even though folded text shown may be shorter. Installs: none beyond pinned toolchain (Go 1.27.5 from local cache into throwaway HOME). Tests: factory test command  passed on the committed tree (178 packages ok); manager re-verified gofmt, go vet and focused tools/builtin tests. Not checked: no live agent run through a real bash/powershell session; nothing run on Windows. Moved to review/.

## factory · review · 2027-01-01 09:21
head: 0eedd410b6987a8e9b10a9717ed774b7a9aa493c
verdict: pass
notes:
- [P3] tools/builtin/read_file_test.go:471: the cross-8KiB UTF-8 case starts with plain ASCII so DetectContentType returns text directly and does not exercise looksLikeText on an incomplete trailing character; a BM-prefixed text file with a multibyte character straddling the sniff boundary would cover that path directly. Valid UTF-8 text must always remain readable.
- [P3] tools/builtin/shell_overflow_test.go:702: truncated-output tests do not directly cover a no-newline progress line whose head ends exactly at a CR and whose tail also ends at a CR; per the plan head/tail fold independently, keep a trailing CR, and marker counts stay raw. Add that case when touching these tests next.

## factory · 2027-01-01 14:11
Merged into master at 0d899997f8f03b181b729c7cbf4155f1b80bb422. Tagged v0.3.232. Nothing closed (no linked issue or PR); factory/ branch not deleted (ship has no clean action).

# Evaluate optional terminal syntax highlighting for headless builds

## factory · 2026-12-30 20:17
A Linux amd64 trial build without Chroma and regexp2 saved about 3.8 MiB. Confirm that a smaller server binary is worth maintaining another build option before implementing it. Keep full syntax highlighting in default builds.

If approved, isolate the Chroma imports in internal/clifmt/syntax.go. Keep tab expansion, code frames, line numbers, wide-character alignment and readable diffs in plain text. Compare equivalent stripped binaries and their module lists. Confirm default terminal rendering is unchanged. Do not drop INI support or other features to meet a size target.

## factory · 2026-12-31 21:53
Closed at the owner’s request. Local master commit 17f0eec39 replaced Chroma with lightweight terminal highlighting and removed regexp2. No separate headless build option is needed.

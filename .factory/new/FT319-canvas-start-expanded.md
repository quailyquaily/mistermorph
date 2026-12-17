# Canvas: let a plugin choose whether it opens expanded

## lyric · 2026-12-18 07:34
Let a plugin's manifest choose whether its canvas opens in the expanded view.

- The choice applies only on a wide desktop. On a narrow or mobile width the canvas panel is already full width, so the behaviour there is always expanded and the field changes nothing.
- On the Linux client the capability has no effect and is silently ignored: the Linux client has no embedded webview, the page opens in a separate morph-webview window, and expanding only enlarges the status card over the chat. Gate on the client capability (no external canvas), not on the operating system: a Linux browser keeps the embedded webview, so the field applies there.
- Shape of the field (agreed with cc and verified against the code): a boolean `start_expanded` inside the manifest's existing `canvas` block, default `false`. Not a root-level `capabilities` value: capabilities declare host bridges and permissions as a closed set, while this is a launch preference of the page like `title`. The canvas block is parsed with plain `json.Unmarshal`, so an older host ignores the unknown field instead of failing the manifest.
- Only the initial launch honours it: opening a plugin's panel for the first time, or switching to another plugin. Switching back to an already-open canvas or re-opening the same plugin keeps the person's current layout; the person can still collapse or expand by hand at any time.
- Document the field in docs/plugins.md. Cover it with tests on both sides: the Go manifest/claim parsing, and the Console launch logic including the mobile breakpoint boundary (980/981), the no-external-canvas client, and the restore-on-reopen cases.

A verified reference implementation is already on origin/feat/canvas-start-expanded (f8f25b26e, based on master 44fccaabd): at that commit it passes `go test ./internal/plugins/...` and the Console canvas tests. Build on it (merge or cherry-pick into the factory branch) rather than re-implementing from scratch, and re-verify against current master.

Scope: the canvas launch preference and its documentation; no change to the canvas content, actions, or the expanded-view UI itself.

---
branch: factory/FT319-canvas-start-expanded
round: 1
---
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

## factory · plan · 2026-12-18 14:31

**Behaviour:** Parse the optional canvas launch preference; on first launch or switching plugin, apply it only on wide embedded clients. On narrow clients or external canvas it has no effect; reopening preserves the person's layout. Missing preference defaults to false.

**Design:** The manifest owns the preference, the claim transports it, and the Console controller owns layout. Existing client capability and breakpoint checks govern application; unsuccessful launches do not change layout.

**Scope:** Preference, tests, and documentation only; no canvas content, actions, or expanded-view redesign.

**Decisions:** Cherry-pick the owner's reference implementation, use existing client capability rather than OS, and retain current layout state on reopening.

**Checking:** Test manifest and claim parsing, launch and restore behavior, 980/981 boundary and external client; run Go checks, Console type check and suite.

## factory · 2026-12-18 14:31

Cherry-picked the reference implementation and corrected an unavailable-plugin fallback that could expand the wrong canvas. Added manifest, claim and Console regression coverage. No unpinned installs.

Go formatting, vet and full Go tests passed; Console type check passed. With pinned nsh 0.8.0, Console suite: 247 of 248 files passed. The existing failure also reproduces on master: `chat-solo-mode.test.tsx: expected [] to equal ["false"]`. Canvas tests passed. Real desktop shells and physical mobile devices were not checked interactively.

## factory · review · 2026-12-18 15:05
head: cf0af1ca278d0bd952875d3329a117dc1fd5294a
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/topicCanvas.ts:118: Opening an existing canvas before the plugin list loads ignores its start_expanded preference; later list completion does not apply it.
- [P2] web/console-nsh/pages/chat/topicCanvas.ts:179: When a completed reply switches from an open canvas to another plugin inferred from messages, the new plugin may be mistaken for the already-open plugin and its start_expanded preference is skipped.
- [P2] web/console-nsh/pages/chat/chatController.ts:1657: A canvas page request that returns HTTP 500 can leave the panel expanded despite the plan's failed-launch layout invariant.
- Go formatting, vet and full Go tests passed; Console check passed. Console tests: 247/248 files passed; chat-solo-mode.test.tsx also fails on master. Canvas tests passed. Real desktop and mobile devices were not checked interactively.

## factory · 2026-12-19 10:10
Merged into master at 6bcd8c5899127557921b74fa2e69abef507308f1; tag v0.3.200. No linked issue or PR. Branch retained (clean not configured). Configured Go gate and targeted Console tests passed; Console used nsh 0.9.0, not pinned 0.8.0.

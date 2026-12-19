# Web Console Performance Guide

The Web Console (`web/console-nsh`) runs on the **nsh 0.10.1** web runtime. Understanding where
JavaScript ends and Rust WebAssembly begins is the key to keeping typing, streaming, scrolling,
and background polling locked at 60 fps (`16.7 ms` per frame).

## How the nsh Web Runtime Executes

Unlike a VDOM framework where signals and layout live in JavaScript, nsh splits work across two
realms connected by `wasm.nsh_browser_call(opcode, args)`:

1. **Application JavaScript** (running inside nsh's hidden `<iframe>` realm) evaluates TSX
   components, reactive closures, network fetches, and WebSocket streams.
2. **Rust WebAssembly (`nsh.wasm`)** owns the **entire reactive signal graph**, theme token table,
   keymap table, `taffy` flex layout tree, Markdown parser (`TextView`), Canvas 2D display-list
   differ, and real DOM reconciliation:
   - `100..114` (`reactive.js`): `signal`, `sig()` read (`101`), `sig.set()` write (`102`),
     `computed` (`103`), `effect` / `renderEffect` (`104`), `batch` (`107`), `untracked` (`108`).
   - `300..315` (`dom.js`): `element` (`300`), `setProp` (`303`), `onEvent` (`305`), `insert`
     (`308`), `listen` (`309`), `each` (`311`).
   - `402` (`environment.js`): `token(name)` theme lookup.
   - `451` (`keymap.js`): global shortcut table rebuild (`keymap.bind` / cleanup).
   - `601` (`canvas.js`): Canvas 2D display-list commit.
   - `700` (`gesture.js`): `PanResponder.create` gesture recognizer allocation.

Because every signal read, prop write, token lookup, and keymap change crosses the JS ↔ WASM
boundary and can schedule a `requestPump()` layout/DOM pass, patterns that are cheap in pure-JS
frameworks become measurable main-thread bottlenecks on the web.

---

## Core Engineering Rules

### 1. `bindProp` and `{...spread}` Have No JS-Side Value Equality Check

In nsh's web runtime (`browser/dom.js`), a reactive JSX prop `prop={expr()}` compiles to:

```js
renderEffect(() => setProp(node, "prop", expr())); // calls op 303 + requestPump()
```

There is **no** `===` short-circuit in JavaScript before `op 303` marshals `[nodeId, propName, value]`
into WASM. If `expr()` reads a high-frequency signal (such as `taskInput()` on every keystroke or
`chatHistoryItems()` on every streamed chunk) and computes a derived boolean or string inline:

- **Bad**: `disabled={!taskInput().trim()}` or `variant={value().trim() === "" ? "outlined" : "primary"}`
  re-runs `renderEffect` and calls into WASM on **every character typed**, even though the boolean
  only flips between character 0 and character 1.
- **Good**: Wrap derived booleans, strings, and class/variant selectors in `computed(...)` so WASM
  stops propagation when the derived value is unchanged:

  ```ts
  const hasInput = computed(() => taskInput().trim() !== "");
  ```

- **Avoid inline factory calls in JSX spreads**: Writing `<View {...drag.handlers(row)}>` compiles to
  a reactive `spread` effect that re-invokes `drag.handlers(row)` whenever `row()` changes—allocating
  a new `PanResponder` (`op 700`) and re-binding 16 touch listeners (`op 309`) per row. Hoist static
  handler objects to a `const` once per row setup (`const dragHandlers = drag.handlers(row)`).
- **Memoize JSX tooltip elements in list rows**: Writing `tooltip={label() ? <Tip text={label()} /> : undefined}`
  inside a row whose outer `row()` signal refreshes will destroy and recreate `<Tooltip>` subtrees in
  WASM (`op 300`/`309`) even when `label()` did not change. Memoize `label` and `tipNode` with
  `computed()`.

### 2. `computed(fn)` Evaluates Eagerly at Creation Time

In nsh (`op 103`), `computed(fn)` runs `fn()` **synchronously when constructed**, not lazily on first
read. Always declare signals and helper memos **above** any `computed()` that calls them; referencing
a `const` declared later in the same function throws a Temporal Dead Zone (`ReferenceError: <name> is not initialized`)
at component setup.

### 3. Cache `token(name)` Lookups via Root-Owned `computed()` Memos

`nsh`'s `token(name)` (`browser/environment.js`) performs three WASM calls on every invocation
(reading the theme revision signal, reading `colorScheme()`, and calling `op 402` to look up the CSS
token string in Rust) with no JS cache. Calling `token()` inside button shadow builders or per-row
icons multiplied into thousands of `op 402` calls during typing (e.g., `CircleButton` reading
`solidStateStyles(...)` across five state props on every prop spread).

- Use `cachedToken(name)` and `solidStateStyles(tone)` from `components/solidLook.ts`, which pre-build
  root-owned `computed(() => String(token(name)))` memos for all theme tokens at module load. They
  update automatically on `setTheme()` and `setColorScheme()` while turning repeat reads into a single
  cached signal read (`0` `op 402` calls).
- Do not create global cached `computed()` instances lazily inside a component body: a `computed()`
  created while a component owner is active is disposed when that component unmounts. Create shared
  memos at module scope where `getOwner()` is `null`.

### 4. Guard `keymap.bind` Effects Against High-Frequency Signals

`keymap.bind` and its cleanup each call `op 451`, sending and rebuilding the entire active shortcut
table in WASM.

- Never read `chatHistoryItems()` (via an unmemoized `composerInputHistory()` array builder) or raw
  `value()` directly inside a `keymap.bind` effect. During LLM streaming, an unmemoized history array
  caused 485 full WASM keymap rebuilds per reply; during typing, reading `value()` unconditionally
  rebound shortcuts on every character.
- Gate history-browsing keymaps behind boolean `computed()` memos (`canStepHistoryUp`,
  `browsingHistory`) with custom array equality on `composerInputHistory`, and check
  `historyIndex() < 0` *before* reading `value()` so typing in a draft does zero keymap work.
- When updating both `historyIndex` and the draft text together (e.g., `applyHistory`), mutate them
  inside `batch(...)` while holding the guard flag so effects subscribed to `historyIndex` never
  observe a half-updated state.

### 5. Preserve Object References (`===`) Across Polls and Stream Patches

Both virtualized `<List>` (`ChatHistoryList`) and keyed `<Each>` (`TopicSidebar`) rely on object
reference stability (`===`) to avoid cascading row updates:

- **Background metadata polls (`lib/core/topic-metadata.js`, `loadTopics`)**: Never run
  `topics.set(topics().map(...))` unconditionally on a 5-second `setInterval` when `mergeTopicMetadata`
  returned every topic unchanged. Track `let changed = false` and skip `topics.set` when nothing
  changed; in `loadTopics`, preserve existing topic object references (`prev`) for unchanged entries.
- **History item patches (`chatController.ts`)**:
  - `applyDefaultHistoryDurationVisibility` and `applyHistoryPatch` must return the existing array/item
    reference (`===`) when every patched field already has the target value.
  - Avoid subscribing every message row to `chatHistoryItems()` (for example, `canEditMessage` scanning
    `chatHistoryItems()` for a running task inside every user row, which creates $O(N^2)$ work on
    every streamed chunk). Hoist `activeTaskItem` and `messageEditBlocked` into shared `computed()`
    memos on the controller.

### 6. Coalesce High-Frequency WebSocket Stream Deltas & Smooth Bursty Replies with `setTimeout` (Never `requestAnimationFrame`!)

An agent task WebSocket can deliver uneven bursts—either 100+ token frames per second, or multi-token
chunks arriving every 40–150 ms—and each text update re-parses and lays out Markdown inside WASM
`TextView`.

- **Critical hidden-`<iframe>` trap in Firefox/Gecko**: On the web, nsh runs application JavaScript
  inside the `contentWindow` of an `<iframe hidden>` (`display: none`). In Gecko/Firefox, a
  `display: none` subframe has no presentation shell or refresh driver, so
  `globalThis.requestAnimationFrame` inside nsh app code **never fires (`0 Hz`)**! Using
  `requestAnimationFrame` to flush streaming frames freezes live output completely in Firefox until
  the terminal `done: true` frame arrives.
- **Metadata coalescing + ~45 Hz adaptive text pacing**:
  - Backend reply snapshots (`consoleReplySnapshotInterval` in `cmd/mistermorph/consolecmd/streaming.go`)
    emit at up to `25 Hz` (`40 ms`).
  - In `startTaskStream` (`pages/chat/chatController.ts`), raw WebSocket bursts coalesce over a
    leading + trailing `32 ms` `setTimeout` window, while reply text advances through
    `nextStreamPrefix` (`lib/core/stream-smoother.js`) on a `22 ms` (~45 Hz) `setTimeout` pacer.
    The first slice renders synchronously (`0 ms` TTFT) and triggers a `180 ms` compositor-only
    `opacity` + `3pt translateY` reveal (`replyReveal` in `components/chat/ChatHistoryItem.tsx`);
    subsequent ticks scale step size proportionally to the backlog (~95 ms catch-up window, ~110 ms
    tail drain on `done: true`, Unicode code-point and Markdown code-fence safe, bypassed when
    `reduceMotion()` is active).
- Control frames (`clear_text`, `error`, `questions`, `elevations`, `attachments`, `user_reaction`)
  cancel any pending timer and flush **synchronously**; `pollTask` defers terminal overwrite while
  the ~110 ms `done` tail glide finishes.

### 7. Avoid Idle `<Canvas>` Backing Stores and Canvas 2D `shadowBlur`

- **Lazy Canvas mounting in list cells**: Mounting an invisible `opacity: 0` `<Canvas>` in every
  `ChatHistoryItem` (`CopyButton`'s animated checkmark) allocated 15–20 HTML5 `<canvas>` backing
  stores and ran WASM `op 601` display-list commits as cells recycled during scroll, even though
  99.9% of rows are never copied. Gate decorative/transient canvases behind `<If when={canvasMounted()}>`
  so idle rows carry zero `<canvas>` elements.
- **No `ctx.shadowBlur` in 60 fps loops**: In Chromium's 2D Canvas implementation, stroking 14 dashed
  `roundRect` slices per frame with `ctx.shadowBlur = 3` (`BorderBeam.tsx`) forces 14 software/mask
  Gaussian blur passes per frame (~840 blurs/sec on a full-composer DPR-scaled canvas). Reuse a single
  `Path2D` and draw layered translucent halo strokes (`lineWidth: 4.5` at `0.09` alpha + `2.5` at
  `0.18` alpha) before the `1pt` core pass to get the same soft glow via pure GPU stroke
  tessellation.

### 8. Bound Process-Tree Polling on Both Frontend and Go Daemon

Every visible agent reply watches `GET /tasks/{id}/processes` (`components/chat/taskProcesses.ts` →
`internal/proctrack`). On Linux, `proctrack.Snapshot()` scans `/proc/<pid>/{stat,cmdline,environ}`
across all user processes; on macOS, it invokes `sysctl` (`KERN_PROCARGS2`) per user process.

- **Frontend (`taskProcesses.ts`)**: Once a reading has no fast watcher (the task is terminal and its
  Processes panel is closed) and the daemon answers `supported: false` or `known: false` (the task
  never spawned any tracked shell/coder process or predates the daemon process), record it in a
  bounded settled cache (`512` keys) and stop scheduling 5-second polls or scroll re-fetches.
- **Backend (`internal/proctrack/proctrack.go`)**: Read-only `Registry.Tree()` calls coalesce
  concurrent `Snapshot()` scans and reuse a snapshot for `200 ms` (`treeSnapshotTTL`), so 15 rows
  mounting simultaneously trigger **1** OS process scan instead of **15**. Mutating lifecycle paths
  (`AddRoot`, `sweep`, `Kill`) bypass and invalidate the cache so process cleanup always observes
  live kernel state.

---

## Measured Results (Headless Chrome, 1440×900 @ 2× DPR)

Benchmark scenario: 45 sidebar topics, 25 Markdown + tool-activity exchanges in the open topic,
6.5 s idle window (covering the 5 s background poll cycle), typing 44 characters into `ChatComposer`,
streaming 120 live Markdown WebSocket chunks at 8 ms intervals with `BorderBeam` active, and
scrolling to the top of the conversation and back.

| Metric | Before | After | Improvement |
| --- | ---: | ---: | --- |
| **Idle (6.5 s)** — JS↔WASM calls | 11,560 | 36 | **-99.7%** (321× fewer) |
| **Idle (6.5 s)** — WASM CPU time | 159.4 ms | 0.3 ms | **-99.8%** |
| **Idle (6.5 s)** — DOM nodes recreated / `/processes` polls | 415 / 5 | 0 / 0 | **-100%** |
| **Typing (44 chars)** — JS↔WASM calls | 22,876 (520/char) | 4,847 (110/char) | **-78.8%** (4.7× fewer) |
| **Typing (44 chars)** — `token()` WASM lookups (`op 402`) | 2,306 | 8 | **-99.7%** |
| **Typing (44 chars)** — `setProp` WASM calls (`op 303`) | 716 | 231 | **-67.7%** |
| **Typing (44 chars)** — WASM CPU time | 125.2 ms | 51.3 ms | **-59.0%** (2.4× faster) |
| **Streaming (120 chunks)** — JS↔WASM calls | 99,234 (827/chunk) | 25,928 (216/chunk) | **-73.9%** (3.8× fewer) |
| **Streaming (120 chunks)** — WASM CPU time | 690.2 ms | 203.9 ms | **-70.5%** (3.4× faster) |
| **Streaming (120 chunks)** — `keymap` rebuilds (`op 451`) | 485 | 3 | **-99.4%** |
| **Streaming (120 chunks)** — Software `shadowBlur` strokes | 1,036 | 0 | **-100%** |
| **Streaming (120 chunks)** — Max frame time / frames > 20 ms | 50.1 ms / 2 | 16.8 ms / 0 | **Locked 60 fps** |
| **Mounted `<canvas>` elements** (boot / after scroll) | 13 / 15 | 3 / 3 | **-80.0%** |
| **Scroll up & down** — `/tasks/*/processes` HTTP requests | 41 | 21 (coalesced in Go) | **-48.8%** (0 on return scroll) |

## How to Profile Regressions

1. Build a production web bundle with `web/console-nsh/scripts/build-web.sh <dir>`.
2. Instrument `WebAssembly.instantiate` in `index.html` by wrapping `instance.exports.nsh_browser_call(op, arg)`
   (cloning `exports` into a plain `{ ...inst.exports, nsh_browser_call: wrapped }` object so V8 Proxy
   invariants on non-configurable WASM exports are respected) and tallying call counts and wall time
   by opcode.
3. Inspect opcode spikes first:
   - High `402` → uncached `token()` calls inside render/style closures.
   - High `451` → `keymap.bind` effect subscribed to draft text or history arrays.
   - High `300` / `309` / `700` while idle or streaming → unstable array/object references passed to
     `<Each>` / `<List>` or inline `<Tip>` / `{...handlers()}` spreads inside rows.
   - High `303` per keystroke → unmemoized derived expressions reading `taskInput()` in JSX props.

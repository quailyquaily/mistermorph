# Per-skill persistable canvas: Option C (interactive canvas)

## lyric · 2026-12-02 17:21

> C 比较好。

Chosen from the four options in the feasibility report `skill-canvas-report.md` (2026-12-02, read-only study of `mistermorph` at `11ff9454`). This item records **Option C** as the target direction; it builds nothing yet.

## What Option C is (from the report, §3)

A skill declares a canvas in its frontmatter and ships an inline HTML file. The Console renders it in the **same sandboxed `WebView` / `artifact` path** it already uses for HTML, plus the **nsh `postMessage` bridge**. The page talks back to the host only through declared **actions**; every action is validated against an allowlist and its schema, and reaches the backend through a **NEW route that is the security boundary**. Actions enter the run **strictly as untrusted data**, exactly as a `/poke/{job_id}` body does. Each action still starts a **normal LLM run** — no deterministic script path (that is Option D). The canvas is never given a session token and never gets raw `/api/proxy`.

Declared shape (report §3, Option C):

```yaml
canvas:
  entry: canvas/index.html
  actions:                         # the only messages the host will accept
    - name: move_item
      schema: {type: object, properties: {id: {type: string}, to: {enum: [new, stop, backlog]}}, required: [id, to]}
      run: job:factory-board-action   # or: task
```

Render and action flow (report §3, §2.2, §2.5):

- Host fetches the entry's HTML (session-authenticated) and mounts
  `<WebView html={…} baseUrl="https://skill-canvas.invalid/" onMessage={…}>`.
  It runs as `srcdoc` in its **own opaque origin** with the token-gated `MessageChannel` bridge
  (`~/.nsh/runtime/web/nsh.js:6776-6786,6811-6831,6856-6866`). The QR scanner is the in-repo precedent
  (`web/console-nsh/PORTING.md:627-643`, `pages/login/QrScanner.tsx:25`).
- The page sends `window.nsh.postMessage(JSON.stringify({action, args}))`; the host validates the
  action against `manifest.actions` and the args against the schema, shows a confirm sheet for
  state-changing actions, and calls the new backend route (e.g. `POST /api/skills/{id}/canvas/action`).
- The run receives the payload **quoted as untrusted job data**
  (`internal/promptprofile/prompt_blocks.go:296-301`), plus the skill reference.
- The host pushes the result back with `WebViewRef.postMessage` (`.nsh/types/nsh/types.d.ts:1621-1622`).
- Strict CSP `<meta>` injected via `injectedJavaScriptBeforeContentLoaded` (or prepended by the host).
  Inline assets only, or a `baseUrl` pointing at a ticketed directory.
- Persistence: skill-owned files (`canvas/`, `state.json`) under `/var/lib/morph_nest/skills/<id>/`;
  optionally a per-skill JSON row in `agent.db.settings` (`kind='json'`, `internal/agentdb/schema.go:191-198`)
  read/written only through the canvas route; canvas-local UI state (scroll, open drawer) in the host's
  `localStore` keyed by skill id, since an opaque origin has no usable `localStorage`.

## Must-fix items from the report (all three are in scope)

1. **Canvas CSP `connect-src` tightened to `'none'`.** Today's preview CSP is
   `connect-src https: wss:` with `script-src 'self' 'unsafe-inline' … https:` (`internal/daemonruntime/server.go:389-407`),
   so a page can exfiltrate private data to any https host. The canvas needs its own stricter CSP:
   `connect-src 'none'`, and no `https:` in `script-src`. (Report §2.5.1, §3 Option B/C.)
2. **Ticket directory scoping pinned to `skills/<id>/canvas/`.** Scope is currently the **entry's
   directory**; an entry at the root of `/var/lib/morph_nest` gets `EntryDir="."` and a ticket covering
   **every** previewable file in `/var/lib/morph_nest` (`cmd/mistermorph/consolecmd/artifact_preview.go:371-382`,
   `internal/daemonruntime/server.go:369-371`). The canvas ticket must be pinned to `skills/<id>/canvas/`.
   (Report §2.5.2.)
3. **Native / desktop WebView sandbox verification.** The opaque-origin rule is documented **for the
   web runtime only** (`web/console-nsh/PORTING.md:444-448`; `nsh.js:6801-6810`). Whether native
   WebViews (Android, iOS, desktop) drop the Console origin is **unverified** (report §7). Verify it
   per platform before the canvas is treated as safe.

Also carried by the design (report §2.5): the backend route — not the frame — is the boundary; the
frame never holds a session token or raw `/api/proxy` (`serve.go:1234-1288`); item/board text stays
escaping-escaped the way `board.py` does it (`board.py:16-17`); `allow-popups-to-escape-sandbox` comes
from nsh and cannot be changed here (`nsh.js:6798`), so treatment of popup links (github.com only)
must stay as the report describes.

## Out of scope

- **Option A** — "canvas as an artifact": a plain ```artifact``` block in a chat reply, no standing
  surface, no actions (report §3, Option A). Not the target.
- **Option B** — read-only Canvas tab/route per skill, no actions beyond a fixed "Refresh" submit
  (report §3, Option B). Set aside; the owner wants actions.
- **Option D** — skill-declared tools/RPC, i.e. a deterministic script (`canvas.actions[].exec`) or a
  skill-shipped MCP server used as real `tools.Tool` values (report §3, Option D). **Rejected**: it
  breaks the "skills are not tools" principle (`docs/skills.md:9`, `agent/prompts/system.md:11`), lets a
  skill run code with no LLM in the loop, and needs its **own trust review** (who may install such a
  skill, guard integration, audit log). Each canvas action must remain a normal LLM run.

## Acceptance (derived; not built here)

- A skill declares a `canvas` frontmatter block (entry + actions with JSON schemas); unknown/undeclared
  actions are refused by the host.
- The canvas HTML renders in the Console's sandboxed frame (inline `html` path), as `srcdoc` in an
  opaque origin, with scripts on and the nsh `postMessage` bridge wired through `onMessage`.
- An action from the page: validated against the allowlist/schema → confirm sheet for state changes →
  the new backend route → a normal LLM run where the payload arrives as quoted untrusted data. The
  frame never receives a session token and never reaches `/api/proxy`.
- The canvas CSP sets `connect-src 'none'` and drops `https:` from `script-src`.
- The canvas preview ticket is scoped to `skills/<id>/canvas/` and cannot read a root-scoped
  `/var/lib/morph_nest`.
- Native and desktop WebView sandbox behaviour is checked and written down, not assumed.

## Checks

- Route/allowlist: an undeclared action name, or args failing the schema, is rejected and never starts
  a run.
- Egress: a canvas that tries `fetch('https://example.com')` is blocked by CSP.
- Ticket scope: a ticket issued for the canvas cannot serve a sibling file outside `skills/<id>/canvas/`.
- Data framing: the run sees the action payload quoted as untrusted, the way `poke` bodies are
  (`internal/daemonruntime/server_routes_system.go:318-330`).
- Web: `nsh check` in `web/console-nsh`, then `web/console-nsh/scripts/test.sh`.
- Follow the repository rules in `.factory/factory.toml` (`read = ["AGENTS.md"]`, `test`, `never`).

## factory · 2026-12-05 16:23
Moved backlog/ → done/ on the owner's word. Built with the owner in a working session on master, not by a factory build; no factory branch or review.
- Commit: 989166f1 on master ("feat: skill canvas, a skill's page beside the chat"). Local only when this was written: master is not pushed.
- What was built differs from the Option C text above, by the owner's decisions in the session: an action runs as a task in the chat the canvas is open in (no job, `run` may only be `task`); the canvas is a sidebar of its own beside a chat (Solo or a topic), with a tab per skill; state is kept in `skill_data/<id>/state.json`, outside the skill's folder, one per skill; a skill that ships no canvas takes an overlay the agent writes in `skill_data/<id>/canvas/`. See `docs/skills.md`, "Canvas".
- Checks: go build, go vet and go test ./... passed, and the full Console suite (228 files; its one failure, `scripts/color-steps.test.mjs` on `components/chat/ChatModeMenu.tsx:124`, is in a file this work did not touch) before the last UI changes; after them, nsh check and the canvas tests (13).
- Not verified: the desktop, Android and iOS web views; an agent-written overlay end to end.

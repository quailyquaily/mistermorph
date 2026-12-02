---
branch: factory/FT243-console-lands-on-console-chat
round: 1
---
# Console opens on the Console endpoint's chat, whatever the endpoint count

## lyric · 2026-12-02 15:30
New UI fix for morph:
需要调整成，打开就看 console 所在的 chat，不管有几个端点数目。
add to factory new/

## Where

`web/console-nsh`, the root entry decision:
- `lib/router.ts`, the `guard` branch for `to.path === "/"` (around L381-387) that uses `rootEntryEndpoint`.
- `pages/login/LoginPage.tsx`, `finishLogin()` (around L69-88) that picks `consoleSetupTargetEndpointRef(...)`.
- `lib/core/endpoints.js`, `rootEntryEndpoint` (L34-44) and `CONSOLE_LOCAL_ENDPOINT_REF`.

## Requested behaviour

On opening the Console at `/`, land **on the chat of the Console's own endpoint** — the console-local endpoint (`CONSOLE_LOCAL_ENDPOINT_REF`, `ep_console_local`), the agent the Console runs against — **regardless of how many endpoints exist**. Today the root lands on a chat only when there is *exactly one* visible selectable endpoint (`rootEntryEndpoint` returns null for 0, 2 or more), otherwise it goes to `/overview`; that single-endpoint condition is what goes away.

- The route guard on `/` should navigate to `endpointRoutePath(CONSOLE_LOCAL_ENDPOINT_REF, "/chat")` when that console-local endpoint exists and is selectable, instead of only when the endpoint count is one.
- After login, `finishLogin()` should do the same: prefer the console-local endpoint's chat, not `consoleSetupTargetEndpointRef`'s "local if chat-ready, else primary chat-ready" pick.
- Keep a fallback: when the console-local endpoint is absent or not selectable, still go to `/overview` (or the existing fallback). The point is to drop the endpoint-**count** gate, not to remove the fallback entirely.
- Setup stages keep their current priority: an unfinished Setup (not `ready`) still routes into its step before any chat landing. Only the "setup is ready / no session to complete" case changes.
- `/overview` must stay reachable directly (its own route) — this only changes the default landing of `/` and the post-login redirect.

## Scope

`web/console-nsh/lib/router.ts` (the `/` guard branch), `pages/login/LoginPage.tsx` (`finishLogin`), and `lib/core/endpoints.js` (the helper/`rootEntryEndpoint` usage). Console frontend only. Not the Overview page's own content, not the endpoint list/switcher UI, not setup flow logic.

## Checks

- Opening `/` with any number of endpoints (0, 1, 2, many) lands on the console-local endpoint's chat when it is selectable; otherwise `/overview`.
- After login the same holds, in every endpoint-count case.
- An unfinished Setup still opens its step first.
- `/overview` still opens directly when navigated to.
- `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass; update the root-entry/login redirect tests that assert the old single-endpoint condition (`lib/core/endpoints.test.mjs` and any router/login redirect tests).

Intake only: no product code changed, nothing built or run.

## factory · plan · 2026-12-02 15:57
**Behaviour** — Opening `/` (any endpoint count) lands on the Console endpoint's chat,
`endpointRoutePath(CONSOLE_LOCAL_ENDPOINT_REF, "/chat")` → `/e/default/chat`, whenever the
console-local endpoint exists and is selectable. After login, `finishLogin()` prefers the same chat.
The old "exactly one selectable endpoint" gate is dropped; the fallback stays (console-local absent
or not selectable → `/overview`, or Setup's chat-ready target after login). An unfinished Setup
still routes into its step first; `/overview` stays directly reachable.

**Scope** — `lib/core/endpoints.js` (`rootEntryEndpoint`), `lib/router.ts` (the `/` guard, unchanged
call site), `pages/login/LoginPage.tsx` (`finishLogin`), and the affected tests. Out of scope: the
Overview page content, the endpoint switcher UI, setup flow logic, `consoleSetupTargetEndpointRef`
semantics for other callers.

**Decisions** — Selectable = `isEndpointSelectable` (connected or health-pending), matching the
router's existing use. `rootEntryEndpoint` keeps its name and export; only its rule changes. Keep
the existing login fallback chain, only reorder it to console-local first. Reuse
`CONSOLE_LOCAL_ENDPOINT_REF` and `endpointRoutePath`; no new route.

**Checking** — Unit: console-local selectable → picked with 1, 2 and many endpoints; absent/not
selectable → null. Console tests: `/` lands on `/e/default/chat` with several endpoints, and after
login; unfinished setup still opens its step; `/overview` still opens directly. `nsh check` and
`web/console-nsh/scripts/test.sh`.

## factory · 2026-12-02 15:57
Built on `factory/FT243-console-lands-on-console-chat` (commit `7ecbf4ff`, one commit on top of
`master` `02780e44`).

Changed:
- `lib/core/endpoints.js`: `rootEntryEndpoint` returns the console-local endpoint when it is
  selectable (connected or health-pending), however many endpoints there are; else null.
- `lib/router.ts`: the `to.path === "/"` guard already routes through `rootEntryEndpoint`, so it
  now lands on the console-local chat with any endpoint count.
- `pages/login/LoginPage.tsx`: `finishLogin()` prefers the console-local endpoint's chat; without
  it, falls back to `consoleSetupTargetEndpointRef`'s pick, then `/overview`.
- `lib/core/endpoints.test.mjs`, `tests/login.test.tsx`: updated for the new landing (unit cases and
  headless landing/login tests across endpoint counts).

Decisions — as in the plan (selectable = connected/health-pending; existing fallback chain kept and
reordered; `consoleSetupTargetEndpointRef` left unchanged for its other callers).

Test result — factory `test` (`gofmt`/`go vet`/`go test ./...`) passes; `nsh check` passes; the full
Console suite is green except three pre-existing failures unrelated to this change and failing the
same way on `master`: `tests/i18n-languages.test.tsx`, `tests/todo-calendar.test.tsx`, and the
Chrome `tests/web/chat-composer-rows.test.tsx` (flaky under load; passes alone). `tests/login.test.tsx`
and `lib/core/endpoints.test.mjs` pass.

Installs — none.

Not checked — the real Console was not opened in a browser, the desktop app or Android; the landing
is covered by the headless tests only.

## factory · review · 2026-12-02 16:08
head: 7ecbf4fff7d5502161d2adbcbba95f0d814dc9b5
verdict: pass
notes:
- [P3] pages/login/LoginPage.tsx:85: login and "/" can still disagree in one state — the console-local endpoint neither connected nor health-pending but another endpoint chat-ready: "/" goes to /overview, login falls back to consoleSetupTargetEndpointRef and opens the other endpoint's chat. Pre-existing (master did this), the build plan chose to keep the fallback, and the server always lists ep_console_local in-process. Drop the `|| consoleSetupTargetEndpointRef(...)` fallback and its import if login should match "/" exactly.
- [P3] confirm the startup health-check path: while the console-local endpoint reports connected=false, health_pending=true, can_submit=false, Setup counts as ready, so "/" opens the chat without the Setup check — as on master when it was the sole endpoint, now also when other endpoints exist. The owner's request.
- [P3] a connected-but-can_submit=false console-local endpoint beside a chat-ready other endpoint: "/" (and login) now open the console-local chat, where a message cannot be sent; before, /overview. The owner's request, worth knowing.

## factory · 2026-12-02 21:52
Shipped in v0.3.162: merged into master as 6cfd8e48.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check; the Console suite, its 10 Chrome files included, fails only `todo-calendar.test.tsx`, as master did before this ship.

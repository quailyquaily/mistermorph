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

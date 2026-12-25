# Console: a failed `/auth/me` that is not a 401 no longer drops the session (the phone app's login page flashing on a network blip)

## lyric · 2026-12-26 07:27

Owner, in their words: 「现在 morph 移动端 app 会在 login 页面加载，然后再进入主界面」. Follow-up from the owner: it also happens on a console **without a password**, it is **occasional**, it goes with the **network being away** (a cold start, unlocking the phone, a blip), and it is **not** every cold start.

Code facts below were read at `origin/master@9c47643b4` (2026-12-25 23:41 +0900). Line numbers are of that commit; check them again on the branch's base.

### What happens

The phone app (Android, iOS) starts, or comes back, while the server cannot be reached for a moment. The login page appears, its button spins, and once the network is back the app logs in again by itself and opens the page it was going to. On a console with a password and no trusted device the user is instead left on the login page and has to type the password again, although the session they had was still good.

### Why

A normal cold start does not draw the login page at all:

- `web/console-nsh/App.tsx:89-110` (`start`) restores the token (`authState.hydrate()`, line 101), then `startRouter()`, then `mount(App)`.
- `web/console-nsh/lib/router.ts:755` runs the first navigation; until its guard answers, `route()` is `null` and `App.tsx:80` (`<If when={route()}>`) draws no page, only the frame's background.
- The guard (`lib/router.ts:339-430`) waits for `/auth/me`, the setup integrity, the endpoints and the setup stage, and only then commits the page.

The fault is in the guard's handling of `/auth/me`, `web/console-nsh/lib/router.ts:375-389`:

```
375  try {
376    await readMe();
377  } catch {
378    authState.clear();
379    clearConsoleUser();
380    try {
381      if (await ensureConsoleSession()) {
382        await readMe();
383      } else {
384        return loginRedirect;
385      }
386    } catch {
387      return loginRedirect;
388    }
389  }
```

- The `catch` at 377 has no condition: a network failure, a timeout and a 5xx clear the stored token (`authState.clear()` removes it from the device's storage too, `lib/stores/authStore.js:36-39`) exactly as a 401 does.
- A 401 already has its own handling: `apiFetch` calls `handleUnauthorized` (`lib/core/context.js:145-148`), which clears the session and the cache (`lib/core/context.js:72-83`). So the unconditional clear at 378 only adds something for the failures that say nothing about the session.
- Failures are typed and can be told apart: `ApiError.kind` is `"network"` (no answer at all) or `"http"` with `status` (`lib/core/request-error.js:18-25`, `:43`, `:49`; thrown at `lib/core/context.js:141-149`).
- After the clear, `ensureConsoleSession()` asks `/auth/config` (`lib/core/context.js:209-231`); with the network still away that throws and the guard returns `/login?redirect=…` (387).
- The login page tries by itself when it opens (`pages/login/LoginPage.tsx:294-322`, `start`): with the network back, a console without a password gives a new session (`ensureConsoleSession`, 307) and `finishLogin` (220-241) goes on to the `redirect`. That is the flash. Each such round also leaves the old session on the server until it expires and makes a new one.
- The server keeps sessions for 7 days, extended as they are used (`cmd/mistermorph/consolecmd/auth.go:69`, `defaultSessionTTL`), so a session does not normally end between two launches.

### Required behaviour

1. **Only a rejected session ends the session.** In the guard, a `/auth/me` that fails with HTTP 401 keeps today's behaviour: the token is cleared, a console without a password logs in again by itself (the second `ensureConsoleSession` + `readMe`), any other goes to `/login?redirect=…`.
2. **Any other failure keeps the session.** A network failure, a timeout, a 5xx (and any other non-401 answer) of `/auth/me` leaves `authState` and the stored token as they are, does not call `clearConsoleUser()`, does not ask for a new login, and does not go to `/login`. The navigation goes on to the page that was asked for.
3. **The page that was asked for is the one that opens.** With the server away the rest of the guard must not send the user elsewhere either. Today, after the `/auth/me` step, a failed endpoints load empties the list (`lib/router.ts:398-401`), and an agent's page then goes to `/overview` (402-406) or the setup stage is decided on an empty list (409-421). When `/auth/me` failed for a reason other than 401, the guard opens the requested page with what the app already holds (the cache read before the first page mounts, `App.tsx:103-104`); it does not redirect to `/overview`, Setup or Troubleshooting on answers it could not get. How the page says the server is unreachable is the page's existing behaviour; no new banner or page is asked for here.
4. **It heals by itself.** The guard runs on every navigation, so the next one that reaches the server reads `/auth/me` again and applies it (`authState.applyFromMe`, the Console user's name). Nothing else is needed to resync; a 401 seen then, by the guard or by any request (`handleUnauthorized`), still ends the session as today.
5. **A console without a password is covered the same way.** The rule does not depend on `password_required` or on a trusted device: on such a console a network failure keeps the session it has instead of making a new one on the login page.
6. No change to the server (`/auth/me`, `/auth/config`, `/auth/login`), to the login page's look, or to `handleUnauthorized`.

### Acceptance

A new test file `web/console-nsh/tests/router-auth-me-failure.test.tsx`, on the existing harness (`web/console-nsh/tests/harness.ts`, `openConsole`: a stub answers `{ status, body }`, or `{ error }` for a request that gets no answer, as `tests/login-errors.test.tsx` does), each case starting with a valid stored session at an agent's page (for example `/e/default/chat`), run at least for the phone app (`platform: "android"`):

1. `/auth/me` answers **401** → the stored token is gone and the login page is shown (console with a password); on a console without a password a new session is made and the page opens, as today.
2. `/auth/me` gets **no answer** (network failure; a timeout is the same `kind: "network"`) → the stored token is unchanged, no `/auth/login` request is made, the login page is never mounted, and the requested page is the one shown (not `/overview`, not Setup).
3. `/auth/me` answers **5xx** (for example 503) → the same as 2.
4. After case 2 or 3, with the server answering again, the next navigation reads `/auth/me` and the session and the user's name are as the server says.
5. Case 2 on a console **without a password**: the token is the one it had, and no new session was asked for.
6. `/auth/me` succeeds (a normal cold start) → unchanged: the page opens directly, the login page is never mounted on the way.

And nothing else moves: the existing suites pass unchanged, in particular `tests/login.test.tsx`, `tests/login-errors.test.tsx`, `tests/login-server.test.tsx` (Change server), `tests/login-no-password.test.tsx` (FT339, the hidden password field), `tests/login-trust.test.tsx`, `tests/logout-stays.test.tsx`, `tests/session-renewal.test.tsx`, `tests/local-cache.test.tsx`, `tests/insight_late_401_newer_session.test.tsx` and `tests/insight_router_superseded_guard_endpoint.test.tsx`. `nsh check` and `web/console-nsh/scripts/test.sh` pass.

### Not in scope

- A trusted phone whose session ended: the login page, then the system's screen-lock prompt (`LoginPage.tsx:316-317`). That is how it is meant to work.
- A launch that starts at `/login` because the app was ended while it stood there (the last location is kept, `lib/mobileHost.ts:561`, `:766-769`).
- The first launch after entering a server's address, which always opens the login page.
- The server's `/auth/me`, the login page's look, a timeout or a retry for the guard's requests, a start-up screen while the guard waits.

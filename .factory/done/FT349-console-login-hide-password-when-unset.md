---
branch: factory/FT349-console-login-hide-password-when-unset
round: 1
---
# Console login: hide the password input whenever no password or an empty password is set

## lyric · 2026-12-25 20:39

On the Console login screen (`web/console-nsh/pages/login/LoginPage.tsx`), whenever no Console password is configured or the password is set to empty, do not show the password input at all — and do not add any placeholder copy or notice saying that the password is empty or unset. Simply hide the password field (no `Password` label, no input box, no reveal button), leaving the server block and the `Log in` button, so users are not misled into thinking a password is expected.

### Gaps in the current implementation

1. **Password field renders before `GET /auth/config` answers (`web/console-nsh/pages/login/LoginPage.tsx`):**
   - `passwordRequired` starts as `signal(true)`, so opening `/login` (for example right after a manual logout, at `/login?stay`, when switching servers in `ServerDialog`, or while `GET /auth/config` is still in flight) renders the password input immediately and only removes it after `learnPassword()` finishes.
   - Keep the password field hidden while `GET /auth/config` is pending on load or server switch; show it only once `/auth/config` reports `password_required !== false`, when `/auth/config` fails or cannot be reached (so a password-protected server whose config endpoint could not be queried is never left without a field), or when `POST /auth/login` rejects an empty login with 401.

2. **Clearing or updating the Console password in Settings leaves in-memory auth policy stale until process restart (`cmd/mistermorph/consolecmd/console_settings.go`, `cmd/mistermorph/consolecmd/serve.go`):**
   - Saving `clear_password: true` (or `new_password`) via `PUT /api/console/settings` persists the change and updates session marks, but leaves the running server's in-memory password verifier and `authDisabled()` policy unchanged until `morph console` restarts. If the user clears the password in Settings and logs out (or opens `/login` from another browser/device), `GET /auth/config` still returns `password_required: true` and the login screen still shows the password box.
   - Synchronize the live server's auth state safely when the Console password is cleared or set in Settings (while preserving the intentional `authLocked` behavior when a configured secret/env reference cannot be resolved).

## factory · plan · 2026-12-25 20:55

Save and immediately use this plan. Behaviour, Design, Scope, Decisions and Checking are fixed here; implement only what follows.

### Behaviour

1. Console login page (web/console-nsh/pages/login/LoginPage.tsx): while GET /auth/config is pending on load or after switching servers (ServerDialog save goes through start() / learnPassword()), the password field (label, input, reveal button, error line) is absent. It appears only when:
   - /auth/config reports password_required !== false, or
   - /auth/config fails / cannot be reached / answer is not a plain false (so a protected server never loses its field), or
   - POST /auth/login rejects an empty login with 401 (needPassword() path, already exists).
   No placeholder copy or notice about empty/unset password is added. Server block and Log in button stay.
2. Backend live sync: saving clear_password: true or new_password via PUT /api/console/settings (handleConsoleSettingsPut) updates the running server's in-memory auth policy at once, without restart: GET /auth/config password_required, authDisabled()/authLocked() behaviour in withAuth, handleLogin, handleAuthRenew, device-trust and secret-reveal paths that read s.cfg.authDisabled() / s.password. After clearing, /auth/config returns password_required: false, a passwordless login succeeds, and withAuth no longer requires a token. After setting a new password, /auth/config returns password_required: true, the old password fails, the new password succeeds, and withAuth requires a token again.
3. Preserve authLocked (saved password cannot be read: authUnavailable set from resolveConsoleAuthPolicy): clearing/setting from Settings must not silently unlock a locked console unless the saved config now genuinely has the new state and is readable. If live sync cannot be established safely, keep the locked policy and log it; do not turn a locked console open by accident.

Empty/error cases: first run with no saved config (open console) hides field; config endpoint error shows field; login 401 on empty submit shows field back with existing error line.

### Design

- Frontend: passwordRequired = signal(true) conflates pending with required. Change pending value so pending hides, but keep failure paths setting required=true. learnPassword() already bumps passwordAsked on needPassword(); pending must hide even if a previous server had required it: whenever a new learnPassword() (or start() re-ask after server switch) begins, hide first, then set from the answer. Callers that already showed the field because login was rejected must keep it (that rejection path sets required and bumps the counter so a stale pending answer cannot hide it again — preserve that guard order).
- Existing tests assert "a console that cannot be asked keeps the field": after config fetch settles (error status, network error, non-false answer) the field must be shown. Pending-only hiding must not break settled-error cases. Tests opening with ?stay and waiting for /auth/config must still pass; tests asserting field present immediately after opening a password console must wait for config answer (adjust only tests this legitimately breaks).
- Backend: serveConfig is a value copied into server.cfg; s.password is a separate verifier built once in newServerWithContext. No mutex protects cfg today, many callers read s.cfg.authDisabled() concurrently. Do not introduce a data race: either guard live auth policy (password/passwordHash/authUnavailable + verifier) with mutex/RWMutex on server and route live reads through an accessor, or atomic.Pointer holding immutable auth snapshot consulted by authDisabled/authLocked/password checks. Choose smallest correct one following existing patterns; serveConfig.authDisabled() on snapshot value stays pure/testable. Startup-only uses keep static cfg.
- Sync point: in handleConsoleSettingsPut, after config file write committed and alongside endSessionsForPasswordChange, install new live policy:
  - clear: password="", passwordHash="", verifier=nil, unavailable="" (unless previously locked and new saved state still cannot be read — see Decisions).
  - set: password="", passwordHash=newPasswordHash, verifier = newPasswordVerifier("", newPasswordHash), unavailable="".
  Build verifier before swapping; on verifier error keep old policy, log, do not swap. Swap atomic w.r.t. concurrent handlers. endSessionsForPasswordChange behaviour stays as-is.
- Invariants: swap only after durable write; failed write leaves old policy; concurrent settings writes serialised by settingsWriteMu held for PUT, readers must still be race-free. reloadRuntimeConfig must not resurrect stale password policy — check whether it touches s.cfg/s.password (currently does not) and keep it that way.

### Scope

In: web/console-nsh/pages/login/LoginPage.tsx (+ tests login-no-password, login, logout-stays, login-errors, login-server and any legitimately broken), cmd/mistermorph/consolecmd/serve.go, console_settings.go, auth.go/auth_policy.go only if needed for snapshot accessor, Go tests in cmd/mistermorph/consolecmd/.
Out: no placeholder/notice copy, no new config keys, no changes to resolveConsoleAuthPolicy startup semantics, no session/token format changes, never paths from factory.toml.

### Decisions

- Pending hides, failure shows: from item text. Settled-error tests define "failure shows".
- Locked console: re-resolve from just-written serialized/file using resolveConsoleAuthPolicy rather than blindly clearing unavailable: install exactly what re-resolution of saved console.password/console.password_hash yields. Preserves locked when saved values still cannot resolve, unlocks only into genuinely saved state. Prefer re-resolution for both set and clear if clean; if in-request values provably identical, installing directly acceptable — say which in report.
- Server switch: ServerDialog.onSaved already calls start() which re-asks; hiding at start of re-ask satisfies pending-on-switch. Do not add second fetch path.

### Checking

- Go: go test ./cmd/mistermorph/consolecmd/ covering: clear via settings PUT flips /auth/config to password_required:false, passwordless login succeeds, withAuth passes without token; set via settings PUT flips to true, old password 401, new succeeds; locked preserved when re-resolution still fails (unit-test sync helper if full PUT heavy). Race detector on consolecmd if feasible.
- Console: nsh check in web/console-nsh; web/console-nsh/scripts/test.sh for login-related files at minimum, ideally full script. Add test field absent while /auth/config pending (deferred handler), appears when settles to required, stays absent when settles to not-required.
- Full required test from factory.toml must pass.

## factory · 2026-12-25 21:15

Built on `factory/FT349-console-login-hide-password-when-unset` (commits b2bce985e, ed9ff5ebb) and pushed. Now in `review/`.

What changed:
- Login page: password field is absent while `GET /auth/config` is pending (load and server switch); it appears on any answer but a plain `password_required: false`, on failure/unreachable, or after an empty login is rejected with 401. No copy or notice added. A late answer cannot hide a field a rejected login brought back; nothing typed for one server is sent unseen to another.
- Backend: saving `new_password` or `clear_password` in Settings now updates the running server's login policy at once. The policy is one immutable snapshot behind an `atomic.Pointer`, read via `authState()` by withAuth, login, `/auth/config`, renew, device trust/devices, secret reveal and the WeCom gate. `reloadRuntimeConfig` does not touch it.

Decisions: re-resolution for both set and clear (load saved config, then `resolveConsoleAuthPolicy`), so an env-supplied password still stands after clearing the saved one, an unreadable saved password keeps/locks the console, and a locked console only unlocks into what is actually saved; if no verifier can be built the old policy stays and a warning is logged. Sync runs detached from request cancellation. Out of scope: a generic reset of `console.password` via settings still waits for restart; only `new_password`/`clear_password` sync live.

Installs: Go toolchain 1.27.5 into the Go module cache (GOTOOLCHAIN=auto; machine pins 1.26.10) and go.sum-pinned modules. No other installs.

Tests: full required gate passes (`gofmt -l` clean, `go vet ./...`, `go test ./...`, 179 packages), `go test -race ./cmd/mistermorph/consolecmd/` passes, `nsh check` clean, full `web/console-nsh/scripts/test.sh` passes (267 files; 10 non-login files failed in the parallel pass and passed on the script's own rerun). New Go tests in `auth_live_sync_test.go` and new Console pending/server-switch tests in `login-no-password.test.tsx` / `login-server.test.tsx` (all fail against the old code).

Not checked: the login page was not opened in a browser (headless nsh tests only); live sync not tried against a running `morph console` process (handler-level Go tests only).

## factory · review · 2026-12-25 21:23
head: b2bce985e83826479d7b784e0bb8903e50068295
verdict: pass
notes:
- [P2] web/console-nsh/pages/login/LoginPage.tsx:578: after typing a password for server A and switching servers, `onSaved` re-runs `start()` but does not clear the typed password; when server B also requires a password the field reappears with A's password and a login would send it to B. Clearing the password field on server switch must hold. Pre-existing on base; the pending-period submit guard does not cover this settled case.
- [P2] web/console-nsh/pages/login/LoginPage.tsx:325: automatic passwordless login that gets a 401 only logs a warning; if `GET /auth/config` then still returns `password_required: false`, the field stays hidden until a manual login attempt. Automatic and manual 401 handling must agree on bringing the field back. Pre-existing on base.
- [P3] web/console-nsh/components/settings/ConsolePasswordPanel.tsx:51: the password setting still shows a `RestartTag` ("Restart required") although saving `new_password`/`clear_password` now applies to the running server at once, so the label misleads. The tag should go, or apply only to a generic `console.password` reset that still waits for restart.

## factory · 2026-12-26 09:19
Shipped (scheduled auto): merged into `master` as `f6e0f1f6` (`f6e0f1f68fe279375b033dc87d985aab7c8b475a`), tagged `v0.3.217` (at `ce0dc05b`). Item tests (`gofmt`, `go vet`, `go test ./cmd/mistermorph/consolecmd/...`, `nsh check`, login Console tests) and full base gate (`gofmt`, `go vet ./...`, `go test ./...` 179 packages ok, `nsh check`, full `web/console-nsh/scripts/test.sh` 270 files 0 failed) pass. Linked issues/PRs: none. Branch not deleted.

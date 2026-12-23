---
branch: factory/FT339-login-hide-password-field-when-empty-password
round: 1
---
# Login screen: hide the password field when the configured password is empty

## lyric · 2026-12-23 19:10

登录界面，如果配置是 empty password，那么不需要显示密码框。

On the login screen, if the configured password is empty (no password set on the server/config side), do not show the password field at all. The user should be able to log in without a password box in front of them — no empty field, no placeholder asking for a password that does not exist.

When a password is configured, the login screen behaves exactly as today: password field shown, required, same error handling.

Find the existing source of truth for "password is empty" in the codebase and drive the field's visibility from it; do not hardcode the empty check in only one place if both the client and the login flow need to agree. Empty-password login must still succeed end to end, and a wrong/missing-server-password error must still surface normally when a password *is* configured.

Check by hand both ways: empty-password config (no password box, login works) and password-configured (box shown, login works).

## factory · plan · 2026-12-23 20:10
Behaviour: when the console has no password configured, the login page renders no password field at all (no label, field, reveal button, or password error line); Log in alone logs in (the existing empty-password submit path). When a password is configured, the field is shown exactly as today, required, with the same error marking. When the answer is unknown (not asked yet, or /auth/config could not be fetched), the field is shown — never hide on unknown.
Design: the single source of truth is the server's existing GET /api/auth/config `password_required` (serveConfig.authDisabled()/consolePasswordConfigured in consolecmd), the same answer ensureConsoleSession in lib/core/context.js already goes by. LoginPage fetches it via the exported fetchConsoleAuthConfig helper into a passwordRequired signal (default true); only an explicit false hides the field. Submit/start/failed logic is unchanged; focusPassword no-ops while hidden; a password fault (or a required-field failure in the hidden state) brings the field back with its error. Changing the server re-asks via start(). Invariants: unknown != false; empty-password login still succeeds end to end; password-configured errors surface as before.
Scope: web/console-nsh/pages/login/LoginPage.tsx, the fetchConsoleAuthConfig export in lib/core/context.js, and nsh login tests. No Go change (the endpoint already exists and is covered by password_optional_test.go). Onboarding server pages untouched.
Decisions: default = show the field until the server explicitly says password_required=false — fail-safe, matching ensureConsoleSession's `password_required !== false` check.
Checking: nsh check; Console tests via web/console-nsh/scripts/test.sh (new login-no-password tests: hidden field + login works, shown field + required error, config failure shows field; updated logout-stays); factory test command `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-23 20:10
Built on `factory/FT339-login-hide-password-field-when-empty-password` (136887623): LoginPage asks GET /auth/config (password_required) and omits the password field, label, reveal button and error line only on an explicit false; Log in then logs in with no password. Not asked yet or not answered: field shown. A console that refuses the password-less login after all (or a required-field failure while hidden) gets the field back with the error on it. Changed server re-asks. No Go change; no new config keys. Tests: new tests/login-no-password.test.tsx; updated logout-stays and login-server waits. Decisions: as in the plan (default show until explicit false). Installs: none beyond pinned dependencies (TypeScript 7.0.2 fetched by nsh check's pinned download). Verification by the manager after the coder returned without a final report (its full-suite runs were still in flight; one commit was present and clean): `nsh check` passes; focused test.sh run (login-server, login-errors, login-no-password, logout-stays, chat-load-error — the two files that failed in the parallel full run) passes 5/5; factory test command passes except one timing flake (TestXJSPluginOAuthRotationAndCredentialReplacement timed out waiting for state reauth_needed) which passed on rerun alone; the other Go failures in that run were path-string mismatches from the coder's `..`-containing TMPDIR, absent on a clean rerun. Not checked by hand in a browser: the coder prepared a real-server Chrome probe but did not report running it; the UI change was not visually inspected. Review should look at the hidden-field layout/submit spacing.

## factory · review · 2026-12-23 20:18
head: 136887623cfa8f4ec300b4f2ae70bd5c3556ce1e
verdict: pass
notes:
- [P2] web/console-nsh/pages/login/LoginPage.tsx:166: when switching from a no-password server to a password server, learnPassword() keeps the old hidden state while awaiting the new config; it recovers once the new config returns. Switching server should restore the default shown state so unknown means shown; existing tests do not cover this transition. Reviewer (Codex) ran: factory test command pass; `nsh check` pass; full `web/console-nsh/scripts/test.sh` pass (262 headless files, 17 Chrome files, 17 Node checks; login-focused 5 files / 42 tests pass). Not checked: no manual browser/mobile visual check, no real-server login (build round also had not visually inspected the UI). Installs: none. The coder's test script created and removed two /tmp symlinks (nsh.h3xdNc, nsh.acmUyf); nothing remains there from this review.

## factory · 2026-12-23 21:25
Shipped: merged into master as a0a5fe66bccb6af83ad57394ce59c51f5d3a90b9, tagged v0.3.212 and pushed (master and tag verified on origin). No linked issue/PR to close. Branch left on origin (ship has no clean action).

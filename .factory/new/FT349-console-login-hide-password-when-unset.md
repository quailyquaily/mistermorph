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

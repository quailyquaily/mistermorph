# Login screen: hide the password field when the configured password is empty

## lyric · 2026-12-23 19:10

登录界面，如果配置是 empty password，那么不需要显示密码框。

On the login screen, if the configured password is empty (no password set on the server/config side), do not show the password field at all. The user should be able to log in without a password box in front of them — no empty field, no placeholder asking for a password that does not exist.

When a password is configured, the login screen behaves exactly as today: password field shown, required, same error handling.

Find the existing source of truth for "password is empty" in the codebase and drive the field's visibility from it; do not hardcode the empty check in only one place if both the client and the login flow need to agree. Empty-password login must still succeed end to end, and a wrong/missing-server-password error must still surface normally when a password *is* configured.

Check by hand both ways: empty-password config (no password box, login works) and password-configured (box shown, login works).

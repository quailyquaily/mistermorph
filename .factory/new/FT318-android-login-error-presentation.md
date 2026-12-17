---
source: console design review
branch: factory/FT318-android-login-error-presentation
round: 1
---
# Android login: show connection errors at the server field, not under the password field

## lyric · 2026-12-18 07:25
The Android login screen shows a DNS failure as red text under the password field, with a red border on the password field, and the server field left unmarked. The message is the raw exception, the second line sits about 3dp above the Log in button, and there is no icon, so it reads as a password error when the server is the thing that failed.

A full design mock of the intended result is `login_redesign.html` (four frames: connection failure and wrong password, light and dark). Render it in a browser to see the target; it is a design reference, not code to copy.

### Expected behavior
- **Errors go where the cause is.** A connection-class failure (DNS, timeout, refused, TLS, 5xx) is shown under the server field and must not mark the password field. Only an empty or rejected password marks the password field, with a single line under it. An unrecognised failure falls back to the server field.
- **Copy is written, not dumped.** Do not print the exception text. A short title plus one line telling the person what to do (for a `.ts.net` host, mention checking that Tailscale is connected and the address is right). Keep the raw error behind a collapsed, selectable "Show details".
- **Branch on a typed error, not on matched exception strings**, so a dependency change does not silently break the mapping.
- **Spacing** is owned by the parent layout: 8dp label-to-input, 12dp address-to-error, 24dp between field groups, 6dp under a password error, 20dp above the button. No fixed height on the error area; content below is pushed down.
- **The error block** has a warning icon, a bold title and a regular description on ~20dp line height, light and dark palettes that stay legible, and a >=48dp target for "Show details". Error state must remain readable in greyscale (icon plus weight, not colour alone).
- The server address stays on one line, `host:port` not split, with a wrap fallback for a host long enough to overflow the card.
- "Change server" sits at the end of the server label row with a >=48dp target. The page has a product title, the language entry sits centered outside the card, and the button loses the stray line above it.
- A connection failure must not clear a password the person already typed; logging in clears the previous error, changing server clears connection errors, editing the password clears only the password error.

### Acceptance checks
- With the host unresolvable, log in: the error appears under the server field, the password field keeps its normal border, and any typed password is still there.
- With a wrong password: only the password field is marked, with its single line.
- Check light and dark, English and Chinese, at 200% font scale: nothing is clipped, overlapping, or pushed off-screen; the error area scrolls into view.
- Verify the error state is still recognisable in a greyscale screenshot.
- Run the configured repository and Console checks/tests.

Scope: the login screen's error presentation and layout, and the error classification it needs; no redesign of unrelated settings or the rest of the app.

## Notes from the review
- The screenshot was 864x1920, host `nest.tail5e263.ts.net:10060`. It could not show whether a connection failure clears the password field: check that in code before deciding the current bug list.
- The error mapping needs the backend to distinguish DNS, timeout, TLS, refused and 5xx from a 401; confirm it does, and if not, that is part of this item.

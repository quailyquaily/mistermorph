---
branch: factory/FT330-desktop-first-launch-connection-choice
---
# Desktop: choose local kernel or remote server on first launch

## lyric · 2026-12-22 08:02
On the desktop client’s first launch, before Setup, show a simple page that lets the user choose between using the built-in local kernel and connecting to an existing remote endpoint. Today the local kernel starts and its automatic login can take the user straight into Setup before the server selection is offered.

### Expected behavior
- Show the choice before starting the local kernel or entering Setup on a fresh installation. The page contains a title, two illustrated selectable options, and a Next button; no descriptive text. Take the illustrated selection style from the existing chat mode chooser.
- Choosing the local kernel and pressing Next starts the local kernel and continues the existing local first-run/Setup flow.
- Choosing the remote endpoint and pressing Next continues to the existing remote server address and login flow without starting the local kernel or requiring local Setup. In this context the remote address is a Morph Console server, not a `console.endpoints` Runtime API or relay runtime URL; use the existing server connection semantics.
- Persist the confirmed choice using the existing desktop connection settings as appropriate. Subsequent launches with an existing saved connection continue to use it without showing the first-launch chooser again. Do not disrupt existing installations or remove the existing way to change servers. A failed or incomplete remote connection must not strand the user: allow going back or changing the selection and retrying.
- Match existing desktop styling, themes, localization and accessibility, including keyboard selection and a clearly visible selected state. Only enable Next when a choice is selected.
- Add tests for fresh local and remote choices, launch ordering (remote does not start the kernel), persistence/restart, existing installations, and back/retry on connection failure. Verify the page and both flows in the desktop client.

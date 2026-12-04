# Console UI fixes: Usage page toolbar, Audit and Usage under Settings, unfolded Web console and Logging panels

## lyric · 2026-12-04 22:01

Some UI fixes for the Console (web/console-nsh):

1. The Usage page's top right has two buttons: they need to use the pilled toolbar design (the toolbar pill the chat page has at its top right).
2. Move the Audit entry to the Settings: Settings -> Audit.
3. On the desktop view, move the Settings entry below Usage in the main navigation, and let the two be a group: Settings just replaces the current Audit entry there.
4. Route "settings/runtime": rename it to "settings/usage". Remove the text "The JavaScript heap of this browser tab, not the agent: what the browser says it holds against its limit. The browser may round the figures or renew…" (the whole note). Move "App JS VM" below "Runtime Metrics".
5. Move the content of the advanced Console settings out: no need to fold them. Then move the content of the Web console sign-in row to the "Web console" panel, as its first row.
6. Settings -> System: move the System -> Logs row to the Logging panel, as its first row; then remove the "System" panel.

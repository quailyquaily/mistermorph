---
branch: factory/FT338-solo-hide-new-thread-button
round: 1
---
# Solo mode: do not show the new thread button

## lyric · 2026-12-23 19:10

Solo 模式不需要提供 new thread 按钮。

In the Console UI, when the current conversation is Solo, do not render/offer the "new thread" button (wherever it currently appears for creating a new work thread / topic from Solo). It must simply be absent in Solo, not disabled or hidden-but-present in the layout.

Everything else stays as-is: new thread creation from ordinary (non-Solo) topics keeps working unchanged, and no other Solo controls change.

Check by hand in Solo (button gone, layout not broken) and in an ordinary topic (button still works).

## factory · plan · 2026-12-23 19:33
Behaviour: in Solo the "new thread" affordance is absent everywhere it appeared — the wide Solo dashboard head button (SoloDashboard, solo-threads-new) and the mobile toolbar-pill button (ChatPage mobileActions, solo-threads-new-mobile) are no longer rendered (not disabled, not hidden-but-present). Ordinary (non-Solo) new topic creation (sidebar/FAB/shortcut startNewTopic) is unchanged. No new empty/error states; Solo dashboard content, head height and navigation unchanged.
Design: ChatPage no longer passes onNewThread to SoloDashboard; SoloDashboard drops the onNewThread prop and its button block (no caller remains after this change — the mobile sheet already passed none). Mobile pill keeps only the Solo threads/dashboard toggle; mobileActionCount for the Solo pair goes from 2 to 1 to match what renders. startNewSoloThread in chatController now has no UI caller; kept as a dead exported method because deleting it would pull in startedFromSoloDraft state outside this item's scope. Invariant: in Solo no solo-threads-new/-mobile element and no "New thread" Solo affordance exists in the rendered tree, wide or mobile.
Scope: in — ChatPage.tsx, SoloDashboard.tsx, tests/chat-coder-topics.test.tsx, tests/chat-solo-columns.test.tsx. Out — general new-topic FAB/sidebar/shortcut, other Solo controls, chatController startNewSoloThread semantics, i18n strings, backend/Go code.
Decisions: both Solo-specific buttons are in scope ("wherever it currently appears"); the chat-coder-topics Solo test that pressed solo-threads-new to start a direct-coder thread now asserts absence in Solo instead — a direct-coder thread can no longer be started from Solo's UI, which is the requested behaviour. Ordinary-topic direct-coder coverage in the same file is unchanged.
Checking: nsh check passes; full Console suite via web/console-nsh/scripts/test.sh — 261 files, 0 failed (incl. chat-solo-columns, chat-coder-topics, chat-solo-dashboard). Go gate (gofmt/go vet/go test) not run: the diff touches no Go files. UI not looked at by hand; evidence is the headless tests plus code inspection (pages/ has no solo-threads-new reference; startNewTopic paths untouched).

## factory · 2026-12-23 19:33
Built on factory/FT338-solo-hide-new-thread-button at df1a86f83 ("fix(console): drop the new thread button from Solo"), pushed to origin. Removed the wide dashboard-head and mobile-pill Solo new-thread buttons; mobileActionCount updated 2 -> 1. Tests updated to assert the button is absent in Solo (wide and phone). Tests pass: nsh check clean, Console suite 261 files / 0 failed. Installs: none. Not checked by hand: the UI itself (headless tests only); Go test gate not run (no Go files in the diff). startNewSoloThread is now uncalled from the UI and was kept deliberately (see plan).

## factory · review · 2026-12-23 19:49
head: df1a86f836336e8e8e4923d3a7b719ce4901a79a
verdict: pass
notes:
- [P3] web/console-nsh/pages/chat/chatController.ts:4559: `startNewSoloThread` (exported at :5825) now has no UI caller and is the only setter of `startedFromSoloDraft=true`; the `solo_thread_new` title branches at :1071 and :1387 are unreachable from the UI. Kept deliberately per plan (deleting it would pull `startedFromSoloDraft` cleanup outside this item's scope); ordinary new-topic flow still clears the flag at :4540. Not a defect for FT338.
- [P3] web/console-nsh/tests/chat-coder-topics.test.tsx:181: the old Solo direct-coder end-to-end (press +, pick coder, send, thread appears) is removed with the button; ordinary-topic direct-coder coverage in the same file is unchanged and still passes.

## factory · 2026-12-23 21:25
Shipped: merged into master as f871d58bce1e67d6e6ee4114a83803d94aa7b948, tagged v0.3.212 and pushed (master and tag verified on origin). No linked issue/PR to close. Branch left on origin (ship has no clean action).

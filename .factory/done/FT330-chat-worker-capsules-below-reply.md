---
branch: factory/FT330-chat-worker-capsules-below-reply
round: 1
---
# Move chat worker capsules below the reply

## lyric · 2026-12-22 08:03
In the Console chat view, move both subagent (spawn) and coder worker capsules from the top of the assistant reply to **below the reply and above the DETAILS row**.

Keep the existing capsule appearance, worker ordering, status updates, and click-to-open worker details behavior. The reply's DETAILS entry must continue to open the reply details, independently of the worker details. Handle replies with no workers and replies with multiple workers without leaving unnecessary space or duplicating capsules. Apply the placement consistently to running and completed workers and on desktop and mobile.

Add or update relevant Console tests to verify ordering and both detail entry points, and run the applicable Console checks.

## factory · plan · 2026-12-22 08:49
Behaviour: In Console chat, an assistant reply with workers shows the author line (if any), then the reply text (with step messages as today), then — only when workers exist — the worker roster (subagent/coder capsules, same order/appearance/press behaviour as today), then the existing reply footer row (status card with DETAILS entry and/or Copy). A reply with no workers renders no roster and no extra spacing. Multiple workers wrap in the same roster row(s) as today; running and completed workers behave the same. Pressing a worker capsule opens that worker's detail panel; DETAILS opens the reply detail independently; neither press steals the other's selected/focus state. Empty/streaming/error replies keep today's behaviour apart from roster placement (roster still not duplicated: exactly one roster per reply row).
Design: State stays in ChatHistoryItem (selectedWorker/focusWorker/openDetail) and ChatWorkerRoster (replyWorkers/rosterWorkers). Move the single ChatWorkerRoster block in agentBody from above stepMessages/reply to below the reply content and directly above the chat-reply-footer row. Keep it inside the same max-w/gap container so spacing comes only from the container gap when present. Do not change ChatWorkerRoster internals, activityDetail keys/kinds, or ChatStatusCard. Invariant: one roster instance per reply; roster visibility still gated on item.activity.workers; focus-return and selection logic untouched.
Scope: web/console-nsh/components/chat/ChatHistoryItem.tsx placement only (plus roster header comment), plus tests. Out of scope: roster appearance/order, worker detail panel, DETAILS footer internals, solo participant/source lists, backend/Go.
Decisions: Place roster immediately above the footer row to match "below the reply and above the DETAILS row" literally. Default if footer absent: roster still shows below reply text, with no empty footer row added.
Checking: nsh check in web/console-nsh; relevant existing tests plus a new chat-worker-placement test asserting order (reply text, roster, DETAILS/footer), both detail entry points, zero workers => no roster. UI was not visually looked at.

## factory · 2026-12-22 08:49
Built on factory/FT330-chat-worker-capsules-below-reply at 199177ae5: moved the single ChatWorkerRoster block in ChatHistoryItem.tsx from above the step messages/reply to below all reply content (step messages, reply text, solo sources, approval) and directly above the chat-reply-footer row; updated the stale header comments in ChatHistoryItem.tsx and ChatWorkerRoster.tsx. Roster internals, ordering, selected/focus logic and DETAILS footer unchanged. Decisions: as in the plan; no local design rework beyond the move. Installs: none reported (no unpinned installs).
Tests: gofmt clean; go vet ./... pass; go test ./... pass (186 ok packages in coder go.log, no FAIL); nsh check pass (manager rerun); new tests/chat-worker-placement.test.tsx 4/4 pass (manager rerun: finished reply order + both presses, no-workers reply, running reply, phone). Full Console suite via scripts/test.sh: ok tests/chat-worker-placement.test.tsx; 256 files, 1 failed file — tests/chat-solo-mode.test.tsx 13 passed, 2 failed ("a phone coming back to Solo keeps the panel as shut also when it was not open", "Android's Back from a thread clears the panel too"). Manager reran that file alone on this branch (same 2 failures) and on origin/master f74d92ece (same 2 failures), so it is a pre-existing base failure, not caused by this branch; not fixed here. Tests still failing on this branch: none of its own; the suite failure above is quoted for the review.
Not checked: the UI was not visually looked at (no screenshot/eyeball check in a running Console); layout is covered only by the placement test's layout assertions. Coder report was truncated in transit (suite still running in background when it returned; commit 199177ae5 and suite/go logs were verified by the manager). No paths written outside the worktree and TMPDIR other than installs/shared caches (manager /tmp diff for this run: none new).

## factory · review · 2026-12-22 08:56
head: 199177ae508fe49f4c31909827c886318fddda5e
verdict: pass
notes:
- [P3] tests/chat-solo-mode.test.tsx:196: pre-existing failure on origin/master (same on this branch, 13/15 both): phone returning to Solo panel-closed persistence assertion `expected [] to equal ["false"]`; not caused by this branch, recorded here only per base-failure separation.
- [P3] tests/chat-solo-mode.test.tsx:207: pre-existing failure on origin/master (same on this branch): `expected undefined to be "false"`; not caused by this branch.
Review (Codex, read-only): single ChatWorkerRoster at web/console-nsh/components/chat/ChatHistoryItem.tsx:681-694, below step messages/reply/solo sources/approval and directly above the DETAILS footer row; no workers => no roster/spacing; roster internals/order/appearance/selection/focus unchanged; worker and DETAILS presses independent; no backend/solo scope creep. Tests re-run in review: gofmt clean, go vet pass, go test ./... pass (186 ok), nsh check pass, 15 related Console test files 137/137 including new chat-worker-placement 4/4 and chat-detail-panel 26/26. Not checked: no visual/browser UI check; full serial Console suite not run. Installs: none unpinned. Worktree clean at head after review.

## factory · 2026-12-22 10:04
Shipped: merged into `master` at `ca45d4fc8`, tagged `v0.3.208` and pushed. No linked issue/PR to close. Branch not deleted (`clean` not in ship actions).

---
branch: factory/FT206-topics-list-remove-solo-entry
round: 1
---
# Topics mode: remove the Solo entry from the topic list

## factory · 2026-11-29 12:52
Recorded from the owner's NEW Morph UI fix request. Requirements only; commit and push factory_board. No implementation, build, review, release or shipping in this intake.

### Required behavior and scope
In Topics mode, remove the special Solo entry from the topic list. Keep the existing Solo/Topics dropdown as the only mode-switch control; do not add a replacement row, button or switch. Preserve both modes, their existing preference behavior, and access to the actual Solo conversation through the dropdown. This is a presentation change, not deletion of a topic, its history, or its backing identity.

### Acceptance criteria
- Topics mode shows no special Solo row/group in the date or tag lists, whether initially loaded, searched/filtered, restored from cache, refreshed or extended by pagination. Other existing list views must not expose a substitute Solo mode-switch entry.
- Ordinary topics, including pinned/tagged topics and Solo-started work threads normally visible in Topics mode, remain available with their existing ordering, filtering, selection and pagination behavior. Do not filter by display title: an ordinary topic named "Solo" is still an ordinary topic.
- The existing dropdown still switches Topics → Solo → Topics correctly on phone and desktop. Solo opens its existing conversation with history intact; switching back restores normal Topics behavior. Preserve existing preference persistence, unavailable-Solo fallback and endpoint isolation; no new persistence policy or setting.
- Topic creation, opening an existing topic, thread navigation and return-to-Solo/Back behavior remain unchanged. Removing the row must not remove the dropdown when the remaining topic list is empty.

### Regression checks
- Add focused Console coverage with the real Solo identity, ordinary topics (including one titled Solo), a pinned/tagged topic and a Solo-started work thread. Assert only the special Solo list entry disappears; check date/tag views, search, refresh/cache restoration and multiple-page loading without topic loss/duplicates.
- Check 360/390-wide phone and wide desktop layouts, including a Solo-only/otherwise-empty list, both themes and existing localized dropdown labels. Exercise dropdown switching repeatedly, reload with each saved mode, unavailable Solo, and endpoint changes without leaking another endpoint's selection.
- Preserve existing topic selection/creation and Solo-origin thread Back coverage. During implementation run repository-required Go gates and Console nsh check plus scripts/test.sh as applicable; report real-browser/native/visual checks not performed rather than claiming them from mocked tests.

### Source evidence, prior requirements and limits
Inspected origin/master 7f5f95e353b65337ebeeb84b0d672687cf72fa56 and all existing factory item text/IDs at factory_board 10259e16. Highest allocated ID was FT205; no existing item covers this request.
- web/console-nsh/components/chat/ChatModeMenu.tsx defines the existing dropdown; pages/chat/TopicSidebar.tsx renders it.
- pages/chat/chatController.ts, topicSidebarGroups, currently prepends soloTopicGroup in Topics date/tag views. Recheck current code before implementation; do not assume removing storage/server Solo handling is necessary.
- tests/chat-solo-mode.test.tsx provides mode/phone fixtures and preference checks.
- This intentionally supersedes only FT186's historical instruction to pin a Solo entry in the Topics list and associated expectations. Its Solo identity/history, backend availability, routing and other behavior remain in force; FT188, FT203 and FT204 navigation requirements remain unchanged. Preserve done records rather than rewriting history.
- Separate from FT207 (mobile Threads double-popup defect). No implementation, test execution or device reproduction was performed during intake.

## factory · plan · 2026-11-29 14:13

### Behaviour
Topics date/tag lists omit only the special Solo identity; agent/cron views must not introduce an equivalent mode switch. Ordinary topics, including a title of Solo, pinned/tagged topics and Solo-started threads, keep their normal ordering, searching and pagination. Solo identity remains loaded for the existing dropdown, persisted modes, history and navigation. Empty Topics lists still expose the dropdown if Solo is available. Unavailable Solo and endpoint changes retain their existing fallback/isolation.

### Scope
Remove the special Solo group injection in chatController and obsolete presentation-only references where appropriate; update existing tests that intentionally asserted the old pinned Solo entry. Add focused regressions around grouping, search, reload/cache/refresh and multi-page lists plus empty list switching. Do not change backend identity/history, storage policy, FT207 popup behavior or FT208 transition behavior.

### Decisions
Filter by existing identity helpers, never display title. visibleTopics already excludes Solo; use its existing groups instead of adding another filtering layer. Keep soloTopic/hasVisibleTopics semantics where needed for menu availability in an otherwise empty list. Follow the repository's actual pinned nsh version (AGENTS currently says 0.6.0) rather than installing a different version from an outdated board note.

### Checking
Run gofmt gate, go vet ./..., go test ./...; Console nsh check and scripts/test.sh. Exercise phone-sized 360/390 and wide layouts, both themes/localized labels through automated tests where practical; verify dropdown Topics/Solo switching, missing Solo, saved preferences, endpoint isolation and Solo-thread Back regressions. Report browser/native/visual checks not actually performed.

## factory · 2026-11-29 14:13
Built 431218be from master 7f5f95e3 with Claude Code. Removed Solo group injection and obsolete special row; retained identity-based exclusion, ordinary topics and Solo threads. Empty desktop Solo mode keeps the sidebar header/menu so switching back remains possible. Updated documentation/comments, four existing Solo test files, five fixtures and the mode-switch test helper. Added 19 focused list regressions. Backend change is comment-only. No persistence or backend identity changes.

Checks: gofmt gate, go vet ./..., go test ./... pass; manager independently reran all three successfully. nsh check passes; required Console scripts/test.sh passes (190 files, 0 failures, 326 seconds). New tests against old sources fail in 18/19 cases, confirming regression sensitivity. No unpinned installs. An optional solo.test.mjs case outside required gates fails on base too (expected record lacks participants); left unchanged.

Not checked: actual topic-list/dropdown browser interaction, screenshots/visual appearance, native builds/devices or live backend. New coverage uses headless mocked APIs (including sizes/themes); the suite's separate Chrome tests do not validate this UI change.

Execution exceptions reported by coder: an early command created and deleted a non-item-prefixed temporary null file without checking prior existence; prior data at that name cannot be ruled out. The coder also wrote Claude agent memory/session state outside the permitted task directories; no content from that memory was included in commits. CLI cwd/session temporary writes and potential writes through a shared nsh link were reported; the complete extent was not independently verified. These are process violations, not required feature changes. No further outside cleanup attempted. CLI temporary path tracking remains in the run's outside inventory. Required tests used throwaway HOME/XDG/tool caches; some non-test inspection commands used the normal HOME.

Branch pushed. Move new/ → review/ for independent review; not merged or shipped. Initial push needed command-local credential.useHttpPath=true and then succeeded.

## factory · review · 2026-11-29 14:28
head: 431218be619303218a13f1d8f537da435b99b70f
verdict: pass
notes:
- Independent Claude Code review of master 7f5f95e3...431218be: all 17 files and every hunk inspected; no qualifying findings. Solo exclusion remains identity-based; menu availability, ordinary topics, Solo threads and empty-list navigation preserved. Tracked files and HEAD unchanged by review.
- Required gofmt gate, go vet ./..., go test ./... pass (172 packages). nsh 0.6.0 check passes. First required Console run aborted three Chrome files at startup because the absolute TMPDIR socket path was too long; full rerun with a relative path to the same task temporary directory passed: 190 files, zero failures, 326 seconds. Manager checked resulting logs. This environment failure was resolved without source changes.
- New list regressions fail 18/19 against base sources. Additional head-copy probes passed for pinned/tagged ordinary topic titled Solo, Solo deep links, older-page loading from Solo-only lists, 360-wide Back navigation and desktop/phone resizing. Optional solo.test.mjs has one identical failure on base and head; not introduced by this item. No installs.
- Not checked: real browser interaction/visual layout of the changed list and dropdown, native devices/builds or live backend. Existing suite Chrome checks cover other surfaces. Empty Solo desktop sidebar has no explanatory empty state; the existing New button behavior is unchanged. Switching to Topics with Solo open intentionally retains the conversation without a selected list row.
- Execution disclosure: coder reports CLI-managed transcript/task/session writes outside permitted task directories, possible Go telemetry from initial normal-HOME inspection, and Chrome startup aborts reported to the system crash handler. Some shared CLI writes cannot be attributed because another session ran concurrently. No agent-memory write or deletion reported. Outside-path inventory retained locally; no external cleanup attempted. Tests used throwaway HOME/XDG/cache settings. Ignored test artifacts remain in the worktree.
- Move review/ → ready/. No merge, tag or release performed.

## factory · 2026-11-29 23:01
Shipped on the owner's word, with the other items in ready/ (FT205–FT210). Merge commit b4f97b1e, tag v0.3.150, master pushed at d6ad8cfc. One conflict, in pages/chat/chatController.ts (showTopicSidebar): this item kept the list visible in an empty wide-window Solo so its mode menu stayed reachable; master had since removed that menu from Solo's head (2e3f142f, the owner's decision), so master's rule was kept. Seven wide-window cases of tests/chat-solo-list.test.tsx were adapted to that in 91efdce0: Solo has no menu there, and the way back to Topics is Settings › General.
On the merged master: gofmt, go vet and go test ./... pass; nsh check passes; scripts/test.sh ran 197 files with one failure, scripts/color-steps.test.mjs on a border colour in master's own CoContributors.tsx, fixed in d6ad8cfc and re-run alone (the whole suite was not run again after that one-class change). No linked issue or pull request. Branch kept (ship has no clean action).

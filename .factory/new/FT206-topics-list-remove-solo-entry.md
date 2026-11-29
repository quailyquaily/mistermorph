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

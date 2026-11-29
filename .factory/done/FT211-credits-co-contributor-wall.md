# Credits: co-contributor wall and individual requirement-contributor pages

## factory · 2026-11-29 20:52
Owner requested adding this design to backlog only. This is not authorization to build, ship, or publish contributor identities. Claude Code completed the preceding read-only repository-specific design; this section records that proposal, not a new owner specification. Keep this item in backlog until explicitly promoted.

### Goal and scope
Recognize people whose valuable requirements were accepted and implemented, separately from code authors. Extend existing Credits with a co-contributor wall and an individual product-internal page for each published person. Retain code contributors and open-source/license sections. One person may appear in both contributor categories; do not rank requirement contributors by commit counts.

Wall cards show approved display name, optional avatar with fallback, and accepted-requirement count, sorted by display name. Each individual page includes an optional approved GitHub link and one-sentence summaries of accepted requirements, scope/platform, first implementation commit links or an explicit pending-verification state, and optional follow-up implementation links. Explain that proposing a requirement does not imply authoring its code.

### Repository-specific design proposal
- Prefer the existing assets/credits/data.json as the single static source; no accounts, database, runtime GitHub lookup, or separate public-profile system.
- Add co_contributors with stable id, display name/link, consent confirmation, and nested requests. Each request has stable id, one-sentence summary, scope, attribution status/source, first-implementation verification status and full SHA when verified, optional mainline merge SHA and follow-ups. Generate commit URLs from the repository and full SHA.
- Update Go types and validation together: the current decoder uses DisallowUnknownFields. Maintain consistent CLI/API behavior; a frontend receiving an older response without the new field treats it as empty.
- Reuse SettingsCard, CARD_CORNERS, current light/dark themes, grid, typography and avatar fallback. Mobile wall uses fewer columns; profiles use a single-column list, not a wide table.
- Proposed route: /settings/credits/<id>, preserving endpoint-prefix handling. Keep Credits selected in desktop settings navigation. On mobile, profile -> Credits wall -> settings list; browser/system back and in-page back agree. Cover direct links, refresh, authentication/setup continuation, scroll restoration, and unknown IDs.

### Acceptance, attribution, evidence and privacy
- Count a requirement as accepted only when a maintainer confirms its value and implementation correspondence, and the implementation is on mainline. Plans or discussions alone are not delivered requirements.
- Attribute using a public issue/PR/discussion or maintainer-verified private feedback. Owner-supplied attribution is a claim to verify, not repository-proven authorship. Do not infer requirement origin from the commit author.
- Define platform, entry point and feature scope before selecting the earliest commit that fully implements that scope. Record the original implementation SHA for ordinary merges and optionally the mainline merge SHA; use the final mainline SHA for squash/rebase. Earlier implementations, platform extensions, refactoring and fixes must not be conflated. An implementation predating feedback cannot be attributed as caused by that feedback.
- Never guess a SHA. Unverified first implementation remains empty and visibly pending verification; independently confirmed acceptance and attribution may still be displayed honestly.
- Obtain permission for public name, link, avatar usage and summary before publication. Unapproved identity drafts and private evidence stay OUT of public repository files, PRs, embedded JSON and API responses, not merely hidden by UI. Prefer storing only approved entries in public data. Do not include private messages, internal task links or emails. Explain removal limits for already published releases/Git history.
- The owner supplied an example person and three requirement attributions; their identity is deliberately omitted here pending public-signature authorization. Keep examples generic until permission and scope are confirmed.

### Research evidence to recheck when promoted
Design baseline: origin/master 2e3f142f4f5cea7ac799f8478c5d1ef048d66d55 (2026-11-29). These are implementation candidates, NOT verified first-implementation attribution records:
- Desktop HTTP/SOCKS5 proxy settings: 1707f05c83911431fa8b621681ca7a5485268b23 (on baseline mainline); confirm intended proxy scope.
- Desktop composer file/directory drag-and-drop: 090424361c279aacd4ef0f4ebbe7683c92914263. Earlier Web chat file drop: e3ab078cf55c45d21623e2179fea77ce9c65948d. Both on baseline mainline; scopes differ.
- Earlier Web image paste: 3a50a38c784dad10e8558ff1170c457daacbe856; later NSH image paste extension: 799dfcd62a4aa748489f2b84da7444ae71bba409. Both on baseline mainline. Distinguish images from ordinary files and platform differences.
- 7c78f76f7217466277ef2a8e11f5b593f89edcd0 was NOT on baseline mainline; do not present it as delivered then. Recheck current status, including FT205, when building.
Commit links use https://github.com/quailyquaily/mistermorph/commit/<full-sha>.

Generic profile draft: approved display name; GitHub link if authorized; disclaimer separating requirement contribution from code authorship; three scoped summaries for proxy, composer drag/drop, and clipboard support; first implementation: pending verification for each until evidence is resolved.

### Likely files and verification
- assets/credits/data.json
- internal/credits/credits.go and credits_test.go
- cmd/mistermorph/credits.go
- cmd/mistermorph/consolecmd/credits.go (existing GET /api/settings/credits)
- web/console-nsh/components/settings/SettingsCreditsPanel.tsx
- web/console-nsh/pages/settings/SettingsPage.tsx and lib/router.ts
- web/console-nsh/lib/i18n/index.js (Chinese/English/Japanese)
Recheck latest architecture before implementation. Test schema/state/ID/SHA validation and exclusion of unapproved/private data, CLI/API consistency, old-response compatibility, empty/error states, avatar fallback, profile deep links and unknown IDs, desktop/mobile navigation and accessibility. Follow repository-required Go and NSH checks; manually inspect light/dark and mobile layouts. No implementation or tests were performed as part of this backlog intake.

## factory · 2026-11-29 22:20
Moved to done on the owner's word. The owner had it built directly on master, outside the factory's build and review runs: commit d50939b2 (2026-11-29), pushed. No item branch.

What shipped differs from the proposal above, by the owner's decisions during the build:
- The wall is a page of its own, /settings/credits/co-contributors, opened from one row on Credits; a person is /settings/credits/co-contributors/<id>, a panel at the right of the wall on wide windows (as Contacts' panel) and a level of the Settings page on phones, three tiles in a row.
- The wall's order is the reader's: most requests (default), name, oldest or newest first.
- A request shows its sentence and a link to the commit that first built it. The Console shows no scope tag, no follow-ups, no pending text and no sentence about asking versus coding; the CLI keeps them.
- Requests carry accepted_at. Schema and entry rules: docs/console/credits-co-contributors.md.
- First entry, added and named by the owner: linhui0813-byte, with FT191 (1707f05c), FT195 (09042436) and FT197 (799dfcd6) as the first implementations.

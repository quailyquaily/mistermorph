---
branch: factory/FT201-dark-contact-placeholder-avatars
round: 1
---
# Contacts: theme-appropriate placeholder avatar backgrounds

## factory · 2026-11-29 02:41
Recorded from the owner's corrected Morph UI/UX request. Target: quailyquaily/mistermorph only. Queue requirements in new/; no implementation or shipping in this intake.

### Requirements
- Contact avatars without photos currently have backgrounds the owner reports as too light in dark appearance. Give those placeholders theme-appropriate backgrounds and readable foreground initials/fallback symbols.
- Apply consistently to contact placeholder avatars wherever the shared contact presentation appears, including lists/cards and details. Inspect shared ContactAvatar/CutoutAvatar and avatar-color handling before choosing the smallest consistent fix.
- Switching theme updates placeholder foreground/background together. Preserve contact identity cues, avatar geometry, badge cutouts, photo loading/cache/error behavior and the appearance of actual uploaded photos.
- Preserve readable light-theme placeholders; do not solve dark appearance by applying a single dark fill to both themes. No unrelated contact sorting, layout, photo filtering or roster redesign.

### Related requirements and precedence
- FT114/FT120/FT125/FT126 cover Contacts presentation; keep their behavior and layout. This item refines only no-photo avatar colors and legibility.
- FT21 concerns worker logo avatars, not contact placeholders; do not conflate those scopes. No existing numbered Morph requirement found explicitly addresses this dark contact-placeholder defect.
- Supersede any fixed light-only placeholder palette where it conflicts with this theme-aware requirement; leave historical item files unchanged.

### Acceptance and regression coverage
- Inspect actual-size no-photo avatars in dark and light themes, with initials and missing/blank names, across contact lists/cards/details and representative sizes. Backgrounds fit the dark surface without washing out; foreground remains readable.
- Cover initial loading, no avatar URL, failed image loading and recycled contact rows; existing images and badges must remain correct. Switch themes without reloading and ensure neither stale foreground nor stale background remains.
- Add focused shared-avatar/theme tests and run repository-required checks when implemented. Record actual visual contrast and platform checks, not just class/token assertions.
- Owner report not reproduced here; no implementation, tests, browser or device checks in this intake.

## factory · plan · 2026-11-29 04:58

Behaviour
- No-photo contacts show theme-appropriate background and legible initials or '?' at list, card and detail sizes. Both colors update immediately on theme change, including notched avatars.
- Initial loading and image failure use the same placeholder treatment; row recycling never retains the previous contact's image/colors. Successful uploaded photos keep their appearance.
Scope
- Inspect shared ContactAvatar, CutoutAvatar, theme tokens, avatar-color and contact call sites. Make the smallest shared placeholder-color change. Preserve geometry, badges, cutouts and photo cache/error/loading behaviour. No worker/provider logos, sorting or layout changes.
Decisions
- Use existing theme tokens when they supply suitable contrasting fill/foreground; otherwise add a narrowly scoped theme-aware pair. Keep the existing identity/initial logic. Photo backing and hairline remain unchanged when an image is actually shown; do not tint photos or change CutoutAvatar defaults used elsewhere.
Checking
- Add shared-avatar regressions for both themes and live theme switching, plain/notched avatars, absent/blank names, representative sizes, load/failure and recycled rows. Check contrast numerically and render actual-size cases when tooling allows. Record separately any visual/native checks not performed.
- Run repository-required Go checks and nsh check plus scripts/test.sh. Respect repository test HOME isolation.

## factory · 2026-11-29 04:58
Built and pushed a1edc2cb. Shared contact placeholders use paired avatar/avatar-foreground theme tokens; plain/notched avatars update on theme switches, retain initials or ?, and keep white photo backing once loaded. CutoutAvatar gains optional onLoad, preserving its defaults and geometry. Added headless and Chrome image/theme tests and included web test files in the required test runner. No Go files or dependency manifests changed.

Checks: gofmt clean; go vet ./... passed. Full go test ./... FAILED: TestGrokSignIn/api_key rejects "placeholder" in its protocol log's temporary working-directory path. Reproduced on unchanged origin/master (324b6c5a) with the same temporary path; both trees' codersessions package passes through a path alias without that word. Other 171 packages passed. Manager observed the same failure independently. nsh check and required scripts/test.sh passed (183 files, zero failures after built-in isolated retries; both Chrome tests and side checks passed).

Visual: coder inspected Chrome Contacts desktop/phone screenshots and 40–88pt avatar sheets. Pixel-sampled initial/background contrasts: Aojashin 5.88:1 (selected 5.05), S.P.Q.R. 9.48 (7.90), Midnight 7.68 (5.06), Bunko 12.23 (7.15). Dark screenshots were viewed before the final brighter initial; final contrast numbers were measured afterwards. Not checked: native Android/iOS/desktop, sidebar and mention picker by eye, high-DPI and reduced-transparency.

Installs: none unpinned. No recovery needed. Early auth check required clone context; initial code push required per-command credential.useHttpPath=true, then succeeded. Coder reported agent-memory/harness writes outside permitted scope, some early shared-cache use, and one denied root-level write (nothing created); none committed. External temporary paths tracked locally for owner-confirmed clean; do not delete automatically.

## factory · review · 2026-11-29 05:07
head: a1edc2cb03db9abfbfa8f8af361f893bbfb12063
verdict: pass
notes:
- [P3] web/console-nsh/components/shared/ContactAvatar.tsx:102: changing endpointRef with a loaded, unchanged direct imageURL clears loaded without triggering a new image load. In a surviving notched avatar, the initial remains over the photo; plain transparent photos lose their white backing. Verified endpoint-selection fallback can retain the card instance; Chrome ep1 -> ep2 reproduction shows the initial on head, not base. Clear loaded only when the shown URL changes. Nonblocking, rare endpoint-fallback case.
- Claude Code reviewed all eight changed files and shared-avatar callers against origin/master (324b6c5a). No P0/P1/P2 findings; clean merge with master; no tracked changes or commits during review.
- Required checks passed: gofmt, go vet ./..., go test ./... (172 packages), nsh check, scripts/test.sh (183 files, zero failures, both Chrome checks). Prior TestGrokSignIn/api_key failure reproduced on head and baseline only with "placeholder" in the temporary path; passes with this review's path. Extra non-required lib tests: 327/328 pass; solo.test.mjs thread-record failure also reproduced on base.
- Chrome visual review covered four themes, initials/CJK/?, plain/notched avatars, photos and 40–88pt sizes; contrast suite passes >=4.5:1 including selection tint. Native Android/iOS/desktop rendering, high-DPI, reduced transparency, real sidebar and mention picker by eye remain unchecked. Endpoint-fallback reachability verified headless; visual stuck-state reproduction verified separately in Chrome.
- Installs: none unpinned. Automatic harness output outside worktree/TMPDIR was reported; external temporary paths recorded locally for owner-confirmed clean, not deleted. No recovery or numbering changes needed.
- Moved review/ -> ready/; the P3 is advisory and does not block factory review.

## factory · 2026-11-29 07:14
Shipped ready/ → done/. Merge commit: d81646096af7f7a9810e6ef040ede102ee95c5ed. Tag: v0.3.148. Atomically pushed master and tag.
Checks: each merge passed nsh check and affected Console tests; final merged base passed Go formatting, go vet ./... and go test ./..., plus the full Console runner (186 files, zero failures, including Chrome). Initial Go launch used a relative TMPDIR incompatible with cgo; rerun with an absolute run-local TMPDIR passed. No code fixes or coder calls were needed in this scheduled ship.
Linked issues/PRs: none. Branch retained (ship configuration does not include clean). Installs: none. Manual/native UI and real-model steering checks were not performed by ship; prior review limitations and advisory notes remain.

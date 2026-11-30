---
branch: factory/FT217-avatar-failure-fallback-and-theme-surfaces
round: 1
---
# Avatar failures: reuse existing defaults and theme-aware surfaces

## factory · 2026-11-30 16:59
Recorded by the manager from the owner’s request. This is requirements intake only: add to new/; do not implement, build, review, ship or deploy in this intake. Owner wording and manager-derived acceptance are separated below; no owner signature is impersonated.

### Owner request (translated)
In dark appearance, a Telegram avatar that cannot be fetched looks white. Make every unavailable-avatar case use its existing default-avatar behavior consistently. This includes the previously investigated avatar issue, not only the three subsequent Solo UI requests.

### Verified current scope
- Follow up on completed FT201; do not repeat its delivered placeholder-theme change. Current ContactAvatar.tsx already uses theme avatar/avatar-foreground tokens, keeps initials (or ?) until its loaded URL matches, and evicts the cached download on image error. The earlier claim that it always has bg-white or hides initials as soon as a URL exists is outdated on this base.
- ContactAvatar still intentionally uses white backing for a loaded photo. Trace the reported Telegram case through download, cache, image decoding and actual drawing before choosing a fix. A blank/invalid/zero-dimension image that does not raise onError is an investigation case, not a confirmed root cause. Do not classify a URL or successful HTTP response alone as a usable photo.
- ContactCard.tsx KindAvatar still draws its kind badge with bg-white; adapt the decorative badge surface and icon contrast to the theme while preserving geometry and identity marks. Do not indiscriminately recolor legitimate photo pixels or transparency backing.
- AgentSwitcher.tsx AgentAvatar has an existing empty-disc default and no image failure handler. ImageUploadField.tsx ImageFace has existing defaultImage/defaultMarkup/cube choices but no preview failure handler. Reuse each context's own defaults on failure, including inline and dialog previews. Do not replace all missing avatars with the app logo. Inventory other avatar call sites for the same failure pattern; exclude unrelated content images/provider logos.

### Derived acceptance / implementation guidance
- Absent URL, download failure, unusable cached bytes, decode error and unusable/zero-size image results leave a visible context-appropriate default, not a white or empty image covering it. Keep defaults during loading until usable image evidence exists, without adding arbitrary per-avatar pollers or speculative networking changes.
- Preserve valid cached images, cache reuse and endpoint isolation. Broken cache entries may be invalidated; do not clear all successful caches on every refresh. A source/identity/endpoint change resets failure/loading state correctly; late events from a previous source cannot hide the current default or overwrite a newer image. A valid new source can recover after failure.
- Contacts preserve initials and ? for blank names; agent/upload defaults retain their existing meaning. Ordinary and notched avatars, badges and representative sizes remain legible in light and dark themes and on live theme switch. Preserve click targets, clipping and loaded photos.
- Add focused lifecycle/regression coverage including recycled rows, direct URL vs downloaded image, valid vs corrupt cache, failed preview then replacement, late events and no-error unusable image evidence supported by the runtime. Inspect the Telegram path with available fixtures; report any real Telegram/native reproduction not possible.
- When implemented, run configured Go gates, Console nsh check and scripts/test.sh; visually inspect representative contact/agent/upload cases on desktop and phone-sized layouts in both themes. Record actual native/browser checks separately.

### Intake evidence and verification limits
Read current remote factory_board `93d01242d4087e60d0d6a8796b6d379ef7c70432`, configuration and all numbered-item filenames across board states; checked related FT201/FT215/FT165 and current master `f170616ebf73c0766a1fd04d0a515dc3d273c700` source entry points above. No equivalent new/review/ready item exists at intake. Recheck the base and related shared components before implementation. Source inspection only: no product code changed, no builds/tests or browser/native checks performed in this intake.

## factory · plan · 2026-11-30 17:35

Behaviour: Preserve existing context-specific defaults until image usability is established. Missing, failed, corrupt or zero-dimension results retain defaults. Guard asynchronous size/decode/draw results by source generation; new valid sources recover. Preserve valid cached downloads and endpoint isolation. Make kind badges theme-aware without recoloring valid photos.
Scope: ContactAvatar/CutoutAvatar, AgentSwitcher AgentAvatar, ImageUploadField inline/dialog ImageFace and equivalent avatar call sites; focused tests. Exclude content images/provider logos and unrelated Solo work.
Decisions: Use nsh-supported sizing/decode evidence rather than URL/HTTP success or pollers. Preserve initials/? and contextual empty disc/defaultImage/defaultMarkup/cube; white transparency backing only for usable photos. Historical intake-only wording does not limit this authorized build.
Checking: Cover loading/error/zero-size/corrupt cache/replacement/late events/recycling/endpoint isolation/direct source, ordinary/notched avatars and defaults. Run configured Go checks, nsh check and scripts/test.sh. Attempt representative desktop/mobile light/dark visual checks; distinguish browser/native from headless tests and report real Telegram reproduction limits.

## factory · 2026-11-30 17:35

Built commit a952efbcea46540d57d92ca893f0882774201a96; pushed item branch and moved new/ → review/.

Implemented decoded, nonzero-size and (where supported in browsers) painted-image evidence before hiding defaults, generation guards, context-specific fallback reuse across contact/agent/upload/contributor/app-icon avatars, native data-URL downloads for canvas compatibility, per-entry broken-cache invalidation and theme-aware kind badges. Successful photo backing is preserved. No installs or manifest changes.

Validation: configured gofmt/vet/Go tests pass, independently rerun by manager. Coder reports nsh check passing and scripts/test.sh: 205 files, 0 failed, 427 seconds, including Chrome tests; chat-attachments passed the script's isolated retry. Checked source commit scope and forbidden paths: unchanged.

Visual inspection: coder used actual component fixtures in Chrome at desktop/phone widths in light/dark themes and GTK at desktop size; reproduced base white discs on GTK. Not a real Telegram/server reproduction or complete Contacts-page inspection. GPUI/macOS/Windows/iOS/Android/Safari/Firefox not run. Native transparent-only images still count as usable; partially painted truncated images remain photos; canvas backing can appear briefly while loading.

Execution deviations: coder touched an unrelated existing ancestor lock's timestamp by mistake (content unchanged, prior timestamp unavailable), wrote a project memory note outside the run, and ran early checks with normal HOME/TMPDIR before isolation was corrected. These are not required changes and must not be repeated. One early fixture fetched a public GitHub picture; committed fixtures make no network requests. No user/project data was sent. No new top-level temporary paths were detected by manager's before/after inventory. Review should inspect lifecycle/platform behavior and native rendering limits.

## factory · review · 2026-11-30 17:54
head: a952efbcea46540d57d92ca893f0882774201a96
verdict: pass
notes:
- Claude Code reviewed all 20 changed files against origin/master f170616ebf73c0766a1fd04d0a515dc3d273c700, the request/plan, callers and nsh platform implementations. No qualifying P0/P1/P2/P3 findings. No merge conflict with current base. Read-only review: branch head and working tree unchanged.
- Configured gofmt/vet/Go tests passed (172 packages), and nsh check passed. Initial Console runner exited 1 because Chrome could not start with the absolute TMPDIR socket path; all seven Chrome files passed individually with relative TMPDIR. Manager then reran the complete required scripts/test.sh using a relative TMPDIR inside this run: 205 files, 0 failed, 411 seconds, including all Chrome files. No unresolved failing tests.
- Reviewer compared base/head Chrome fixture pixels in midnight/aojashin themes at desktop and phone widths: defaults and theme-aware badges restored, valid photos/notches/dimmed states preserved. Native behavior checked through source, not a repeated native runtime check.
- Residual limits: no real Telegram/server or full Contacts-page reproduction; no reviewer GPUI/GTK/macOS/Windows/iOS/Android/Safari/Firefox execution. Native transparent-only images remain usable, partial decodes remain photos, and existing canvas backing can briefly flash while loading. Native base64 cache memory was not measured (up to 200 entries; server image limit 5 MiB).
- No installs. Harness-managed logs were reported outside the run; newly observed top-level temporary paths were inventoried, not deleted. No project memory writes. Temporary run files removed at completion. Moved review/ → ready/; nothing merged or deployed.

## factory · 2026-12-01 00:03
Shipped on the owner's word ("ship the ready/ items").
- Merge commit 4ca662d5 on master; tag v0.3.155, pushed with master (head 1a2bffe5).
- Merged cleanly; its own tests passed after the merge (4 Console files).
- On the merged master with all six items (FT217, FT218, FT219, FT220, FT221, FT223): gofmt, go vet ./... and go test ./... passed (172 packages); nsh check passed; the Console's scripts/test.sh passed, Chrome included (214 files, 0 failed, 500s).
- Linked issues and PRs: none, so nothing to close. Branch kept (clean is not in ship). No installs.
- The review left no notes.
- Moved ready/ → done/.

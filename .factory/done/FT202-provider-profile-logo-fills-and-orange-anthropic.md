---
branch: factory/FT202-provider-profile-logo-fills-and-orange-anthropic
round: 1
---
# Model/provider and LLM-profile logos: filled backgrounds and orange Anthropic identity

## factory · 2026-11-29 02:41
Recorded from the owner's corrected Morph UI/UX request. Target: quailyquaily/mistermorph only. Owner requirements (4) and (5) are grouped because they affect the same logo assets and rendering surfaces. Queue only; no implementation or shipping in this intake.

### Requirements
- In dark appearance, model/provider icons and LLM-profile icons need appropriate filled backgrounds so their marks remain recognizable. Choose foreground/background combinations that retain the logo rather than letting dark marks disappear into the page.
- ALL LLM-profile logos must be wrapped in filled circles, not just the selected composer icon, Anthropic, or a subset of profiles. Apply to every profile-logo surface, including composer trigger, profile picker/list rows and profile management/detail surfaces that render logos. This all-profile filled-circle requirement applies in both light and dark appearances; use theme-appropriate fills.
- Inspect model/provider pickers, model lists and setup/settings provider surfaces for shared rendering. Give model/provider marks appropriate filled backgrounds in dark appearance; the universal circle-shape requirement is specifically for LLM-profile logos, not an instruction to redesign every provider control.
- Anthropic currently has two logo versions across provider and LLM-profile surfaces according to the owner. Keep ONLY the orange version consistently across those surfaces in both themes, including selected and unselected states and compatible-provider aliases. Do not swap to a monochrome/non-orange variant for dark appearance.
- Reuse the existing intended orange asset after checking it. Consolidate conflicting mappings/active asset references where needed; do not infer the intended graphic solely from a filename or recolor unrelated logos. No non-orange Anthropic variant should remain active on the relevant UI surfaces.
- Preserve logo proportions, adequate internal padding, legibility at actual sizes, accessible labels, profile selection, existing responsive name visibility and fallback behavior for unknown/missing logos. A fallback shown as a profile glyph must retain the filled-circle treatment as well.

### Related requirements and supersession
- FT89 remains authoritative for selected-profile layout: mobile icon only, desktop icon plus name, names still visible in the menu. This item adds filled-circle logo treatment without reversing those rules.
- FT136/FT137 picker sizing, overflow clipping and selection/action semantics remain valid; filled circles must not recreate intrinsic-image overflow or false selection.
- Source evidence on origin/master: lib/core/inference-provider-logos.js maps anthropic/anthropic_compatible to assets/model-vendors/claude.svg; lib/core/model-vendor.js imports assets/model-vendors/anthropic.png. These are distinct mapping paths to inspect and unify visually; their colors were not rendered or verified in this intake.
- This item explicitly supersedes inconsistent Anthropic asset selection and transparent/unstyled LLM-profile logo presentation wherever they conflict with the orange-only and universal filled-circle requirements. No existing numbered Morph item found specifically requires those conflicting variants; historical done/ items remain untouched.

### Acceptance and regression coverage
- Inventory relevant provider/model/profile logo call sites and asset mappings before implementation. Verify every LLM-profile logo is visibly inside a filled circle, in lists, pickers and selected controls, in both themes, including unknown-provider fallback.
- Compare actual-size dark-theme model/provider marks against their backgrounds; marks remain recognizable with no clipping, distortion or washed-out light-theme regression.
- Verify orange-only Anthropic rendering across provider/model/profile surfaces and aliases in both themes. Add regression coverage for canonical mappings and shared logo rendering; an asset-name assertion alone is not a visual check.
- Exercise multiple providers, profile switching, mobile/desktop responsive states, real overflow lists, keyboard focus and selected states. Run repository-required checks when implemented and explicitly list visual/native checks not performed.
- No implementation, test, browser/device rendering or asset-color verification was performed in this intake.

## factory · plan · 2026-11-29 05:34
Behaviour: Inventory profile/provider/model glyphs and inspect artwork. Give every LLM-profile glyph a padded filled circle in both themes, including unknown fallbacks; give provider/model marks legible dark-theme fills. Use the existing orange Anthropic artwork consistently, including aliases. Preserve labels, proportions, responsive names, selection, keyboard behaviour and overflow containment.
Scope: Shared logo primitive, mappings, affected consumers and regression tests; no provider API, routing or profile semantics changes. Preserve FT89 and FT136/137 behaviour.
Decisions: Reuse a small shared primitive; provider controls may remain square. Use light theme-aware fills for dark brand marks instead of recolouring. Remove conflicting active mappings without deleting dormant assets.
Checking: Test mappings and rendered fills/shapes across providers, aliases, fallback and themes. Run Go formatting/vet/tests, nsh check and the required parallel Console runner. Attempt real browser actual-size checks; report unperformed native/visual checks.

## factory · 2026-11-29 05:34
Built commit c25cf119 on base 324b6c5a; pushed the item branch. New shared LogoMark and theme tokens cover composer/menu, Settings profile rows, TODO profile list, provider picker and model ledger. All profile marks and fallbacks use filled circles; provider tiles remain square. Inspected SVG artwork: Claude is #D97757 orange; the old PNG is near-black on cream. Active Anthropic model/provider mappings and compatible aliases now use the orange SVG.
Decisions: Keep the unused PNG, use light fills in dark themes without recolouring logos, and reduce composer left padding to accommodate the circle. No installs or manifest changes.
Tests: Go formatting, go vet ./... and go test ./... pass, independently rerun by manager. nsh check and artwork regression tests independently pass. Required Console parallel runner: 183 files, 0 failed, including Chrome paste; chat-attachments passed its automatic retry. Earlier suite failed Chrome paste with a long temporary path; corrected full run passed.
Visual checks: Real Chrome web build measured in all four themes at desktop and phone-emulated widths; a selection of screenshots inspected. Native desktop/mobile, Firefox/Safari, Setup page visually, full keyboard behaviour and some provider artwork surfaces were not checked. Existing Cloudflare wordmark slivers at small sizes remain unchanged.
Execution deviations: Coder initially created two scratch directories in the real home, then moved/removed them; initial probes/tests used real HOME before final required suites used throwaway HOME. It also reported an agent-memory note outside the allowed run directory; this was not item work and was not committed. Newly observed temporary paths not named after the item were recorded as written outside dir for owner inspection; no /tmp entries were deleted. These process violations must not be repeated.

## factory · review · 2026-11-29 05:58
head: c25cf119eb3bbe676d9a081871745e33991f2a75
verdict: pass
notes:
- Claude Code reviewed all 19 changed files and relevant call sites against the request and plan, using the review-code standard. No qualifying findings. The branch merges cleanly with master 324b6c5a. Worktree remained clean and HEAD unchanged; no installs.
- Required validation passed: Go formatting, go vet ./..., go test ./... (172 packages), nsh check, and the required parallel Console runner (183 files, 0 failed). Mobile-popup hit a parallel Android timeout, passed its automatic isolated retry, and passed on both base and head in an additional comparison. Initial command-launch failures were corrected before full successful runs.
- Extra core JavaScript tests include an existing task-thread failure reproduced on base; scratch copies also reproduce an avatar-asset failure on base and head. These are not introduced findings. Mutation checks confirmed new artwork/fill tests reject the corresponding regressions and test.sh propagates the new artwork check's failure.
- All active Anthropic aliases map to the orange SVG; no runtime reference to the old PNG. Provider controls retain permitted squares; profile marks use circles. Circle shape is confirmed in source but not directly asserted by new tests; PNG contrast was checked visually rather than by the contrast assertion.
- Visual validation in this review was an HTML reproduction of all 18 logos at representative sizes in four themes, not the running application. Real app browser rendering, native platforms, Firefox/Safari, Setup visuals, device keyboard focus and real overflow-list visuals were not checked by this review.
- Runtime-reported non-item temporary paths were recorded as written outside dir for owner inspection; no /tmp entries were deleted. Coder reported harness-owned cache/state writes outside the run directory, not item edits. No code was changed or pushed by this review. Moved review/ → ready/; not merged or shipped.

## factory · 2026-11-29 07:14
Shipped ready/ → done/. Merge commit: 6f31273db8ae06e0bed2fab000ea5c2a9fabf383. Tag: v0.3.148. Atomically pushed master and tag.
Checks: each merge passed nsh check and affected Console tests; final merged base passed Go formatting, go vet ./... and go test ./..., plus the full Console runner (186 files, zero failures, including Chrome). Initial Go launch used a relative TMPDIR incompatible with cgo; rerun with an absolute run-local TMPDIR passed. No code fixes or coder calls were needed in this scheduled ship.
Linked issues/PRs: none. Branch retained (ship configuration does not include clean). Installs: none. Manual/native UI and real-model steering checks were not performed by ship; prior review limitations and advisory notes remain.

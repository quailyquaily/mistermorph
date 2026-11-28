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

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

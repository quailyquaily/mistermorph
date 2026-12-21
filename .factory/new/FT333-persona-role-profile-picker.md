---
branch: factory/FT333-persona-role-profile-picker
---
# Reuse the Jobs profile picker for Persona roles

## lyric · 2026-12-22 08:29

In Console Settings → Persona → Roles, replace the separate model-profile dropdown with the existing Jobs profile picker experience. The selection logic should match Jobs, including coding agent choices as well as model profiles. Reuse the existing picker and shared selection logic where practical rather than implementing another picker; extract shared code if needed without coupling Persona to Jobs page state.

### Expected behavior
- Match the Jobs picker’s available choices, grouping, labels, icons, interaction, accessibility and responsive behavior, including coding agents. Keep Jobs and other existing picker consumers working as before.
- Preserve the role's existing default/inherit behavior when no explicit choice is selected. Ensure an explicit model profile or coding agent choice can be saved, reloaded, edited and cleared, and is honored for the relevant role-driven execution paths. Investigate and update storage, validation and runtime behavior where needed; don't silently discard coding agent selections. Respect explicit per-invocation overrides and existing behavior for roles without a choice.
- Follow existing localization and settings draft/save behavior. Handle unavailable or removed selections consistently with Jobs and without losing unrelated role settings.
- Add focused tests for picker parity, model and coding-agent selection, persistence/reload/clear, inheritance and runtime application/overrides, plus regression tests for Jobs. Run the applicable Console and backend checks.

# Theme picker: responsive grid and a quieter Settings row

## factory · 2026-11-29 02:41
Recorded from the owner's corrected Morph UI/UX request. Target: quailyquaily/mistermorph only. Queue requirements in new/; no implementation or shipping in this intake.

### Requirements
- The theme picker dialog displays two theme choices per row on mobile and three per row on desktop. Use Morph's existing responsive policy, not a new arbitrary breakpoint. Keep the last partial row natural and all choices reachable without horizontal overflow.
- Make the Settings theme row quieter: do not display light/dark text or a separate Change Theme button. Clicking/tapping the whole theme row opens the picker.
- Preserve a clear Theme label, existing selection feedback inside the picker, current theme selection/persistence behavior, dialog dismissal, focus return and keyboard/accessibility support. Expose the row as one accessible activation target; do not create nested competing controls.
- Preserve supported theme choices. This is not a request to remove light/dark themes, change automatic appearance behavior, introduce a theme system or redesign unrelated Settings rows.

### Related requirements and precedence
- FT163's Settings cleanup is related but does not specify this theme row; retain its unrelated Settings/configuration and metrics behavior.
- No existing numbered Morph item found in the latest board explicitly specifies this theme-picker grid or row. These requirements take precedence over any existing theme-row light/dark label, separate Change Theme action, or conflicting grid layout. Do not rewrite historical done/ items.
- Determine the actual picker/row integration in the current implementation before building; the owner's report defines the desired behavior, not a verified reproduction in this intake.

### Acceptance and regression coverage
- At representative narrow mobile widths there are exactly two columns; at desktop widths exactly three. Test resizing across the existing breakpoint, long theme names, many choices and a final partial row; no clipped cards or horizontal overflow.
- Settings has no light/dark text or separate Change Theme button in the theme row. Activate its label, empty area and trailing area to open the same picker exactly once; Enter/Space and accessible naming work.
- Select a theme, close/reopen the picker and reload: existing persistence and selected-state behavior remain correct. Check dialog focus/dismissal and both light/dark appearances on mobile and desktop.
- Add focused Console tests and run repository-required checks when implemented. No code, test, browser or device validation in this intake.

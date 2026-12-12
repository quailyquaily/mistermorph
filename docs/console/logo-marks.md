# Provider, model and LLM profile marks

`components/shared/LogoMark.tsx` draws every provider's, model's and LLM profile's mark in the
Console, on a filled plate with a hairline.

1. **An LLM profile's mark is in a filled circle**, in every theme, selected or not, and so is its
   fallback. The composer's picker and its list, the profiles in Settings and the TODO editor's
   profile list do. The mark is its model's vendor's (`modelVendorMeta`, by the model's name),
   the same wherever the profile shows and whatever its provider; a model of no known vendor shows
   a chip, never initials. A provider's mark (the provider picker) is on a square, with initials
   for a provider without one; a model's in the Stats ledger on a circle.
2. **The plate is light in every theme.** Marks keep their own colours and several are near black,
   so dark themes fill the plate light (`logo`) rather than recolour a mark. The fallback's ink is
   `logo-foreground`. The hairline keeps the plate's edge on a selected row of a light theme.
3. **The mark is inset** so that a square one's corners stay inside a circle (`logoMarkSize`), and
   keeps its proportions (`objectFit: contain`).
4. **Anthropic has one mark**, the orange `assets/model-vendors/claude.svg`, for the provider, its
   compatible ones and its models. `anthropic.png` (near black on cream) is not shown.

`tests/logo-marks.test.tsx` checks this.

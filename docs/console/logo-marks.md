# Provider, model and LLM profile marks

`components/shared/LogoMark.tsx` draws every provider's, model's and LLM profile's mark in the
Console, on a filled plate with a hairline.

1. **An LLM profile's mark sits in a filled circle** across every theme (selected or not), as does
   its fallback—used in the composer's profile picker, Settings → Models profiles, and the TODO
   editor's profile list. The mark comes from the model's vendor (`modelVendorMeta`, matched by
   model name), staying consistent across surfaces regardless of inference provider; an unrecognized
   model vendor shows a generic chip rather than initials. By contrast, a provider's mark (in the
   provider picker) sits on a rounded square with initials as fallback, while a model's mark in the
   Usage/Stats ledger sits on a circle.
2. **The plate is light in every theme.** Marks keep their own colours and several are near black,
   so dark themes fill the plate light (`logo`) rather than recolour a mark. The fallback's ink is
   `logo-foreground`. The hairline keeps the plate's edge on a selected row of a light theme.
3. **The mark is inset** so that a square one's corners stay inside a circle (`logoMarkSize`), and
   keeps its proportions (`objectFit: contain`).
4. **Anthropic has one mark**, the orange `assets/model-vendors/claude.svg`, for the provider, its
   compatible ones and its models. `anthropic.png` (near black on cream) is not shown.

`tests/logo-marks.test.tsx` checks this.

## Plugin logos

A plugin's logo (`components/plugins/PluginLogo.tsx`) is round in a Canvas tab and a rounded square
everywhere else. In a Canvas tab it fills the tab's circle: a 34pt disc inside the 38pt circle's
2pt ring, on the same light `logo` plate, which a transparent logo shows through. A plugin without
a logo, and any logo until its image decodes, shows that disc with a 16pt puzzle piece in
`logo-foreground`. The ring tells the tab's state: none at rest, a line under the pointer and
pressed, blue while selected, the foreground's colour while the keyboard is on the tab.

`tests/canvas-tab-logo.test.tsx` and `tests/plugin-canvas.test.tsx` check this.

---
branch: factory/FT331-mobile-code-block-copy-button
---
# Always show the code block copy button on mobile

## lyric · 2026-12-22
In the Console chat view, code block copy buttons currently depend on hover and are hard to discover or unavailable on mobile. Make the copy button **always visible in mobile layouts and on mobile/touch devices**, without requiring hover or keyboard focus. Preserve the existing desktop hover/focus behavior where appropriate.

Keep the button usable and accessible, with the existing copy behavior and feedback intact. Make sure it does not obscure code or prevent scrolling, including narrow layouts. Cover mobile viewport and touch/no-hover conditions with relevant tests, and run the applicable Console checks.

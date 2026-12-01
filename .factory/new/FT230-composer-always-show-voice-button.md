---
---

# Solo composer: always show voice input button beside send button, don't switch

## lyric · 2026-12-01 17:32
Currently the composer switches the voice button to a send button after the user starts typing. This breaks the flow when the user types something and then wants to use voice input — the button is gone.

Required behaviour:
- Always show a plain voice input icon button **beside** the send button. Do not morph/swap the voice button into the send button.
- Component order (left to right): **Plus button, space, profile, voice button, send button**.
- When the composer is empty, the send button may be hidden or disabled, but the voice button stays visible.
- When the user is typing, both buttons are visible: voice + send.

## Acceptance
- [ ] Voice button never disappears or transforms into send button.
- [ ] Voice and send coexist with correct ordering.
- [ ] Voice input still works correctly alongside text input.
- [ ] Empty state: send hidden/disabled, voice visible.

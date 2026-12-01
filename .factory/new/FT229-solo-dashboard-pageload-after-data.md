---
---

# Solo dashboard: navigate first, load data after — show skeleton while loading

## lyric · 2026-12-01 17:26
When clicking "See all" at the Solo dashboard, the page waits for data before navigating. This makes the entry feel slow — the user sees nothing change until the network request completes.

Fix: navigate to the destination page immediately, then load data there. Show skeleton/animation placeholders while data loads, so the user sees an instant response and knows work is in progress.

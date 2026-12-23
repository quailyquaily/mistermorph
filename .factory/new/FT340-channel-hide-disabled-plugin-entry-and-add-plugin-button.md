# Channel page: hide disabled plugin entries and remove the add-plugin button

## lyric · 2026-12-23 22:35

morph 的 ui 修正：
关掉了 channel 的 plugin 以后，channel 里不应该依然出现它入口。
并且 channel 页面不应该有一个 add plugin 按钮

Two Console UI fixes on the channel page:

1. When a channel's plugin is turned off / disabled, that plugin's entry point must not appear inside the channel at all — no link, button, or other affordance for it. Absent, not rendered-disabled. When the plugin is enabled, its entry point behaves exactly as today.

2. The channel page must not show an "add plugin" button. Remove that affordance from the channel page entirely.

Reuse the existing source of truth for whether a channel plugin is enabled/disabled to drive the entry's visibility; do not invent a second check that can disagree with it. Do not change plugin enable/disable semantics, the plugin itself, or add-plugin behaviour on any other page — this item only changes what the channel page renders.

Check by hand: plugin disabled (no entry in the channel), plugin enabled (entry present and works), and the channel page in both states (no add-plugin button); add-plugin elsewhere unaffected.

# Solo mode: do not show the new thread button

## lyric · 2026-12-23 19:10

Solo 模式不需要提供 new thread 按钮。

In the Console UI, when the current conversation is Solo, do not render/offer the "new thread" button (wherever it currently appears for creating a new work thread / topic from Solo). It must simply be absent in Solo, not disabled or hidden-but-present in the layout.

Everything else stays as-is: new thread creation from ordinary (non-Solo) topics keeps working unchanged, and no other Solo controls change.

Check by hand in Solo (button gone, layout not broken) and in an ordinary topic (button still works).

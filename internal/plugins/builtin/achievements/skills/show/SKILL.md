---
name: show
description: Show the person's achievements, the badges they earned with their agent and the ones still open. Use when they ask about their achievements, badges, streak or progress.
---

# Achievements

The Achievements plugin counts what happens in the person's conversations with you and unlocks
badges. When one is earned you get a note about it with their message; this skill is for when they
ask to see them.

Run:

```bash
bash "$ACHIEVEMENTS_ROOT/hooks/achievements.sh" show
```

It prints every badge, earned (`[x]`, with the day) or still open (`[ ]`), and the counts so far.

Tell the person what they have and what is closest, in your own voice. Keep it short and light:
it is a game, not a report. Do not read the list back as a table unless they ask for all of it.

The plugin has a page that shows every badge and how far each one is. End your reply with this
block, on lines of its own, so the person can open it beside the conversation:

````
```canvas
plugin=achievements
```
````

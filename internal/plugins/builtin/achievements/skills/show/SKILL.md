---
name: show
description: Show the person's achievements, the badges they earned with their agent. Use when they ask about their achievements, badges, streak or progress.
---

# Achievements

The Achievements plugin counts what happens in the person's conversations with you and unlocks
badges. When one is earned you get a note about it with their message; this skill is for when they
ask to see them.

Run:

```bash
bash "$ACHIEVEMENTS_ROOT/hooks/achievements.sh" show
```

It prints the badges that were earned (`[x]`, with the day), how many are not earned yet, and the
counts so far.

A badge that is not earned yet is a secret: the script does not say what it is or how it is
earned, and neither do you. Do not guess at one, and do not read the script or the plugin's files
to find out. If the person asks what is left, say how many there are and that each shows itself
when it is earned.

Tell the person what they have, in your own voice. Keep it short and light: it is a game, not a
report. Do not read the list back as a table unless they ask for all of it.

The plugin has a page that shows the badges as a wall of medals. End your reply with this
block, on lines of its own, so the person can open it beside the conversation:

````
```canvas
plugin=achievements
```
````

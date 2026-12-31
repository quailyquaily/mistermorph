---
title: Write a skill
description: Package reusable instructions in SKILL.md and test them on a single task.
---

# Write a skill

A skill teaches the agent how to approach a task. Use a [plugin tool](./plugins/start) when the agent also needs a new operation it can execute.

## Create a skill folder

Save this file as `my-skills/release-note/SKILL.md`. Give the skill a short name and describe when to use it. The agent sees this metadata before reading the instructions.

```markdown
---
name: release-note
description: Turn a list of changes into a short release note for end users.
---

Group the supplied changes into Added, Changed and Fixed.
Omit empty groups. Use one sentence per change.
Preserve issue numbers. Ask for details if the user impact is unclear.
```

## Test discovery and behavior

```bash
morph skills list --skills-dir ./my-skills
morph run --skills-dir ./my-skills --skill release-note 'Fixed #42, exports now preserve line breaks.'
```

Check that the list includes `release-note` and the output keeps `#42` under Fixed. You can also mention `$release-note` in a task once the skill is discoverable.

## Share the skill

Distribute the folder with any references the instructions use. For a single-file skill, publish the raw `SKILL.md` over HTTPS and share its URL for `morph skills install`. Document any required tools. Installing instructions grants no extra execution permissions.

[Loading controls](/guide/skills) · [Skill discovery and installation](https://github.com/quailyquaily/mistermorph/blob/master/docs/skills.md)

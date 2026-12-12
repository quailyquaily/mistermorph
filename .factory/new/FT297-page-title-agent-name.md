# Page title shows the agent name

## lyric · 2026-12-13 08:14
Browser favicon is already the agent's avatar. Take it one step further:
the browser tab / page title should show the agent's name.

## scope
- Web console: `document.title` should be the agent name (e.g. "<Agent name>"),
  not the generic product title.
- Find where the favicon/avatar is already wired to the agent and reuse the
  same source for the title.
- If multiple agents / topics are switchable, the title should follow the
  currently focused agent.

## acceptance
- [ ] Browser tab title equals the current agent's name.
- [ ] Changing/focusing a different agent updates the title accordingly.
- [ ] No regression on the existing favicon behavior.

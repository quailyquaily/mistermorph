# Credits: add xiaolai as a co-contributor for role sets

## lyric · 2026-12-07 19:35
Add xiaolai (https://github.com/xiaolai) to the co-contributor wall. The accepted request is
**FT265 "Role sets: helpers that take a role in place of a name"** (`factory/FT265-role-sets`,
shipped in `v0.3.173`).

Write it into `assets/credits/data.json` under `co_contributors`, following
`docs/console/credits-co-contributors.md` (the decoder rejects unknown fields, `consent` must be
`true`, `link` must be `https`). Entry:

- `id`: `xiaolai`
- `name`: `xiaolai`
- `link`: `https://github.com/xiaolai`
- `consent`: `true` — the owner confirms the person and named them; this is the maintainer's word,
  so no draft or private note about anyone else goes in the file.
- `requests`:
  - `id`: `role-sets`
  - `summary`: `Give the agent's helpers — its avatars, its subagents and its coders — role sets: named roles with a use_when line, a prompt and an optional model profile, chosen where a name set is chosen today.`
  - `scope`: `Console`
  - `accepted_at`: `2026-12-06`
  - `attribution`: `{ "status": "maintainer_verified" }` — there is no public issue, pull request or
    discussion for this one; the request came in private and the owner confirmed it.
  - `first_implementation`: `{ "status": "verified", "sha": "590b42c011b11859be944c183615231ba3705a1b" }`
  - `merge_sha`: `b954147c3218e3d432b510c6915370121c9f7673`

Evidence (verify every SHA is on the mainline before writing it; never guess one):

- Branch `factory/FT265-role-sets`, head `91d01b5cc8a9ec128c8e2a3c1ee30faf73bcffe4`; merged into
  `master` as `b954147c3218e3d432b510c6915370121c9f7673`, tag `v0.3.173`.
- `3191977daa695b5fe3a503d0f73e2a732caca753` *feat: role sets, helpers that take a role in place
  of a name* — the runtime part (`internal/rolesets`, `agent/worker_roles.go`, the `role` wiring in
  `spawn` / `coder` / `work_thread`, tests).
- `590b42c011b11859be944c183615231ba3705a1b` *feat(console): Names and roles panel on the Persona
  page* — the Console part; only once it lands is the whole scope of FT265 built (i18n included).
  This is the first commit that fully builds the scope, so it is `first_implementation`. A later
  commit (`91d01b5c`, a label line-height fix) is a fix, not the first implementation. If the
  earliest commit that fully builds the scope turns out to be a different one, use that one and say
  so in the report.

Also:

- Run the credits tests (`internal/credits`, `cmd/mistermorph/credits*`) and the Console wall test
  (`web/console-nsh/tests/settings-credits-wall.test.tsx`); a duplicate `id` is refused.
- Say in the report whether the wall row now shows and how many requests it reads.

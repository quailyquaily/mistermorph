---
branch: factory/FT268-credits-add-xiaolai-co-contributor
round: 1
---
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

## factory · plan · 2026-12-07 19:38
Behaviour: add one co-contributor entry, `xiaolai`, with one request `role-sets`, to
`assets/credits/data.json`, so Credits' "Co-contributors" wall names a second person and
`mistermorph credits` prints their request. The row and the empty cases are already handled.
Scope: only `assets/credits/data.json`; no Go or TSX change, no docs. No path in `never`.
Decisions: use exactly the fields the owner gave — the decoder rejects unknown fields, `consent`
must be `true` and `link` must be `https`. Keep `first_implementation` at `590b42c0` (the first
commit that completes the Console scope of FT265); `91d01b5c` is a later fix. Verify every SHA is
an ancestor of `origin/master` before writing it.
Checking: `test` (gofmt, `go vet`, `go test ./...`), the credits tests (`internal/credits`,
`cmd/mistermorph`), and the Console wall test once.

## factory · 2026-12-07 19:40
Built on `factory/FT268-credits-add-xiaolai-co-contributor` at `bc9a42ea`: `assets/credits/data.json`
gains the `xiaolai` entry (`id`/`name` `xiaolai`, `link` `https://github.com/xiaolai`, `consent`
true) with request `role-sets` (scope `Console`, `accepted_at` `2026-12-06`, attribution
`maintainer_verified`, `first_implementation` `590b42c0…` verified, `merge_sha` `b954147c…`).
Decisions: the four evidence SHAs (`b954147c`, `3191977d`, `590b42c0`, `91d01b5c`) were checked as
ancestors of `origin/master`; `590b42c0` is kept as `first_implementation` because it is the first
commit that fully builds FT265's Console scope (`3191977d` is the runtime only, `91d01b5c` a later
fix). No field beyond the decoder's known set; no note about anyone else.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes; `internal/credits` and
`cmd/mistermorph` credits tests pass; a scratch load of the file with a duplicate `xiaolai` was
refused; the Console wall test `tests/settings-credits-wall.test.tsx` passed 11/11 under a
throwaway HOME. The wall row shows and reads 1 request for `xiaolai` (2 people, 4 requests total).
Not checked: the Console wall renders from the embedded JSON and its test uses its own fixtures, so
the two tiles rest on the loader check and the CLI output, not a rendered page.
Installs: none.

## factory · review · 2026-12-07 19:48
head: bc9a42ea72f67160d8b425e29ebaddb25cc5ce43
verdict: pass
notes:
- [P3] docs/console/credits-co-contributors.md is the decoder's contract; the shipped Console wall test uses its own fixtures, so only the embedded-data load test and the CLI guard `assets/credits/data.json`. A future edit to that file would not be caught by the wall test.

## factory · 2026-12-08 07:10
Merged into `master` at `6080add8`. Tag `v0.3.175`.
Closed: none (no linked issue or PR)
Branch `factory/FT268-credits-add-xiaolai-co-contributor` not deleted (ship has no `clean` action).

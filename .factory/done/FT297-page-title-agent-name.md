---
branch: factory/FT297-page-title-agent-name
round: 1
---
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

## factory · plan · 2026-12-13 09:53

Behaviour
- On the web, the browser tab's title becomes the selected agent's name: the persona's name while
  the summary store holds the selected endpoint's, else the endpoint's own `agent_name` (the
  switcher's title), the same source the tab icon already uses.
- It follows a switch without a reload: focusing another agent updates the title to that agent's
  name (and back). While the persona summary for an agent is still loading, the endpoint's
  `agent_name` stands in (the same fallback the sidebar shows).
- Shellless pages (login, troubleshooting) and standalone pages keep the app's own title: they have
  no agent in view, matching the tab icon's rule there.
- A build with no agent name at all leaves the build's own title (`Mistermorph Console`) in place,
  rather than blanking the tab.

Scope
- In: `web/console-nsh/components/frame/AgentFavicon.tsx` (add the title beside the icon, one
  effect, one source of truth), the test file that covers it (`tests/agent-favicon.test.tsx`), and
  the docs/comments that describe the tab icon so they name the title too.
- Out: the desktop app's window title (`morph.title` there sets the OS window title; that is a
  separate surface the item did not ask about), the phone app (it answers `morph.title` with null),
  and the page-level titles drawn inside the app (Sidebar/page headers), which are unrelated.

Decisions
- One component, `AgentFavicon`, drives both the tab icon and the tab title: both name the selected
  agent and both come from the same summary, so a second component would duplicate the effect and
  could disagree. Its name stays (the icon is still the bigger fact); a comment and its docs note
  the title too.
- The title is the name string as the switcher shows it (`personaName() || agent_name`), no
  suffix and no product word appended: the item says the title should show the agent name.
- Use the existing `setDocumentTitle` (`lib/platform.ts` → `morph.title`), which host.js already
  turns into `document.title` and the desktop host already handles; no new host call.
- Gate it on the same web-only condition the icon uses: `setDocumentTitle` is a no-op off the web,
  and the frame only mounts `AgentFavicon` when not shellless. Do not send a title for an empty
  name (a blank tab title is worse than a generic one).

Checking
- New cases in `tests/agent-favicon.test.tsx`, reading `morph.title` calls from the host like the
  favicon ones: the local agent's name on first frame; the name follows a switch to a remote agent
  and back; shellless (login) sends no title; a desktop/phone runtime sends no title (no icon, no
  title).
- Read the rendered value, not just the source: assert the exact strings the app sends.
- `nsh check`, then `web/console-nsh/scripts/test.sh` for the Console, and the repo `test`
  (gofmt/vet/go test) for the whole tree.

## factory · 2026-12-13 10:10

Built on `factory/FT297-page-title-agent-name` (1 commit, head dd771a45). Branch pushed.

What was built
- The browser tab's title is now the selected agent's name (the persona's name, else the
  endpoint's `agent_name`), sent through the existing `setDocumentTitle` (`morph.title`, which
  host.js already maps to `document.title`). `AgentFavicon.tsx` sends the title beside the icon,
  from the same summary; it follows agent switches without a reload, and an unnamed agent falls
  back to the app's title (`Mistermorph Console`, now `APP_TITLE` in `lib/platform.ts`) rather than
  blanking the tab.
- Shellless (login, troubleshooting) and standalone (overview, setup) pages keep the app's title;
  desktop and phone send none. Comments in `Shell.tsx`, `personaSummary.ts` and `build-web.sh`
  updated.
- 6 new cases in `tests/agent-favicon.test.tsx`, reading `morph.title` calls.

Decisions
- One component (`AgentFavicon`) drives both the tab icon and the title: same source, one effect.
- The title is the name string alone (no product suffix), as the switcher shows it.
- Standalone pages (overview, setup) keep the app's title per the plan, so there the tab has the
  agent's icon but the app's title. To show the name there too, drop the `inStandalone()` check.
- App-title text now lives in both `lib/platform.ts` and `scripts/build-web.sh`, with cross-
  pointing comments.

Installs
- None.

Test result
- `nsh check`: pass.
- `web/console-nsh/scripts/test.sh`: 254 files, 0 failed (359 s). 16 files failed their first pass
  and passed on the script's rerun (nsh's shared bundle cache under parallel runs, not this change).
- `test` (`gofmt -l .` && `go vet ./...` && `go test ./...`): pass (gofmt clean, vet clean, 178
  packages ok). Verified by the manager too, under umask 002; the skillscmd test that fails under
  the machine's umask 0077 passes here.

Not checked
- A real Mister Morph server with a real remote agent.
- Browsers other than Chrome.
- The troubleshooting and setup pages themselves (overview and login were tested).
- Real desktop and phone apps (simulated only).


## factory · review · 2026-12-13 11:49
head: dd771a45eaf90914f0cd9de0c4ba41098e4a8035
verdict: pass
notes:
- [P2] web/console-nsh/components/frame/AgentFavicon.tsx:62: an agent with no `agent_name` (and no persona name)
  leaves the tab on `APP_TITLE`, while the Console shows a name for that agent. The switcher
  (`Sidebar.tsx:251`, `personaName() || selectedEndpointItem()?.title`) and the installed web app's name
  (`cmd/mistermorph/consolecmd/pwa.go:59`, `AgentName` then the endpoint's `name`) both fall back to the
  endpoint's `name`; the new title stops at `agent_name` and ignores `name`, so two such agents share one
  tab title. `AgentFavicon.tsx:69` passes `runtimeEndpointByRef(...)?.agent_name ?? ""`; the endpoint's row
  (`selectedEndpointItem()?.title`) is the value the switcher shows and is already in this component (as
  `selectedEndpointItem()?.image` at line 45). Trigger: a connected endpoint with `name: "Build box"`,
  `agent_name: ""` and an empty persona name -> the switcher reads "Build box", the tab reads
  "Mistermorph Console". `agent_name` empty is reachable:
  `cmd/mistermorph/consolecmd/serve_endpoints_api_test.go:109`
  (`ReturnsEmptyAgentNameWhenHealthDoesNotProvideIt`). Not P0/P1: the tab title is cosmetic and the usual
  path (`agent_name` set) is right, and the plan chose `personaName() || agent_name` on purpose, so the
  owner may keep it. If it changes, the test "an agent with no name leaves the app's own title" needs
  updating (the local agent would then show its endpoint name).
- [P3] web/console-nsh/components/frame/AgentFavicon.tsx:77: the phone half of the new test "the desktop
  app and the phone app get no title: no morph.title" cannot fail: `lib/mobileHost.ts` answers
  `morph.title` itself, so no `morph.title` host call is recorded for the phone and the test passes
  whether or not a title would be sent. Harmless today (that handler does nothing): only the coverage
  claim is overstated, not the behaviour.

Scope: `origin/master...HEAD` on `factory/FT297-page-title-agent-name` (head dd771a45; 6 files:
`Shell.tsx`, `frame/AgentFavicon.tsx`, `frame/personaSummary.ts`, `lib/platform.ts`,
`scripts/build-web.sh`, `tests/agent-favicon.test.tsx`). The branch already merges cleanly with
`origin/master`: no base merge was needed, so no conflict pass.

Checked by the coder (no wrong-agent name under quick A→B→A→B switches with slow persona answers, no
stale or blank title after logout, no favicon regression, no nsh reactivity trap) and by the manager
(the P2 above, by reading `endpointDisplayItem`, `Sidebar.tsx:251`, `AgentSwitcher`'s fallback,
`pwa.go` and the server test). Findings from both are above.

Validation (manager, this run's worktree, umask 002, TMPDIR under the run dir):
- `nsh check`: pass.
- `nsh test --web-host tests/noHost.js tests/agent-favicon.test.tsx`: 12 tests, 12 passed.
- The build's own runs still stand: `web/console-nsh/scripts/test.sh` 254 files, 0 failed; repo
  `test` (gofmt/vet/go test) pass, and no Go file changed here.

Residual risks: the phone test above cannot fail; the troubleshooting and setup pages and a real
server with a real remote agent were not checked; browsers other than Chrome were not checked.

## factory · 2026-12-13 16:02
Shipped. Merged as e2e20be6 "Merge FT297: Page title shows the agent name" into master; tag v0.3.186; pushed atomically. Clean merge. No linked issue or PR; nothing to close. Branch factory/FT297-page-title-agent-name kept.

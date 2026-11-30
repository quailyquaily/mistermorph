---
branch: factory/FT218-solo-status-accordion-and-overview-sections
round: 1
---
# Solo status groups: dashboard accordion and See all list sections

## factory · 2026-11-30 16:59
Recorded by the manager from the owner’s request. This is requirements intake only: add to new/; do not implement, build, review, ship or deploy in this intake. Owner wording and manager-derived acceptance are separated below; no owner signature is impersonated.

### Owner request (translated)
1. Solo mode dashboard threads with different statuses do not need tabs. Use an Accordion-like component; implement one if none exists.
2. The pages opened by See all also do not need tabs for grouping; list sections are sufficient.

### Verified current scope and precedence
- Follow up on FT215: pages/solo/SoloDashboard.tsx uses Tabs for Wait for you / Working / All; pages/solo/SoloOverviewPages.tsx uses Tabs on both threads and job-topic overview pages. Replace these selectors only; FT215's exact tab/default-selected-filter requirements are superseded by this owner request. Preserve its activity, unread, paging and routing behavior.
- No dedicated Accordion was found in shared Console components. components/settings-page/parts.tsx already uses nsh/base Collapsible; pages/chat/TopicSidebar.tsx has local foldable group headings. Inspect those primitives first. Reuse a suitable shared accessible accordion if available at implementation time; otherwise add a small shared component around existing primitives rather than copy page-only toggles or add a new UI library.

### Derived behavior / decisions
- Dashboard: stacked status headings with counts and independently expandable contents, allowing multiple groups open at once. Default all status groups expanded on a fresh mount; retain explicit choices while mounted, and never auto-collapse/open groups on refresh. Keep bounded previews per group, normal scrolling and both See all links reachable, including when empty. The jobs section keeps its real-running preview; do not invent dashboard job statuses.
- Full threads and job-topic See all pages: simultaneously visible, non-tabbed list sections with readable headings/counts. Full-page sections need not collapse. No hidden selected-tab dependency or replacement segmented filter.
- Existing Wait for you / Working / All filters overlap. Do not literally stack three overlapping collections and duplicate every active row under All. Use disjoint presentation groups: threads Wait for you, Working, and remaining threads; jobs Working and remaining job topics. Their union is the existing All collection. Derive the remainder from existing membership/precedence, not a fabricated runtime status. Keep each row's existing detailed status, including queued/failed/canceled/historical information, and label the remainder clearly through existing locale conventions. Preserve ordering within groups (latest update descending, stable ID ties), counts and truthful partial/loading counts.
- Keep existing attention/unread and running/waiting precedence; no backend task-status changes, no new unread system, and no expansion into FT215's advisory approval-projection defect. Live waiting/running/completion/acknowledgement changes move a topic once between groups without duplicates, lost rows or changing the user's expansion choices. Rendering these lists never acknowledges a topic.
- Preserve full endpoint-scoped pagination and load-older behavior for the All union, including older active/waiting topics. Reuse shared resources, no new per-row pollers. Keep loading/error/stale-refresh and empty-group/full-empty states truthful; an error is not zero work.
- Keep both See all destinations, actual thread/job-topic clicks, overview-origin Back and scroll restoration, endpoint isolation, mobile single-sheet dismissal and desktop column sizing. Existing ?show= links/reloads must continue to resolve without tabs; treat the old filter as an initial section anchor/focus hint, not a hidden filter. Navigation back restores the sectioned page, not a removed tab.
- Accordion headers expose expanded state, meaningful names and counts, keyboard activation (Enter/Space), visible focus and normal tab order. Collapsed descendants cannot receive focus; handle collapse of a focused descendant sensibly. Preserve screen-reader headings, phone touch targets and reduced-motion preferences. Localize new labels in English, Chinese and Japanese.

### Derived acceptance / checks when implemented
- Render dashboard with multiple groups open, toggle independently by pointer/keyboard, refresh without resetting choices, empty groups, all empty, jobs without threads, long titles and large text. Verify no status tabs remain in dashboard or either See all page.
- Assert disjoint group membership, unchanged union/sorting/counts, live state migration/unread acknowledgement, queued/failed/canceled history, older-page attention topics and stale/error responses. Verify legacy show links, both See all routes, thread/job clicks, Back/scroll, endpoint switch and mobile dismissal.
- Add shared accordion and rendered page regressions; run configured Go gates, nsh check and scripts/test.sh. Inspect 314px desktop dashboard and 360/390px phone layouts in both themes, keyboard and reduced motion. Report actual visual/native/accessibility checks separately.

### Intake evidence and verification limits
Read current remote factory_board `93d01242d4087e60d0d6a8796b6d379ef7c70432`, configuration and all numbered-item filenames across board states; checked related FT201/FT215/FT165 and current master `f170616ebf73c0766a1fd04d0a515dc3d273c700` source entry points above. No equivalent new/review/ready item exists at intake. Recheck the base and related shared components before implementation. Source inspection only: no product code changed, no builds/tests or browser/native checks performed in this intake.


## factory · plan · 2026-11-30 18:37

Behaviour: Dashboard independently expandable waiting/working/remaining-thread groups, initially all expanded, choices stable across refresh; bounded previews; unchanged running-jobs preview. Overview pages show all disjoint sections simultaneously, no tabs. Preserve union pagination, ordering, detailed status, unread/no acknowledgement, truthful loading/error/stale/empty/partial counts. Old show queries become initial section anchor/focus hints; preserve Back/scroll/routes/endpoint isolation/mobile dismissal.
Scope: small shared accessible accordion reusing Collapsible, presentation/grouping helpers, EN/ZH/JA labels and rendered/grouping regressions. No backend status/approval fixes or FT219 changes.
Decisions: stable group-keyed local expansion state; waiting precedence over working; remainder from All excluding prior membership. Localized Other threads / Other job topics labels. Overview sections noncollapsible. Existing resource/pagination reused, no per-row pollers.
Checking: accordion keyboard/expanded/hidden descendants/focus; disjoint union/sort/migration/historical/error/paging and old links/navigation. Go gate, nsh check and scripts/test.sh. Actual supported browser visual checks for 314px desktop and 360/390 phones in both themes/keyboard/reduced motion; honestly report unchecked visual/native/accessibility cases.

## factory · 2026-11-30 18:37

Built shared nsh/base Accordion wrapper and gallery example; dashboard now shows independent waiting/working/other-thread groups, overview pages show simultaneous disjoint sections. English/Chinese/Japanese labels and grouping/rendered regressions added. Both See all destinations and running-jobs preview retained.

head: 9fcfaed4d43727687ef0fd53265af15062d3ba6c
Commits: c8c2e8c6, 8e7ea560, 9fcfaed4.
Decisions: waiting precedence; remainder excludes waiting/working; group expansion retained throughout Solo visit, reset on leaving or endpoint change. All groups initially expanded; Other may load older pages to fill the existing five-thread budget. Counts use N+ for partial data, omitted while unknown/error. Old working query is an initial scroll hint, not a filter; Back restores scroll.

Verification: configured gofmt/vet/go-test gate passed on final head, independently rerun by manager. nsh check passed. Full Console scripts/test.sh: 204 files, one newly added dashboard test failed due to incorrect test focus assumption; test-only fix committed and six affected files rerun through required runner, zero failures. Full suite not rerun after that test-only change. Existing chat-attachments concurrent flake passes isolated retry and was reproduced on base. Chrome stubbed-API visual inspection: 314px desktop dashboard and 360/390px phone layouts, light/midnight themes, large text, keyboard Enter/Space/Tab, expanded/heading/region attributes, reduced motion, refresh expansion retention and old query/Back.

Not checked: real native apps/devices, screen readers, Firefox/Safari, other themes and gallery visuals. Scripted DOM click without pointer events did not activate heading; screen-reader activation remains unconfirmed. Focused row migrating groups loses focus; review should assess. Initial few coder checks did not isolate HOME/TMPDIR; subsequent checks and manager gate did. Coder reported agent memory/session writes outside permitted run directory; this process deviation is recorded, not authorized for future runs.

Install: temporary npm playwright-core@1.56.1 for Chrome inspection; no manifest changes or permanent unpinned tool installs. External paths: harness /tmp/claude-995 and agent session/memory storage; possible concurrent /tmp entries recorded locally for owner-confirmed clean only. No external paths deleted.


## factory · review · 2026-11-30 18:49
head: 9fcfaed4d43727687ef0fd53265af15062d3ba6c
verdict: pass
notes:
- [P2] web/console-nsh/components/shared/Accordion.tsx:52 (and pages/solo/SoloRows.tsx:106): any sibling row cleanup clears the section-level focus record. Example: focus row a, remove row b on refresh, pointer-collapse the group, press Enter: focus is lost instead of returning to the heading; without removing b Enter reopens it. Track row ownership and clear only that row's focus; add sibling-removal regression.
- [P3] web/console-nsh/pages/solo/SoloRows.tsx:275: completeness relies on a particular first-error string, masking failed topic lookups when activity also fails. Example: waiting a/far with far lookup 502 displays 1+, then activity failure changes it to exact 1 although far is still missing. Derive completeness directly from lookup failures.
- [P3] web/console-nsh/pages/solo/SoloDashboard.tsx:52 (also SoloOverviewPages.tsx:222,238): default demand now scans all history when fewer than the target number of Solo rows exist and repeats on refresh. Example: 1 Solo thread, 1 job and 1000 ordinary topics, 100/page: dashboard requests at open/next 62 seconds rise from base 4/16 to head 13/38; each overview from 2/7 to 12/27, including shared chat polling. Bound automatic page reads or explicitly accept the cost.
- [P3] web/console-nsh/pages/solo/SoloOverviewPages.tsx:165: legacy show anchor stays armed indefinitely behind a lookup error. Example: threads?show=working with 30 waiting threads and one failing topic lookup remains at offset 0 for 20 polls, then jumps to 929 when lookup recovers without user input. Disarm after initial settled/failed attempt, bounded delay, or page interaction.

Reviewed all 23 changed files against origin/master...HEAD; base/merge base f170616ebf73c0766a1fd04d0a515dc3d273c700. No P0/P1; factory policy advances to ready with the P2/P3 notes above, not a defect-free endorsement. No product edits or commits.

Validation by Claude Code: configured gofmt/vet/go-test gate passed (172 packages); nsh check passed; required scripts/test.sh passed, 204 files, zero final failures. dialog-sheet, settings-durations, setup and todo-flow passed runner-managed isolated retries after parallel failures. Extra node lib tests have the same three failures on base and head; not introduced here. Concrete focus/count/paging/late-anchor examples verified using scratch base/head probes. Runtime synthetic click behavior is shared by nsh buttons, not a confirmed new heading defect.

Limits: screen readers, native devices, Firefox/Safari and build-reported visual layouts/themes/reduced-motion checks not independently rerun. Focus loss when a row itself migrates remains residual/preexisting, not a new finding. No unpinned installs. External writes reported: CLI harness and session-result storage outside run directory; no agent memory or notes. No external files deleted. Review temporary files cleaned after recording results; branch unchanged. Moved review/ → ready/.

## factory · 2026-12-01 00:03
Shipped on the owner's word ("ship the ready/ items").
- Merge commit 05f20d96 on master; tag v0.3.155, pushed with master (head 1a2bffe5).
- Merged cleanly; its own tests passed after the merge (6 Console files, lib/core/solo-overview.test.mjs).
- On the merged master with all six items (FT217, FT218, FT219, FT220, FT221, FT223): gofmt, go vet ./... and go test ./... passed (172 packages); nsh check passed; the Console's scripts/test.sh passed, Chrome included (214 files, 0 failed, 500s).
- Linked issues and PRs: none, so nothing to close. Branch kept (clean is not in ship). No installs.
- The review's P2 and three P3 notes stay open (Accordion focus record cleared by a sibling row's cleanup; SoloRows completeness, default demand scan, legacy show anchor).
- Moved ready/ → done/.

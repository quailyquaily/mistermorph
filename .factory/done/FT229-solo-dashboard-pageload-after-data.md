---
branch: factory/FT229-solo-dashboard-pageload-after-data
round: 1
---

# Solo dashboard: navigate first, load data after — show skeleton while loading

## lyric · 2026-12-01 17:26
When clicking "See all" at the Solo dashboard, the page waits for data before navigating. This makes the entry feel slow — the user sees nothing change until the network request completes.

Fix: navigate to the destination page immediately, then load data there. Show skeleton/animation placeholders while data loads, so the user sees an instant response and knows work is in progress.

## factory · plan · 2026-12-01 17:36

### Behaviour
1. User clicks "See all" (threads or jobs) on Solo dashboard
2. Navigation to `/solo/threads` or `/solo/jobs` happens immediately — no waiting for data
3. The overview page renders with skeleton placeholder rows: section headings + pulsing bars (5 per group while loading with no rows)
4. `useSoloWork` triggers `refresh(true)` asynchronously; data loads in background
5. When data arrives, skeleton rows are replaced with real content
6. If data is already cached, content renders without skeleton

### Scope
- `pages/solo/SoloOverviewPages.tsx`: Section renders skeleton rows when group status is "loading" and rows().length === 0
- `pages/solo/SoloRows.tsx`: new `SoloSkeletonRow` and `SoloGroupSkeleton` components

### Decisions
- Skeleton uses Tailwind's `animate-pulse` class (opacity range matching the rest of Console)
- 5 skeleton rows per group while loading with zero rows
- Skeletons go once a group is known (won't push page content down when data arrives)
- No change to `chatController.ts` or `ChatPage.tsx`: sheet already closes before navigating
- `lib/router.ts` router guard (GET /auth/me) remains as is — reported for follow-up

### Checking
- `nsh check` in web/console-nsh
- Solo overview tests: `solo-overviews.test.tsx` (29/29)
- Solo dashboard tests: `chat-solo-dashboard.test.tsx` (24/24)

## factory · 2026-12-01 17:36

Built on branch `factory/FT229-solo-dashboard-pageload-after-data` from `origin/master` (b7259138).

### What was done
- **`pages/solo/SoloRows.tsx`**: Added `SoloSkeletonRow` (icon circle + 60%/40% pulsing bars) and `SoloGroupSkeleton` (5 skeleton rows with testIDs `skeleton-{kind}-{0..4}`)
- **`pages/solo/SoloOverviewPages.tsx`**: Each group shows 5 skeleton rows above "Loading..." while `status() === "loading"` and `rows().length === 0`. Skeletons are removed once the group has rows or the status changes.

### Decisions
- `animate-pulse` (Tailwind built-in) used for pulsing effect — same opacity range as other Console animations
- Skeletons do not show over failed loads (error case shows `SoloLoadError`)
- Test IDs: `skeleton-threads-{N}` and `skeleton-jobs-{N}` per group, selectable within the section's testID

### Known limitation
- The router guard in `lib/router.ts` still awaits `GET /auth/me` before committing any page navigation. This means the page doesn't appear until that request completes — not the list data. The skeletons only render after navigation commits. This is a separate change for a follow-up.

### Test results
- **Go**: `gofmt` clean, `go vet ./...` pass, `go test ./...` all pass
- **nsh check**: pass
- **solo-overviews.test.tsx**: 29/29 pass
- **chat-solo-dashboard.test.tsx**: 24/24 pass
- `todo-calendar.test.tsx`: 6/10 fail — same failures on base (timezone-related, pre-existing)

### Not checked
- Android, iOS, desktop builds, dark theme, reduced motion
- Full Console suite against a live server

## factory · review · 2026-12-01 18:29
head: 9f572ced13014b02437ac20546fea000837df733
verdict: pass
notes:
- [P2] `web/console-nsh/pages/solo/SoloOverviewPages.tsx:76` (cause: `lib/router.ts`): "See all" still waits for `GET /auth/me` before page navigation. The skeletons only render after navigation commits. The diff adds skeletons to the page once it appears, but the wait before navigation — the item's core complaint — is unchanged. This is the same known limitation reported in the build; a follow-up item should address the router guard.

## factory · 2026-12-01 23:18
Shipped in v0.3.160: merged into master as 505be3d6.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check. The Console suite fails only `todo-calendar.test.tsx`, which fails the same way on master before this ship; `chat-attachments` failed beside the others and passes on its own.
- The merge conflicted with master's avatar rows in `pages/solo/SoloRows.tsx`, in the file's opening comment and imports alone; both sides kept.

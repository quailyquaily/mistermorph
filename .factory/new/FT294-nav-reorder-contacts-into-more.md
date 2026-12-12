# Reorder jobs/contacts; move contacts entry into More menu on mobile

## lyric · 2026-12-13 06:24
morph ui fix，合并为一个任务处理：

1. jobs 和 contacts 的位置对调。
2. 移动视图下，contacts 入口放到 more 菜单，不再直接出现在 bottom nav。

## factory · plan · 2026-12-13 08:52
Request: (1) swap the positions of jobs (todo) and contacts in the navigation; (2) on the phone, the
contacts entry moves into the More menu and no longer sits in the bottom nav directly.

Behaviour
- Sidebar (wide windows) and the nav's own order: the rows become Chat, Todo, Contacts, Memories,
  separator, Stats, Settings (Todo and Contacts swapped).
- Phone bottom nav slots become Chat, Todo, More, Agent. Contacts is no longer a slot.
- More sheet on the phone lists Contacts first (following the nav order), then Memories, Stats,
  Settings. Pressing it opens the contacts page as before.
- The contacts page is still a navigation root: on a phone its list still shows the bottom nav; an
  open contact still hides it. Only the slot is gone, not the page or its root status.

Scope
- In: `lib/navOrder.ts` (order of NAV_ITEMS_META), `components/frame/MobileBottomNav.tsx`
  (PRIMARY_PAGE_PATHS), and the tests that assert the order or press the old contacts slot.
- Out: any change to how More/agent popups work, and any page's own content.

Decisions
- Keep contacts a full nav page (NAV_TAB_PATHS unchanged in membership, so isMobileNavRoot still sees
  it): only the phone slot moves to More. The swap in navOrder keeps the sidebar and More in step.
- PRIMARY_PAGE_PATHS simply drops "/contacts": everything not primary and not a separator already
  falls into moreItems.
- Order of the three is enforced in one place (navOrder); MobileBottomNav's PRIMARY list stays in the
  same order so More's first row is Contacts.

Checking
- Order assert in tests/nav-motion.test.tsx (NAV_ITEMS_META) updated to the new order.
- Tests pressing id:mobile-nav-contacts on a phone open More then id:mobile-more-contacts.
- Console test run: web/console-nsh/scripts/test.sh.

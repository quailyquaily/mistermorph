// A bar over a scrolling area, as glass (lib/glass.ts): the list runs on under the bar, blurred
// behind it, instead of stopping at the bar's foot.
//
// The bar stays where it was in its column, and takes the glass fill and a place above its
// siblings (`glassBarClass`, `glassBarStyle`). The scroller that follows it is pulled up under it by
// the bar's height (`underBar`), and its content starts with that much room (`BarRoom`), so at the
// top of the list everything lies where it did and nothing is hidden; scrolled, the rows pass
// behind the bar:
//
//   <View class={`h-[57px] … ${glassBarClass()}`} style={glassBarStyle()}>…</View>
//   <Scroll class="flex-1" style={underBar()}>
//     <BarRoom />
//     …
//   </Scroll>
//
// Only a scroller directly under its bar takes this: a bar over a toolbar or a framed card (Logs,
// the audit's ledger) has nothing to show behind it and stays as it was. A position in the list
// counted from the scroller's top (a `scrollTo` to a heading) lies `barRoom()` further down.
//
// Where the window draws no glass, all of these are nothing: no room, no pull, no fill, and the
// column is laid out exactly as before.
//
// A phone's page bar is not this bar: it is a row of floating islands, whose room is there with or
// without glass (components/frame/phoneBar.tsx: `underPageBar()`, `PageBarRoom`).
import type { ViewRef } from "nsh";
import { View } from "nsh";
import { glassClass, glassEnabled, glassMounted, glassStyle } from "../../lib/glass";
import { CHROME_BAR_HEIGHT } from "./metrics";

/** Where a scroller's content starts on the page, and the room it gives its bar there (0 without glass). */
export type BarRoomFrame = { x: number; y: number; w: number; h: number; room: number };
let roomWatcher: ((frame: BarRoomFrame) => void) | undefined;
/**
 * Tests hear where the content of each scroller under a bar starts (tests/barRoomConsole.tsx), on
 * the real pages: with glass that is the bar's own top, the room as tall as the bar; without, the
 * bar's foot. Set before the pages mount. Nobody listens in the app, and `BarRoom` is as it was.
 */
export function watchBarRooms(listener: ((frame: BarRoomFrame) => void) | undefined) {
  roomWatcher = listener;
}

/** The room a glass bar takes over the scroller under it (0 where no glass is drawn). `height`: a bar that is not the page bar's 57pt. */
export function barRoom(height: number = CHROME_BAR_HEIGHT): number {
  return glassEnabled() ? height : 0;
}

/** The classes of a bar over a scroller: the glass fill, above the scroller pulled under it. */
export function glassBarClass(): string {
  return glassEnabled() ? `relative z-10 ${glassClass("bar")}` : "";
}

/** The style of a bar over a scroller (the blur of what scrolls behind it); spread it into the bar's own. */
export const glassBarStyle = glassStyle;

/** The style of the scroller under a glass bar: pulled up behind it. Spread it into the scroller's own. */
export function underBar(height: number = CHROME_BAR_HEIGHT): { marginTop?: number } {
  const room = barRoom(height);
  return room > 0 ? { marginTop: -room } : {};
}

/**
 * The start of the content of a scroller under a glass bar: as tall as the bar, so the first row
 * starts at the bar's foot. Nothing where no glass is drawn. Its test id tells the room
 * (`bar-room-57`). `gap`: the gap the content puts after it (a `gap-*` column), which is part of
 * the room.
 */
export function BarRoom(props: { height?: number; gap?: number; /** The room itself, glass or not (the phone's floating page bar, components/frame/phoneBar.tsx). */ room?: number } = {}) {
  const room = () => props?.room ?? barRoom(props?.height ?? CHROME_BAR_HEIGHT);
  // Android draws a new bar without its blur until it is painted again (lib/glass.ts).
  glassMounted();
  // A watched room tells its frame; without glass a mark of no height stands at the content's
  // start in its place (out of the flow: it takes no gap and moves nothing).
  const watcher = roomWatcher;
  const watched = () => {
    if (!watcher) return {};
    let node: ViewRef | undefined;
    return {
      ref: (value: ViewRef) => {
        node = value;
      },
      onLayout: () => {
        node
          ?.measure()
          .then((m) => m && watcher({ x: m.pagePosition.x, y: m.pagePosition.y, w: m.bounds.size.width, h: m.bounds.size.height, room: room() }))
          .catch(() => undefined);
      },
    };
  };
  return (
    <If when={room() > 0} else={watcher ? <View accessibilityElementsHidden class="absolute left-0 right-0 top-0 h-0" {...watched()} /> : undefined}>
      <View
        accessibilityElementsHidden
        testID={`bar-room-${Math.round(room())}`}
        style={{ height: Math.max(0, room() - (props?.gap ?? 0)) }}
        {...watched()}
      />
    </If>
  );
}

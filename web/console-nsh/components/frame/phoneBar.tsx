// The phone's page bar (design/floating-page-bar.md): a row of glass islands floating over the
// page, where a wide window has the 57pt bar. A back circle, a middle (an island, or a plain title
// centred on the screen) and the actions pill; the page scrolls on under them, as it does under
// the bottom navigation's capsule.
//
// The row stays in its column, as the 57pt bar does, and is as tall as the room it takes
// (`phoneBarRoom()`: its 8pt top gap and its 44pt islands). The scroller that follows it is pulled
// up under it by that room (`underPageBar()`), and its content starts with as much
// (`PageBarRoom`), so at the top of the list everything lies below the islands, and scrolled, the
// rows pass behind them:
//
//   <PageBar back={<BackButton … />} title="…" />        (components/ui.tsx: this row on a phone)
//   <Scroll class="flex-1" style={underPageBar()}>
//     <PageBarRoom />
//     …
//   </Scroll>
//
// On a wide window the three are the glass bar's own (components/frame/glassBar.tsx): the room
// only where the window draws glass. On a phone the room is there whether or not it does: without
// glass the islands are solid, and float all the same.
//
// The page lies below the status bar (the app's frame keeps it there, lib/systemInsets.ts), so the
// row's top is the top safe area's foot. With an island in the middle the fade over the page's top
// ends at the islands' top: over them the glass would have nothing to blur. With a plain title it
// runs the full width to the row's foot and is gone 24pt below it.
import type { JSX } from "nsh";
import { cleanup, createAnimatedValue, createMotion, effect, LayoutAnimation, signal, token, untracked, View } from "nsh";
import { glassEnabled } from "../../lib/glass";
import { isMobile } from "../../lib/layout";
import { textPoints } from "../../lib/stores/index.js";
import { capsuleClass, capsuleStyle } from "../capsuleLook";
import { FadeText } from "../motion/FadeText";
import { MOTION_EASE, MOTION_EXIT_EASE, MOTION_NORMAL, motionMs } from "../motion/tokens";
import { BarRoom, barRoom } from "./glassBar";

/** An island's height: the back circle's side, the pill's height, the middle island's. */
export const PHONE_BAR_ISLAND = 44;
/** The row's inset from the screen's sides. */
export const PHONE_BAR_SIDE = 12;
/** The row's top below the top safe area. */
export const PHONE_BAR_TOP = 8;
/** The gap between two islands. */
export const PHONE_BAR_GAP = 8;
/** The picture in the middle island: its side, its inset from the island's left end (concentric with it), and the gap before the text. */
export const ISLAND_IMAGE = 36;
export const ISLAND_IMAGE_INSET = 3;
export const ISLAND_IMAGE_GAP = 10;
/** The island's room after its text, and before it where it has no picture. */
export const ISLAND_END = 16;
/** The middle island's two lines at the standard font size: the 15pt title's and the 12pt note's. */
const ISLAND_TITLE_LINE = 18;
const ISLAND_NOTE_LINE = 15;
/** How far below the row's foot the plain form's fade is gone. */
export const PHONE_BAR_PLAIN_FADE = 24;

/** The islands' height at the font size shown: 44pt, more only where the island's two lines need it. */
export const phoneBarIsland = () => Math.max(PHONE_BAR_ISLAND, Math.ceil(textPoints(ISLAND_TITLE_LINE) + textPoints(ISLAND_NOTE_LINE) + 2 * ISLAND_IMAGE_INSET));
/** The room the row takes at the top of its page: its top gap and its islands. */
export const phoneBarRoom = () => PHONE_BAR_TOP + phoneBarIsland();
/** How far down from the row's top its fade reaches: `plain`, 24pt past the row's foot; else (an island in the middle) to the islands' top. */
export const phoneBarFade = (plain: boolean) => (plain ? phoneBarRoom() + PHONE_BAR_PLAIN_FADE : PHONE_BAR_TOP);

/** The room a page's bar takes over the scroller under it: the phone's row, or a wide window's glass bar (0 there without glass). */
export function pageBarRoom(): number {
  return isMobile() ? phoneBarRoom() : barRoom();
}

/** The style of the scroller under a page's bar: pulled up behind it. Spread it into the scroller's own. */
export function underPageBar(): { marginTop?: number } {
  const room = pageBarRoom();
  return room > 0 ? { marginTop: -room } : {};
}

/** The start of the content of a scroller under a page's bar (`BarRoom`, with the phone row's room on a phone). `gap`: the gap the content puts after it. */
export function PageBarRoom(props: { gap?: number } = {}) {
  return <BarRoom gap={props?.gap} room={isMobile() ? phoneBarRoom() : undefined} />;
}

/**
 * An island's look: the bottom navigation's capsule (`card` at GLASS_TINT over GLASS_BLUR where
 * the window draws glass, else solid `card`), the `line-faint` hairline and the capsule's shadow.
 * With `glass` false (a wide window's pill), solid `card` with no glass or shadow.
 */
export const islandClass = (glass = true) => capsuleClass(glass);
export const islandStyle = (glass = true) => capsuleStyle(glass);
/** What an island's test id ends with while it is glass (as the capsule's does). */
export const islandMark = () => (glassEnabled() ? ".glass" : "");

/** An island's ground alone, filling its parent, for a control that is drawn over it (the back circle). */
export function IslandGround(props: { testID?: string } = {}) {
  return (
    <View
      accessibilityElementsHidden
      class={`absolute inset-0 ${islandClass()}`}
      style={{ ...islandStyle(), pointerEvents: "none" }}
      testID={props?.testID ? `${props.testID}${islandMark()}` : undefined}
    />
  );
}

type LayoutEvent = { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } };

/**
 * The middle island: a picture (36pt, concentric with the island's left end), the title (15pt
 * semibold, fading at its end when it is too long) and a second line when it has something to
 * say (12pt, muted). It takes the room between the row's sides. `large`: a 17pt title (Solo's
 * name); `hug`: as wide as its content, at the left; `trailing`: after the title (a menu's caret).
 * Not a button: give it `role="button"` and a name only as a menu's trigger, which takes its presses.
 */
/** How long a newly emerged middle island takes to condense into place over a plain title. */
export const PHONE_BAR_ISLAND_ENTER_MS = 210;
/** How long the outgoing plain title and its paper fade take to dissolve when an island emerges. */
export const PHONE_BAR_PLAIN_EXIT_MS = 135;
/** How long an in-place topic title update (e.g. an LLM-generated title) takes to rise into the island. */
export const PHONE_BAR_TITLE_FLIP_MS = 200;

export function PhoneBarIsland(props: {
  title: string;
  /** Identifies the subject (e.g. topic ID) so in-place title updates animate while topic switches settle at once. */
  identity?: string;
  note?: string;
  image?: JSX.Element;
  trailing?: JSX.Element;
  large?: boolean;
  hug?: boolean;
  /** `false`: a wide window's flat pill (`bg-card` with no glass or shadow, like `ToolbarPill`). */
  glass?: boolean;
  role?: "button";
  accessibilityLabel?: string;
  testID?: string;
}) {
  const titleMotion = createMotion();
  let firstTitle = true;
  let lastTitle = "";
  let lastIdentity: string | undefined;

  effect(() => {
    const nextTitle = props.title;
    const nextIdentity = props.identity;
    untracked(() => {
      if (firstTitle) {
        firstTitle = false;
        lastTitle = nextTitle;
        lastIdentity = nextIdentity;
        return;
      }
      const sameSubject = nextIdentity === lastIdentity;
      const changed = nextTitle !== lastTitle;
      lastTitle = nextTitle;
      lastIdentity = nextIdentity;
      if (!changed || !sameSubject) return;
      const ms = motionMs(PHONE_BAR_TITLE_FLIP_MS);
      if (ms <= 0) return;
      if (props.hug) {
        LayoutAnimation.configureNext({ duration: ms, update: { type: "bezier", bezier: MOTION_EASE } });
      }
      void titleMotion.play({
        duration: ms,
        keyframes: {
          opacity: [{ value: 0, easing: MOTION_EASE }, 1],
          translateY: [{ value: 6, easing: MOTION_EASE }, 0],
        },
      });
    });
  });

  const glass = () => props.glass !== false;
  return (
    <View
      role={props.role}
      accessibilityLabel={props.accessibilityLabel}
      class={`min-w-0 flex-row items-center ${props.hug ? "shrink" : "flex-1"} ${islandClass(glass())} ${props.role ? "hover:bg-hover active:bg-press aria-expanded:bg-hover" : ""}`}
      style={{
        ...islandStyle(glass()),
        minHeight: phoneBarIsland(),
        // The hairline is inside the island's 44pt, so the picture's inset is counted from its edge.
        paddingLeft: (props.image ? ISLAND_IMAGE_INSET : ISLAND_END) - 1,
        paddingRight: ISLAND_END - 1,
        gap: props.image ? ISLAND_IMAGE_GAP : 6,
      }}
      testID={props.testID}
    >
      <If when={props.image}>
        <View
          accessibilityElementsHidden
          class="shrink-0 items-center justify-center overflow-hidden rounded-full"
          style={{ width: ISLAND_IMAGE, height: ISLAND_IMAGE }}
          testID={props.testID ? `${props.testID}-image` : undefined}
        >
          {props.image}
        </View>
      </If>
      <View class={`min-w-0 justify-center ${props.hug ? "shrink" : "flex-1"}`}>
        <View class="overflow-hidden" style={titleMotion.style}>
          <FadeText
            text={props.title}
            role="header"
            noTooltip
            class={
              props.large
                ? "text-(--text-17) font-semibold leading-(--leading-22) text-foreground"
                : "text-(--text-15) font-semibold leading-(--leading-18) text-foreground"
            }
            testID={props.testID ? `${props.testID}-title` : undefined}
          />
        </View>
        <If when={props.note}>
          <FadeText
            text={props.note ?? ""}
            noTooltip
            class="text-xs text-(--text-xs) leading-(--leading-15) text-muted-foreground"
            testID={props.testID ? `${props.testID}-note` : undefined}
          />
        </If>
      </View>
      <If when={props.trailing}>
        <View class="shrink-0" accessibilityElementsHidden>
          {props.trailing}
        </View>
      </If>
    </View>
  );
}

/** A plain island round controls of the page's own that are not a `ToolbarPill` (a switch): 44pt tall, glass. */
export function PhoneBarCapsule(props: { testID?: string; children?: JSX.Element }) {
  return (
    <View
      class={`flex-row items-center px-3 ${islandClass()}`}
      style={{ ...islandStyle(), minHeight: phoneBarIsland() }}
      testID={props.testID}
    >
      {props.children}
    </View>
  );
}

const withAlpha = (color: string, alpha: string) => (/^#[0-9a-f]{6}/i.test(color) ? `${color.slice(0, 7)}${alpha}` : color);

/**
 * The row. `back`: the back circle (a `BackButton`, components/ui.tsx). The middle is `island`
 * (a `PhoneBarIsland`, or a menu whose trigger is one), else `title`, plain and centred on the
 * screen: 17pt semibold, one line, as wide as the row less twice its wider side, so it fades
 * before that side; a side without a button keeps an empty 44pt slot there. `actions`: the pill
 * (`ToolbarPill` with `glass`).
 */
export function PhoneBar(props: {
  back?: JSX.Element;
  title?: string;
  island?: JSX.Element;
  actions?: JSX.Element;
  class?: string;
  testID?: string;
}) {
  const width = signal(0);
  const left = signal(PHONE_BAR_ISLAND);
  const right = signal(PHONE_BAR_ISLAND);
  const plain = () => !props.island;
  // The title's room: the row less twice the wider side (its inset, its buttons and the gap after them).
  const titleRoom = () => Math.max(0, width() - 2 * (PHONE_BAR_SIDE + Math.max(left(), right(), PHONE_BAR_ISLAND) + PHONE_BAR_GAP));
  const paper = () => String(token("paper"));
  const clear = () => withAlpha(paper(), "00");
  // The fade over the page's top, in place of a bar's fill and hairline, in the page's colour.
  // Island form: over the row's top gap only, gone at the islands' top (over them the glass would
  // have nothing to blur). Plain form: the full width down to the row's foot, gone 24pt below it,
  // so the title has the page's own colour behind its line.
  const plainFadeGradient = () =>
    `linear-gradient(to bottom, ${paper()} 0px, ${paper()} ${phoneBarRoom()}px, ${clear()} ${phoneBarFade(true)}px)`;
  const fade = () => (plain() ? plainFadeGradient() : `linear-gradient(to bottom, ${paper()}, ${clear()})`);

  // Smooth Plain -> Island condensation when a new topic sends its first message and gains its island.
  let wasPlain = untracked(plain);
  const plainFadeExiting = signal(false);
  const plainExit = createAnimatedValue(0);
  const islandEnter = createAnimatedValue(1);
  let plainGen = 0;

  effect(() => {
    const isPlain = plain();
    untracked(() => {
      if (wasPlain && !isPlain) {
        wasPlain = false;
        const enterMs = motionMs(PHONE_BAR_ISLAND_ENTER_MS);
        const exitMs = motionMs(PHONE_BAR_PLAIN_EXIT_MS);
        if (enterMs > 0) {
          islandEnter.set(0);
          void islandEnter.timing(1, { duration: enterMs, easing: MOTION_EASE });
        } else {
          islandEnter.set(1);
        }
        if (exitMs > 0) {
          const run = ++plainGen;
          plainFadeExiting.set(true);
          plainExit.set(1);
          void plainExit.timing(0, { duration: exitMs, easing: MOTION_EXIT_EASE }).then(() => {
            if (run === plainGen) plainFadeExiting.set(false);
          });
        } else {
          plainFadeExiting.set(false);
        }
      } else if (!wasPlain && isPlain) {
        wasPlain = true;
        plainGen += 1;
        plainFadeExiting.set(false);
        islandEnter.set(1);
      }
    });
  });

  // Smooth entrance and width accommodation when the right actions pill appears over the row.
  let hadActions = untracked(() => Boolean(props.actions));
  const actionsEnter = createAnimatedValue(1);
  effect(() => {
    const hasActions = Boolean(props.actions);
    untracked(() => {
      if (!hadActions && hasActions) {
        hadActions = true;
        const ms = motionMs(MOTION_NORMAL);
        if (ms > 0) {
          LayoutAnimation.configureNext({ duration: ms, update: { type: "bezier", bezier: MOTION_EASE } });
          actionsEnter.set(0);
          void actionsEnter.timing(1, { duration: ms, easing: MOTION_EASE });
        }
      } else if (hadActions && !hasActions) {
        hadActions = false;
        actionsEnter.set(1);
      }
    });
  });

  cleanup(() => {
    plainGen += 1;
  });

  return (
    <View
      class={`relative z-10 ${props.class ?? ""}`}
      style={{ height: phoneBarRoom(), pointerEvents: "box-none" }}
      onLayout={(event: LayoutEvent) => width.set(event.bounds.size.width)}
      testID={props.testID ?? "phone-bar"}
    >
      {/* Outgoing plain fade dissolving smoothly as an island takes over. */}
      <If when={plainFadeExiting()}>
        <View
          accessibilityElementsHidden
          class="absolute left-0 right-0 top-0"
          style={{ height: phoneBarFade(true), pointerEvents: "none", backgroundImage: plainFadeGradient(), opacity: plainExit }}
        />
      </If>
      {/* The fade (see above). In the plain form it reaches past the row's foot, over the page under it. */}
      <View
        accessibilityElementsHidden
        class="absolute left-0 right-0 top-0"
        style={{ height: phoneBarFade(plain()), pointerEvents: "none", backgroundImage: fade() }}
        testID={`phone-bar-fade.${plain() ? "plain" : "island"}-${Math.round(phoneBarFade(plain()))}`}
      />
      {/* The plain title, centred on the row whatever its sides hold. */}
      <If when={plain() && props.title}>
        <View
          class="absolute left-0 right-0 items-center justify-center"
          style={{ top: PHONE_BAR_TOP, height: phoneBarIsland(), pointerEvents: "none" }}
        >
          <View class="items-center" style={{ width: titleRoom() }}>
            <FadeText
              text={props.title ?? ""}
              role="header"
              noTooltip
              class="text-(--text-17) font-semibold leading-(--leading-22) text-foreground"
              testID="phone-bar-title"
            />
          </View>
        </View>
      </If>
      <View
        class="absolute flex-row items-center"
        style={{ left: PHONE_BAR_SIDE, right: PHONE_BAR_SIDE, top: PHONE_BAR_TOP, minHeight: phoneBarIsland(), gap: PHONE_BAR_GAP, pointerEvents: "box-none" }}
        testID="phone-bar-row"
      >
        <If when={props.back} else={plain() ? <View style={{ width: PHONE_BAR_ISLAND, height: PHONE_BAR_ISLAND }} onLayout={(event: LayoutEvent) => left.set(event.bounds.size.width)} testID="phone-bar-slot-start" /> : undefined}>
          <View class="shrink-0" onLayout={(event: LayoutEvent) => left.set(event.bounds.size.width)}>
            {props.back}
          </View>
        </If>
        <If when={props.island} else={<View class="flex-1" style={{ pointerEvents: "none" }} />}>
          <View
            class="min-w-0 flex-1 flex-row"
            style={{
              pointerEvents: "box-none",
              opacity: islandEnter,
              transform: [
                { translateY: islandEnter.interpolate({ inputRange: [0, 1], outputRange: [-3, 0] }) },
                { scale: islandEnter.interpolate({ inputRange: [0, 1], outputRange: [0.94, 1] }) },
              ],
            }}
          >
            {props.island}
          </View>
        </If>
        <If when={props.actions} else={plain() ? <View style={{ width: PHONE_BAR_ISLAND, height: PHONE_BAR_ISLAND }} onLayout={(event: LayoutEvent) => right.set(event.bounds.size.width)} testID="phone-bar-slot-end" /> : undefined}>
          <View
            class="shrink-0 flex-row items-center"
            style={{
              gap: PHONE_BAR_GAP,
              opacity: actionsEnter,
              transform: [{ scale: actionsEnter.interpolate({ inputRange: [0, 1], outputRange: [0.88, 1] }) }],
            }}
            onLayout={(event: LayoutEvent) => right.set(event.bounds.size.width)}
          >
            {props.actions}
          </View>
        </If>
      </View>
    </View>
  );
}

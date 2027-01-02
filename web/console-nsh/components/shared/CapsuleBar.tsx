// The console's capsules of icon controls: a pill of round slots that floats over a page (glass
// where the window draws it) or is set into a bar.
//
// - `CapsuleNav`: the phone's bottom navigation. Fixed icon-only slots side by side, one of them
//   current: a lighter pill behind it slides to the next one, and its glyph fills and takes the
//   primary colour. A slot shows an icon, or a glyph of its own (a plugin's logo, or a portrait;
//   docs/console/mobile-bottom-nav.md).
// - `CapsuleToolbar` and `CapsuleButton`: a job's toolbar (its topic's foot, its page's bar or
//   foot). Buttons, not places: the first is the primary action (a white glyph on the primary
//   fill, with the solid buttons' finish: components/solidLook.ts), a stop is a pale red tinted
//   stop, the others quiet glyphs; a busy one runs the busy beam and takes no press. Two sizes: the navigation's own (`nav`, 58pt capsule, 24pt glyphs) so a toolbar
//   and the navigation look alike at a page's foot, and `compact` (44pt, 16pt glyphs) for a bar,
//   as tall as the default button; its buttons reach a 44pt target with the room around them.
//
// Every control's name is its accessible name and its tooltip; none draws text.
import type { JSX, token } from "nsh";
import { effect, untracked, View } from "nsh";
import { BAR_INSET, GlassCapsule, MOBILE_NAV_HEIGHT, mobileNavSlots, NAV_SLOT_MAX } from "../frame/mobileBar";
import { touchSlop } from "../../lib/touchTarget";
import { motionMs } from "../motion/tokens";
import type { IconName } from "../icons";
import { BAR_ICON_SIZE, BusyBeam, busyLook, type ButtonVariant, CIRCLE_BUTTON_SIZES, DISABLED_OPACITY, Icon, Tip, TipButton } from "../ui";
import { solidBox, solidStateStyles, type SolidTone } from "../solidLook";
import { TOOLBAR_PILL_GAP, TOOLBAR_PILL_HEIGHT, TOOLBAR_PILL_PAD, toolbarPillClass, toolbarPillStyle } from "./ToolbarPill";

type TokenName = Parameters<typeof token>[0];
type LayoutEvent = { bounds: { origin: { x: number; y: number }; size: { width: number; height: number } } };
export type CapsuleFrame = { x: number; y: number; w: number; h: number };

/* ---------- sizes ---------- */

/** A control's box and glyph, in points. */
export interface CapsuleSize {
  width: number;
  height: number;
  icon: number;
}
/** The navigation's slot: as tall as the capsule less its padding, as wide as a slot where there is room. */
export const CAPSULE_NAV_SIZE: CapsuleSize = { width: NAV_SLOT_MAX, height: MOBILE_NAV_HEIGHT - BAR_INSET * 2, icon: 24 };
/** A bar's (`ToolbarPill` metrics): 44pt capsule, 38pt circular buttons 2pt in and 2pt apart, 16pt icons. */
export const CAPSULE_COMPACT_HEIGHT = TOOLBAR_PILL_HEIGHT;
export const CAPSULE_COMPACT_SIZE: CapsuleSize = { width: CIRCLE_BUTTON_SIZES.md, height: CIRCLE_BUTTON_SIZES.md, icon: BAR_ICON_SIZE };
export const CAPSULE_COMPACT_INSET = TOOLBAR_PILL_PAD;

/* ---------- the navigation ---------- */

export interface CapsuleNavSlot {
  id: string;
  /** Its accessible name and tooltip. */
  label: string;
  /** Its glyph, filled and in the primary colour while it is the current slot. */
  icon?: IconName;
  /**
   * A glyph of its own in place of an icon (a plugin's centered 24pt logo box, or a 28pt portrait).
   * Unless `bare` is true, the slot takes press feedback as the icon slots do.
   */
  glyph?: () => JSX.Element;
  /** True for a portrait slot that is the whole slot, with no press fill added round it. */
  bare?: boolean;
  /** Its test id; its icon's is `<testID>-icon.<tint>`. */
  testID: string;
}

/**
 * The capsule of the phone's navigation: `slots` side by side, none reaching under its neighbour,
 * each NAV_SLOT_MAX wide where a strip `width` wide has room and narrower on a narrow phone; the
 * pill behind the `active` one (an id; null for none) slides to the next. `onSlotLayout` hears
 * each slot's frame in the row (by its test id) and the pill's (`highlight`, where its slide puts
 * it). It only draws and reports presses: what a slot opens is the caller's.
 */
export function CapsuleNav(props: {
  slots: CapsuleNavSlot[];
  active: string | null;
  onPress: (id: string) => void;
  /** The strip the capsule floats in, in points. */
  width: number;
  testID: string;
  /** The slots' row test id. */
  rowTestID?: string;
  style?: Record<string, unknown>;
  onSlotLayout?: (name: string, frame: CapsuleFrame) => void;
  /** Draws the capsule round the row of slots (the phone's navigation, whose capsule grows: MobileBottomNav); its own capsule without one. */
  frame?: (row: () => JSX.Element) => JSX.Element;
  /** The slots are out of sight: they take no presses and no focus, and are hidden from assistive technology. */
  inert?: boolean;
}) {
  const geometry = () => mobileNavSlots(props.width, props.slots.length);
  const activeIndex = () => props.slots.findIndex((slot) => slot.id === props.active);
  const rowHeight = CAPSULE_NAV_SIZE.height;
  // A selected slot's glyph is the primary buttons' colour, the others quiet.
  const tint = (selected: boolean): "primary" | "muted-foreground" => (selected ? "primary" : "muted-foreground");
  const report = (name: string) =>
    props.onSlotLayout
      ? ({ bounds }: LayoutEvent) => props.onSlotLayout?.(name, { x: bounds.origin.x, y: bounds.origin.y, w: bounds.size.width, h: bounds.size.height })
      : undefined;
  // Where the pill's slide puts it.
  effect(() => {
    const at = activeIndex();
    const { slot, left } = geometry();
    if (props.onSlotLayout && at >= 0) untracked(() => props.onSlotLayout?.("highlight", { x: left(at), y: 0, w: slot, h: rowHeight }));
  });
  const icon = (slot: CapsuleNavSlot, selected: boolean) => (
    <Icon name={slot.icon as IconName} size={24} filled={selected} color={tint(selected)} testID={`${slot.testID}-icon.${tint(selected)}`} />
  );
  const row = () => (
    <View
      class="relative flex-row"
      accessibilityElementsHidden={props.inert}
      importantForAccessibility={props.inert ? "no-hide-descendants" : undefined}
      style={{ width: geometry().rowWidth, height: rowHeight, pointerEvents: props.inert ? "none" : undefined }}
      testID={props.rowTestID}
    >
      <If when={activeIndex() >= 0}>
        <View
          accessibilityElementsHidden
          class="absolute bottom-0 left-0 top-0 rounded-full bg-blue/10"
          style={{
            width: geometry().slot,
            transform: [{ translateX: geometry().left(activeIndex()) }],
            transitionProperty: "transform",
            transitionDuration: motionMs(240),
            transitionTimingFunction: "cubic-bezier(0.2, 0.7, 0.2, 1)",
          }}
        />
      </If>
      <Each of={props.slots} key={(slot) => slot.id}>
        {(slot) => {
          const selected = () => props.active === slot().id;
          const bare = () => Boolean(slot().glyph && slot().bare);
          return (
            <TipButton
              selected={selected()}
              disabled={props.inert}
              onPress={() => props.onPress(slot().id)}
              accessibilityLabel={slot().label}
              testID={slot().testID}
              tooltip={<Tip text={slot().label} />}
              class={`items-center justify-center rounded-full ${bare() ? "" : "active:bg-hover-soft transition-colors duration-160"}`}
              style={{ width: geometry().slot }}
              onLayout={report(slot().testID)}
            >
              <If when={Boolean(slot().glyph)} else={icon(slot(), selected())}>
                {slot().glyph!()}
              </If>
            </TipButton>
          );
        }}
      </Each>
    </View>
  );
  // Glass where the window draws it (lib/glass.ts): the page shows through, blurred; else the
  // card's own fill, opaque (a tint alone left the page's text under the icons).
  return props.frame ? (
    props.frame(row)
  ) : (
    <GlassCapsule testID={props.testID} style={props.style}>
      {row()}
    </GlassCapsule>
  );
}

/* ---------- the toolbar ---------- */

/** How one of a toolbar's buttons looks in a state (also read by tests and the gallery). */
export interface CapsuleButtonLook {
  /** Which look, for test ids: `primary`, `danger`, `quiet`, `busy`, `disabled` (a caller may name its own). */
  look: string;
  glyph: IconName;
  filled: boolean;
  /** The button's own fill, hairline and hover/focus classes. */
  box: string;
  /** A layer over the fill, under the glyph (a danger button's red tint over its opaque card), or none. */
  tint?: string;
  /** The press layer's class. */
  press: string;
  /** The glyph's colour. */
  icon: TokenName;
  /** The busy beam's variant while busy. */
  beam: ButtonVariant;
  /** A solid button's tone (the primary one while it can act): the solid buttons' shadows by state. */
  solid?: SolidTone;
  /** Its keyboard focus ring's class (CAPSULE_FOCUS_RING unless the fill wants its own colour). */
  ring?: string;
}

/** A danger button's fill: the theme's danger at this share over the card, opaque (`bg-danger/12` over `bg-card`). */
export const CAPSULE_DANGER_TINT = 0.12;
/** The keyboard focus mark of each button: a ring inside the pill. */
export const CAPSULE_FOCUS_RING = "group-focus-visible:border-blue-lighter";
/** The primary button's: the ring in the colour written on its fill, as the solid buttons' (solidLook.ts). */
export const CAPSULE_SOLID_FOCUS_RING = "group-focus-visible:border-primary-foreground";

/**
 * The look of a toolbar button of `variant` with `glyph`, while `busy` (its action is under way:
 * the beam runs and it takes no press) or `disabled`. `primary` is the primary button: a white
 * glyph on the primary fill, with the solid buttons' finish (a crisp hairline, a lit top edge and
 * a soft shadow that deepens on hover, the fill a step deeper on hover and pressed, the shadow gone
 * while pressed). `danger` is a stop, not a solid destructive fill, and keeps no solid finish: a
 * red glyph on an opaque pale-red fill with a red hairline. Beside the raised primary blue it is a
 * quiet, opaque stop that reads on glass (red on the primary blue would be illegible, and a solid
 * red disc beside a solid blue one would shout); it stops a run, nothing is lost. `quiet` is the
 * navigation's idle slot: a muted glyph on no fill, the hover fill under the pointer and the
 * keyboard's focus.
 */
export function capsuleButtonLook(variant: "primary" | "danger" | "quiet", glyph: IconName, state: { busy?: boolean; disabled?: boolean } = {}): CapsuleButtonLook {
  if (variant === "quiet") {
    return {
      look: state.disabled ? "disabled" : "quiet",
      glyph,
      filled: false,
      box: `hover:bg-hover focus:bg-hover disabled:bg-transparent ${state.disabled ? DISABLED_OPACITY : ""}`,
      press: "group-active:bg-press",
      icon: "muted-foreground",
      beam: "plain",
    };
  }
  if (variant === "danger") {
    return {
      look: state.busy ? "busy" : state.disabled ? "disabled" : "danger",
      glyph,
      filled: true,
      // While busy the fill stays (the beam rides the hairline); disabled, the whole stop fades.
      box: `bg-card border-[0.5px] border-danger/35 ${state.disabled && !state.busy ? DISABLED_OPACITY : ""}`,
      tint: `bg-danger/12 ${state.disabled || state.busy ? "" : "group-hover:bg-danger/18 group-focus:bg-danger/18"}`,
      press: "group-active:bg-press",
      icon: "danger",
      beam: "danger",
    };
  }
  if (state.busy) {
    // As the console's primary Button while loading: its soft blue tint, ink glyph and blue beam.
    const busy = busyLook("primary");
    return { look: "busy", glyph, filled: true, box: busy.box, press: "", icon: busy.text, beam: "primary" };
  }
  if (state.disabled) {
    return {
      look: "disabled",
      glyph,
      filled: true,
      box: `${solidBox("primary")} ${DISABLED_OPACITY}`,
      press: "",
      icon: "primary-foreground",
      beam: "primary",
    };
  }
  return {
    look: "primary",
    glyph,
    filled: true,
    // Pressed, the fill itself deepens (`active:`), past the hover and focus fill.
    box: `${solidBox("primary")} focus:bg-primary-hover`,
    press: "",
    icon: "primary-foreground",
    beam: "primary",
    solid: "primary",
    ring: CAPSULE_SOLID_FOCUS_RING,
  };
}

/** One of a toolbar's icon buttons, its name read out and shown as its tooltip. */
export function CapsuleButton(props: {
  look: CapsuleButtonLook;
  label: string;
  busy?: boolean;
  disabled?: boolean;
  onPress?: () => void;
  testID: string;
  /** Its box and glyph; the navigation's slot when not given. */
  size?: CapsuleSize;
  onLayout?: (event: LayoutEvent) => void;
  onIconLayout?: (event: LayoutEvent) => void;
}) {
  const size = () => props.size ?? CAPSULE_NAV_SIZE;
  const enabled = () => !props.disabled && !props.busy;
  // A solid one's shadows (solidLook.ts); its focus ring is the ring view below, not a shadow.
  const solid = () => solidStateStyles(props.look.solid);
  return (
    <TipButton
      disabled={!enabled()}
      onPress={() => enabled() && props.onPress?.()}
      accessibilityLabel={props.label}
      tooltip={<Tip text={props.label} />}
      testID={props.testID}
      onLayout={props.onLayout}
      // A compact one's target is 44pt tall, its 36pt and the room around it
      // (lib/touchTarget.ts); beside its neighbours it keeps to half the capsule's inset.
      hitSlop={touchSlop(size().height, size().width, CAPSULE_COMPACT_INSET)}
      class={`group relative items-center justify-center overflow-hidden rounded-full border-transparent transition-colors duration-160 ${props.look.box}`}
      style={{ width: size().width, height: size().height, boxShadow: solid().style?.boxShadow }}
      hoverStyle={solid().hoverStyle}
      activeStyle={solid().activeStyle}
      disabledStyle={solid().disabledStyle}
    >
      <If when={props.look.tint}>
        <View accessibilityElementsHidden class={`absolute inset-0 transition-colors duration-160 ${props.look.tint}`} style={{ pointerEvents: "none" }} />
      </If>
      <View accessibilityElementsHidden class={`absolute inset-0 transition-colors duration-100 ease-out ${props.look.press}`} style={{ pointerEvents: "none" }} />
      {/* The keyboard's focus: a ring inside the pill, plain on the primary fill as on the others. */}
      <View
        accessibilityElementsHidden
        class={`absolute inset-0 rounded-full border-2 border-transparent ${props.look.ring ?? CAPSULE_FOCUS_RING}`}
        style={{ pointerEvents: "none" }}
        testID={`${props.testID}-focus-ring`}
      />
      {/* The glyph's test id names what it draws (headless tests have no image or style query). */}
      <Icon
        name={props.look.glyph}
        filled={props.look.filled}
        size={size().icon}
        color={props.look.icon}
        testID={`${props.testID}-icon.${props.look.glyph}.${props.look.look}.${props.look.icon}`}
        onLayout={props.onIconLayout}
      />
      <BusyBeam busy={!!props.busy} variant={props.look.beam} radius={size().height / 2} testID={`${props.testID}-loading`} />
    </TipButton>
  );
}

/** The size of a toolbar's controls: the navigation's, or the compact one. */
export const capsuleToolbarSize = (compact: boolean): CapsuleSize => (compact ? CAPSULE_COMPACT_SIZE : CAPSULE_NAV_SIZE);
/** A toolbar's padding, and the room between its buttons. */
export const capsuleToolbarInset = (compact: boolean) => (compact ? TOOLBAR_PILL_PAD : BAR_INSET);
const capsuleToolbarGap = (compact: boolean) => (compact ? TOOLBAR_PILL_GAP : BAR_INSET);

/**
 * A toolbar's capsule round its buttons, sharing `ToolbarPill`'s capsule surface (`toolbarPillClass`
 * / `toolbarPillStyle`). `floating`: over a page (its foot, a conversation's foot), glass with E2
 * shadow. Else set flat into a bar (`bg-card`, `border-line-faint`, no shadow).
 * `compact`: 44pt tall with 38pt circles (`ToolbarPill`'s exact geometry); else the navigation's height.
 */
export function CapsuleToolbar(props: {
  label: string;
  floating?: boolean;
  compact?: boolean;
  testID: string;
  onLayout?: (event: LayoutEvent) => void;
  onRowLayout?: (event: LayoutEvent) => void;
  children?: JSX.Element;
}) {
  const floating = () => Boolean(props.floating);
  const pad = () => capsuleToolbarInset(!!props.compact);
  const gap = () => capsuleToolbarGap(!!props.compact);
  return (
    <View
      role="toolbar"
      accessibilityLabel={props.label}
      class={`max-w-full flex-row items-center ${toolbarPillClass(floating())}`}
      style={{ padding: pad(), ...toolbarPillStyle(floating()) }}
      testID={props.testID}
      onLayout={props.onLayout}
    >
      <View class="flex-row items-center" style={{ gap: gap(), height: capsuleToolbarSize(!!props.compact).height }} onLayout={props.onRowLayout}>
        {props.children}
      </View>
    </View>
  );
}

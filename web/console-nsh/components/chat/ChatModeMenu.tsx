// The chat page's mode: Solo (one conversation that starts work threads) or Topics (the list of
// topics). One or the other, kept on this device (lib/stores/chatModeStore.js); the same choice is
// in Settings › General and in Setup's appearance step, as the cards themselves (`ChatModeCards`; Settings folds them into a row and a dialog, components/settings/ChatModeSetting.tsx). Shown as a small caret beside the page's title, only where Solo exists.
//
// Each mode is a card (components/shared/ModeCard.tsx): a small drawing of it (Solo: one conversation branching into threads;
// Topics: a list of rows, one picked), its name and a line on what it is, and a tick at the end of the chosen one.
// The chosen card is tinted, with a darker hairline and a soft halo round it. On the desktops the
// cards are radio items in a tailed popover with the dialogs' 18pt corners (the cards' 9pt nested
// in them by its hairline and 8pt padding); on phones they are on the shared floating paper
// (`PopupSheet`), whose rows have the same nested corners, and the mode changes once the paper has
// gone, so it does not vanish with the trigger it came from.
import type { CanvasRenderingContext2D, JSX, ViewRef } from "nsh";
import { Canvas, cleanup, effect, keymap, signal, token, untracked, View, windowSize } from "nsh";
import { Button as BaseButton, Popover } from "nsh/base";
import { CAPSULE_HEIGHT, capsuleClass, capsuleStyle } from "../capsuleLook";
import { BAR_ICON_SIZE, holdEscape, Icon, MENU_POPUP_STYLE, PopupSheet, popupSheets, Tip, trackPopup, type IconName } from "../ui";
import { cornersClass, DIALOG_CORNERS, RADIUS } from "../corners";
import { MODE_ART_HEIGHT, MODE_ART_WIDTH, ModeCardBody, modeCardClass as cardClass, modeCardHalo as halo } from "../shared/ModeCard";
import {
  choosePickerPlacement,
  PICKER_STARTING_ABOVE,
  PICKER_STARTING_BELOW,
  PickerTail,
  popoverTailLeft,
  POPUP_INSET_X,
  POPUP_INSET_Y,
  POPUP_MARGIN,
  TAIL_HEIGHT,
  TAIL_WIDTH,
  type PickerSide,
} from "../shared/PopoverPicker";
import { withAlpha } from "../motion/color";
import { translate } from "../../lib/core/context.js";
import { chatModeState } from "../../lib/stores/index.js";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

export type ChatMode = "solo" | "topics";

/** The mode's icon (matching the navigation's item in lib/shell.ts). */
export const chatModeIcon = (mode: ChatMode): IconName => (mode === "solo" ? "PhUserCircle" : "PhChats");

/** Past the 9pt tail with 3pt of air, matching AgentSwitcher's popover gap. */
const MODE_POPOVER_GAP = 12;

const MODES: { id: ChatMode; label: () => string; note: () => string }[] = [
  { id: "solo", label: () => t("chat_topic_solo"), note: () => t("chat_mode_solo_note") },
  { id: "topics", label: () => t("chat_topics_title"), note: () => t("chat_mode_topics_note") },
];

const chosen = (mode: ChatMode) => (mode === "solo" ? chatModeState.mode === "solo" : chatModeState.mode !== "solo");

/** The drawing's plate, in points; Settings' Theme row shows its picture at the same size (ThemePicker.tsx). */
export const ART_WIDTH = MODE_ART_WIDTH;
export const ART_HEIGHT = MODE_ART_HEIGHT;

/** A pill of `h` points at (`x`, `y` its middle) `w` long: a line with round ends. */
function bar(cx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, color: string) {
  cx.fillStyle = color;
  cx.beginPath();
  cx.roundRect(x, y - h / 2, w, h, h / 2);
  cx.fill();
}

function dot(cx: CanvasRenderingContext2D, x: number, y: number, color: string) {
  cx.fillStyle = color;
  cx.beginPath();
  cx.arc(x, y, 1.8, 0, Math.PI * 2);
  cx.fill();
}

/** Solo: one conversation (a page of lines), branching into three threads (pills, each with its state's dot). */
function drawSolo(cx: CanvasRenderingContext2D) {
  const c = (name: string) => String(token(name as never));
  // The conversation.
  cx.fillStyle = c("muted");
  cx.strokeStyle = c("ring");
  cx.lineWidth = 1;
  cx.beginPath();
  cx.roundRect(10.5, 12.5, 37.5, 41, 5);
  cx.fill();
  cx.stroke();
  bar(cx, 15, 21.8, 19, 3.5, c("muted-foreground"));
  bar(cx, 23.8, 30.4, 19, 3.5, withAlpha(c("placeholder"), 0.7));
  bar(cx, 15, 39.3, 22.6, 3.5, c("muted-foreground"));
  bar(cx, 15, 47.3, 12.4, 3.5, withAlpha(c("placeholder"), 0.45));
  // The branches.
  const rows = [17.8, 33.6, 49.4];
  cx.strokeStyle = c("primary");
  cx.lineWidth = 1.2;
  cx.lineCap = "round";
  cx.beginPath();
  cx.moveTo(48, 33.6);
  cx.lineTo(70, 33.6);
  for (const y of [rows[0], rows[2]]) {
    cx.moveTo(56, 33.6);
    cx.bezierCurveTo(63, 33.6, 61.5, y, 70, y);
  }
  cx.stroke();
  // The threads.
  const states = [c("primary"), c("warn"), c("ok")];
  const lengths = [18.4, 14.4, 16.9];
  rows.forEach((y, i) => {
    cx.fillStyle = c("card");
    cx.strokeStyle = c("line-soft");
    cx.lineWidth = 1;
    cx.beginPath();
    cx.roundRect(70.5, y - 6, 38, 12, 6);
    cx.fill();
    cx.stroke();
    dot(cx, 77.1, y, states[i]);
    bar(cx, 82.7, y, lengths[i], 3, withAlpha(c("placeholder"), 0.7));
  });
}

/** Topics: a list of three topics, the first one picked. */
function drawTopics(cx: CanvasRenderingContext2D) {
  const c = (name: string) => String(token(name as never));
  const lengths = [39.5, 50, 33];
  lengths.forEach((length, i) => {
    const picked = i === 0;
    const y = 11.8 + i * 15.5;
    cx.fillStyle = picked ? c("selection-strong") : c("muted");
    cx.strokeStyle = picked ? c("ring") : c("line-soft");
    cx.lineWidth = picked ? 1.2 : 1;
    cx.beginPath();
    cx.roundRect(10.5, y + 0.5, 97.5, 12, 4);
    cx.fill();
    cx.stroke();
    const middle = y + 6.5;
    dot(cx, 16.7, middle, picked ? c("primary") : withAlpha(c("placeholder"), 0.6));
    bar(cx, 23.8, middle, length, 3.3, picked ? withAlpha(c("muted-foreground"), 0.85) : withAlpha(c("blue-lighter"), 0.8));
    bar(cx, 92, middle, 10.4, 3.3, withAlpha(c("blue-lighter"), picked ? 0.75 : 0.6));
  });
}

/** A mode's drawing on its plate (the cards', and Settings' row's). */
export function ChatModeArt(props: { mode: ChatMode }) {
  return (
    <View class={`shrink-0 ${cornersClass(8)} border border-line-faint bg-paper`} style={{ width: ART_WIDTH, height: ART_HEIGHT }}>
      <Canvas
        accessibilityElementsHidden
        style={{ position: "absolute", left: -1, top: -1, width: ART_WIDTH, height: ART_HEIGHT, pointerEvents: "none" }}
        draw={(cx) => (props.mode === "solo" ? drawSolo(cx) : drawTopics(cx))}
      />
    </View>
  );
}

/** The current mode with its name and line (Settings' row). */
export function currentChatMode() {
  const mode = MODES[chosen("solo") ? 0 : 1];
  return { id: mode.id, label: mode.label(), note: mode.note() };
}

/**
 * The two cards as a radio group on the page itself: Setup's appearance step shows it as it
 * is, Settings › General's Chat mode in its dialog, and the phone's paper holds it. A press changes the mode at
 * once, or goes to `onChoose` in its place. `class` lays the cards out (a column by default);
 * each card is `<testID>-option-<mode>`.
 */
export function ChatModeCards(props: {
  testID: string;
  groupTestID?: string;
  label?: string;
  class?: string;
  onChoose?: (mode: ChatMode) => void;
}) {
  return (
    <View
      role="radiogroup"
      accessibilityLabel={props.label ?? t("chat_mode_label")}
      class={props.class ?? "gap-2.5"}
      testID={props.groupTestID ?? props.testID}
    >
      {MODES.map((mode) => (
        <BaseButton
          role="radio"
          selected={chosen(mode.id)}
          accessibilityLabel={mode.label()}
          accessibilityDescription={mode.note()}
          onPress={() => (props.onChoose ? props.onChoose(mode.id) : chatModeState.setMode(mode.id))}
          testID={`${props.testID}-option-${mode.id}`}
          class={`${cardClass(chosen(mode.id))} active:bg-hover`}
          style={halo(chosen(mode.id))}
        >
          <ModeCardBody art={<ChatModeArt mode={mode.id} />} label={mode.label()} note={mode.note()} selected={chosen(mode.id)} />
        </BaseButton>
      ))}
    </View>
  );
}

/** The class that makes a trigger the `group` its capsule's wash answers to: the view that is hovered, pressed and focused. */
export const MODE_TRIGGER_CLASS = "group";

/**
 * The capsule trigger's classes. `box` is the capsule: its fill (the card's, or the glass one) is
 * the same at rest, under the pointer, pressed and while the menu is open, so the page never shows
 * through a capsule that floats over it. `wash` is a layer over that fill, under the icons, which
 * shows those states (and the keyboard's focus, as a ring inside the pill, as JumpToLatest's).
 */
export function modeCapsuleLook(glass: boolean, open: boolean): { box: string; wash: string } {
  return {
    box: `relative flex-row items-center ${capsuleClass(glass)}`,
    wash:
      `absolute inset-0 rounded-full border-2 border-transparent transition-colors duration-[180ms] ` +
      `group-hover:bg-hover group-active:bg-press group-focus-visible:border-blue${open ? " bg-hover" : ""}`,
  };
}

/** The icon-only 44pt capsule trigger: the current mode's outline icon (concentric with the left semicircle) and a rotating caret. */
function ModeCapsuleTrigger(props: { open: () => boolean; glass: boolean; id: () => string }) {
  const icon = () => chatModeIcon(currentChatMode().id);
  const look = () => modeCapsuleLook(props.glass, props.open());
  return (
    <View
      class={look().box}
      style={{
        ...capsuleStyle(props.glass),
        height: CAPSULE_HEIGHT,
        paddingLeft: 13,
        paddingRight: 12,
        gap: 6,
      }}
    >
      <View
        accessibilityElementsHidden
        class={look().wash}
        style={{ pointerEvents: "none" }}
        testID={`${props.id()}-wash.${props.open() ? "open" : "rest"}`}
      />
      <Icon name={icon()} size={BAR_ICON_SIZE} color="subtle" testID={`${props.id()}-icon.${icon()}`} />
      <Icon
        name="PhCaretDown"
        size={13}
        color="muted-foreground"
        class={`transition duration-180 ${props.open() ? "rotate-180" : ""}`}
        testID={`${props.id()}-caret`}
      />
    </View>
  );
}

/** `glass`: floating glass look on the phone's bar (default `false`: flat `bg-card` pill matching `ToolbarPill`). */
export function ChatModeMenu(props: { testID?: string; glass?: boolean; trigger?: JSX.Element }) {
  const id = () => props.testID ?? "chat-mode-menu";
  // Phones: the paper's state, and the mode picked on it, set once it has gone.
  const sheetOpen = signal(false);
  const menuOpen = signal(false);
  const open = () => sheetOpen() || menuOpen();
  let picked: ChatMode | null = null;
  holdEscape(menuOpen);
  trackPopup(open);

  const active = signal<ChatMode>("topics");
  effect(() => {
    if (!menuOpen()) return;
    untracked(() => active.set(currentChatMode().id));
    const flip = () => active.set(untracked(active) === "solo" ? "topics" : "solo");
    cleanup(
      keymap.bind(
        {
          up: flip,
          down: flip,
          enter: () => {
            chatModeState.setMode(untracked(active));
            menuOpen.set(false);
          },
        },
        { when: "always" },
      ),
    );
  });

  let anchor: ViewRef | undefined;
  const anchorTop = signal<number | null>(null);
  const anchorHeight = signal(0);
  const anchorMiddle = signal(0);
  const measure = () =>
    void anchor?.measure().then((box) => {
      if (!box) return;
      anchorTop.set(box.pagePosition.y);
      anchorHeight.set(box.bounds.size.height);
      anchorMiddle.set(box.pagePosition.x + box.bounds.size.width / 2);
    });
  effect(() => {
    void windowSize().width;
    void windowSize().height;
    untracked(measure);
  });
  effect(() => {
    if (menuOpen()) untracked(measure);
  });

  const placement = () =>
    choosePickerPlacement({
      top: anchorTop(),
      height: anchorHeight(),
      windowHeight: windowSize().height,
      preferred: "bottom",
      gap: MODE_POPOVER_GAP,
    });
  const shownSide = signal<PickerSide>("bottom");
  const popupLeft = signal<number | null>(null);
  const popupWidth = signal(0);
  const tailLeft = () =>
    popoverTailLeft({
      anchorMiddle: anchorMiddle(),
      popupLeft: popupLeft(),
      popupWidth: popupWidth(),
      cornerRadius: RADIUS.dialog,
    });

  const anchorView = () => (
    <View
      ref={(node: ViewRef) => {
        anchor = node;
      }}
    >
      {props.trigger ?? <ModeCapsuleTrigger open={open} glass={Boolean(props.glass)} id={id} />}
    </View>
  );

  return (
    <>
      <PopupSheet
        open={popupSheets() && sheetOpen()}
        onClose={() => sheetOpen.set(false)}
        onClosed={() => {
          const mode = picked;
          picked = null;
          if (mode !== null) chatModeState.setMode(mode);
        }}
        label={t("chat_mode_label")}
        testID={`${id()}-popup`}
      >
        {() => (
          <ChatModeCards
            class="gap-2.5 p-2"
            testID={`${id()}-popup`}
            groupTestID={`${id()}-popup-list`}
            onChoose={(mode) => {
              picked = chosen(mode) ? null : mode;
              sheetOpen.set(false);
            }}
          />
        )}
      </PopupSheet>
      <If
        when={!popupSheets()}
        else={
          <View
            role="button"
            accessibilityLabel={t("chat_mode_label")}
            accessibilityState={{ expanded: sheetOpen() }}
            class={MODE_TRIGGER_CLASS}
            testID={`${id()}-trigger`}
            onPress={() => sheetOpen.set(!untracked(sheetOpen))}
          >
            {anchorView()}
          </View>
        }
      >
        <Popover
          open={menuOpen()}
          onOpenChange={({ open: next }) => menuOpen.set(next)}
          placement={placement().side}
          align="start"
          offset={placement().offset}
          margin={POPUP_MARGIN}
          onPosition={({ placement: side, bounds }) => {
            shownSide.set(side === "top" ? "top" : "bottom");
            popupLeft.set(bounds.origin.x);
            popupWidth.set(bounds.size.width);
          }}
          popupClass={`w-[368px] ${DIALOG_CORNERS} border border-line-faint bg-dialog py-2 transition duration-180`}
          popupStyle={{
            ...MENU_POPUP_STYLE,
            maxWidth: windowSize().width - 2 * POPUP_MARGIN,
            transformOrigin: `${popupLeft() === null ? "50%" : `${POPUP_INSET_X + tailLeft() + TAIL_WIDTH / 2}px`} ${placement().side === "top" ? "100%" : "0%"}`,
          }}
          popupStartingClass={placement().side === "top" ? PICKER_STARTING_ABOVE : PICKER_STARTING_BELOW}
          popupEndingClass={placement().side === "top" ? PICKER_STARTING_ABOVE : PICKER_STARTING_BELOW}
          trigger={
            <View
              role="button"
              accessibilityLabel={t("chat_mode_label")}
              accessibilityState={{ expanded: menuOpen() }}
              class={MODE_TRIGGER_CLASS}
              tooltip={<Tip text={`${t("chat_mode_label")}: ${currentChatMode().label}`} />}
              testID={`${id()}-trigger`}
            >
              {anchorView()}
            </View>
          }
        >
          <View class="relative" testID={`${id()}-popover`}>
            <If when={popupLeft() !== null}>
              <PickerTail
                up={shownSide() === "bottom"}
                style={{
                  left: tailLeft(),
                  ...(shownSide() === "top" ? { bottom: -(POPUP_INSET_Y + TAIL_HEIGHT) } : { top: -(POPUP_INSET_Y + TAIL_HEIGHT) }),
                }}
                testID={`${id()}-tail`}
              />
            </If>
            <View role="menu" accessibilityLabel={t("chat_mode_label")} class="gap-2.5 px-2">
              {MODES.map((mode) => (
                <BaseButton
                  role="menuitemradio"
                  selected={chosen(mode.id)}
                  accessibilityLabel={mode.label()}
                  accessibilityDescription={mode.note()}
                  onMouseEnter={() => active.set(mode.id)}
                  onPress={() => {
                    chatModeState.setMode(mode.id);
                    menuOpen.set(false);
                  }}
                  testID={`${id()}-option-${mode.id}`}
                  class={`${cardClass(chosen(mode.id))} ${!chosen(mode.id) && active() === mode.id ? "bg-hover-soft" : ""} active:bg-hover focus-visible:bg-hover`}
                  style={halo(chosen(mode.id))}
                >
                  <ModeCardBody art={<ChatModeArt mode={mode.id} />} label={mode.label()} note={mode.note()} selected={chosen(mode.id)} />
                </BaseButton>
              ))}
            </View>
          </View>
        </Popover>
      </If>
    </>
  );
}

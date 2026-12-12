// The chat page's mode: Solo (one conversation that starts work threads) or Topics (the list of
// topics). One or the other, kept on this device (lib/stores/chatModeStore.js); the same choice is
// in Settings › General and in Setup's appearance step, as the cards themselves (`ChatModeCards`; Settings folds them into a row and a dialog, components/settings/ChatModeSetting.tsx). Shown as a small caret beside the page's title, only where Solo exists.
//
// Each mode is a card: a small drawing of it (Solo: one conversation branching into threads;
// Topics: a list of rows, one picked), its name and a line on what it is, and a tick at the end of the chosen one.
// The chosen card is tinted, with a darker hairline and a soft halo round it. On the desktops the
// cards are a menu's radio items in a popup with the dialogs' 18pt corners (the cards' 9pt nested
// in them by its hairline and 8pt padding); on phones they are on the shared floating paper
// (`PopupSheet`), whose rows have the same nested corners, and the mode changes once the paper has
// gone, so it does not vanish with the trigger it came from.
import type { CanvasRenderingContext2D, JSX } from "nsh";
import { Canvas, signal, Text, token, View } from "nsh";
import { Button as BaseButton, Menu, MenuItem } from "nsh/base";
import { Icon, MENU_POPUP_STYLE, MENU_STARTING, MenuIconTrigger, POPUP_ROW_RADIUS, PopupSheet, popupSheets, trackPopup } from "../ui";
import { cornersClass, DIALOG_CORNERS } from "../corners";
import { withAlpha } from "../motion/color";
import { translate } from "../../lib/core/context.js";
import { chatModeState } from "../../lib/stores/index.js";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

type ChatMode = "solo" | "topics";

const MODES: { id: ChatMode; label: () => string; note: () => string }[] = [
  { id: "solo", label: () => t("chat_topic_solo"), note: () => t("chat_mode_solo_note") },
  { id: "topics", label: () => t("chat_topics_title"), note: () => t("chat_mode_topics_note") },
];

const chosen = (mode: ChatMode) => (mode === "solo" ? chatModeState.mode === "solo" : chatModeState.mode !== "solo");

/** The drawing's plate, in points; Settings' Theme row shows its picture at the same size (ThemePicker.tsx). */
export const ART_WIDTH = 118;
export const ART_HEIGHT = 66;

const CARD_CORNERS = cornersClass(POPUP_ROW_RADIUS);
const CARD_BOX = `flex-row items-center gap-4 ${CARD_CORNERS} border py-3.5 pl-3 pr-4 transition-colors duration-120`;
// The chosen card's halo: 3pt round its hairline.
const halo = (selected: boolean) => (selected ? { boxShadow: `0 0 0 3px ${String(token("selection-strong"))}` } : {});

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

/** A card's content: the drawing, the name and its line, the tick when chosen. */
function ModeCardBody(props: { mode: ChatMode; label: string; note: string; selected: boolean }) {
  return (
    <>
      <ChatModeArt mode={props.mode} />
      <View class="flex-1 gap-0.5">
        <Text class="text-(--text-15) leading-(--leading-22) font-semibold text-foreground">{props.label}</Text>
        <Text class="text-(--text-13) leading-(--leading-21) text-muted-foreground">{props.note}</Text>
      </View>
      {/* The themes' tick (ThemePicker's cards): on the chosen card only, its place kept on the other. */}
      <View
        accessibilityElementsHidden
        class={`size-5 shrink-0 items-center justify-center rounded-full bg-primary transition-opacity duration-120 ${props.selected ? "opacity-100" : "opacity-0"}`}
      >
        <Icon name="PhCheck" size={12} color="primary-foreground" />
      </View>
    </>
  );
}

const cardClass = (selected: boolean) =>
  `${CARD_BOX} ${selected ? "border-primary-line bg-selection" : "border-line-faint bg-card hover:bg-hover-soft"}`;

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
          <ModeCardBody mode={mode.id} label={mode.label()} note={mode.note()} selected={chosen(mode.id)} />
        </BaseButton>
      ))}
    </View>
  );
}

/** `trigger`: what opens it in place of the caret (the phone bar's Solo island, a plain view: see `nsh/base`'s Menu). */
export function ChatModeMenu(props: { testID?: string; trigger?: JSX.Element }) {
  const id = () => props.testID ?? "chat-mode-menu";
  // Phones: the paper's state, and the mode picked on it, set once it has gone.
  const sheetOpen = signal(false);
  const menuOpen = signal(false);
  let picked: ChatMode | null = null;
  trackPopup(() => sheetOpen() || menuOpen());
  const trigger = () =>
    props.trigger ?? <MenuIconTrigger icon="PhCaretDown" label={t("chat_mode_label")} testID={`${id()}-trigger`} />;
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
      <Menu
        trigger={trigger()}
        placement="bottom"
        align="start"
        open={popupSheets() ? false : undefined}
        onOpenChange={({ open }) => {
          // Phones: the trigger asks to open, and the paper opens instead.
          if (popupSheets()) {
            if (open) sheetOpen.set(true);
            return;
          }
          menuOpen.set(open);
        }}
        popupClass={`w-[368px] ${DIALOG_CORNERS} border border-line-faint bg-dialog transition duration-120`}
        popupStyle={MENU_POPUP_STYLE}
        popupStartingClass={MENU_STARTING}
        popupEndingClass="opacity-0"
      >
        {MODES.map((mode, index) => (
          <MenuItem
            role="menuitemradio"
            checked={chosen(mode.id)}
            accessibilityLabel={mode.label()}
            accessibilityDescription={mode.note()}
            indicator={<View />}
            indicatorClass="hidden"
            onSelect={() => chatModeState.setMode(mode.id)}
            testID={`${id()}-option-${mode.id}`}
            // The popup lays its items out in a view that clips them: its 8pt padding and the gap
            // between the cards are their margins, so the chosen one's halo is inside the clip.
            class={`${cardClass(chosen(mode.id))} ${chosen(mode.id) ? "ring-3 ring-selection-strong" : "focus:bg-hover"} mx-2 ${index > 0 ? "mt-2.5 mb-2" : "mt-2"}`}
          >
            <ModeCardBody mode={mode.id} label={mode.label()} note={mode.note()} selected={chosen(mode.id)} />
          </MenuItem>
        ))}
      </Menu>
    </>
  );
}

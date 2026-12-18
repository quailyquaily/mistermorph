// A mode's card: a small drawing of the mode, its name and a line on what it is, and a tick at the
// end of the chosen one. The chosen card is tinted, with a darker hairline and a soft halo round it.
// The chat mode's cards (components/chat/ChatModeMenu.tsx: its menu, its paper on phones, Settings
// and Setup) and the composer mode's (components/settings/ComposerModeSetting.tsx) are this one:
// `ModeCardBody` is a card's content, in whatever takes the press (a radio button, a menu's radio
// item), which takes `modeCardClass` and `modeCardHalo`. `ModeCards` is the cards as a radio group.
import type { JSX } from "nsh";
import { Text, token, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { Icon, POPUP_ROW_RADIUS } from "../ui";
import { cornersClass } from "../corners";

/** The drawing's plate, in points; Settings' Theme row shows its picture at the same size (ThemePicker.tsx). */
export const MODE_ART_WIDTH = 118;
export const MODE_ART_HEIGHT = 66;

const CARD_CORNERS = cornersClass(POPUP_ROW_RADIUS);
const CARD_BOX = `flex-row items-center gap-4 ${CARD_CORNERS} border py-3.5 pl-3 pr-4 transition-colors duration-120`;

/** The card's box, chosen or not. */
export const modeCardClass = (selected: boolean) =>
  `${CARD_BOX} ${selected ? "border-primary-line bg-selection" : "border-line-faint bg-card hover:bg-hover-soft"}`;

/** The chosen card's halo: 3pt round its hairline. */
export const modeCardHalo = (selected: boolean) => (selected ? { boxShadow: `0 0 0 3px ${String(token("selection-strong"))}` } : {});

/** A card's content: the drawing, the name and its line, the tick when chosen. */
export function ModeCardBody(props: { art: JSX.Element; label: string; note: string; selected: boolean }) {
  return (
    <>
      {props.art}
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

/**
 * Cards as a radio group on the page itself: a press reports the card's mode. `class` lays the
 * cards out (a column by default); each card is `<testID>-option-<id>`. `modes` is read once: the
 * cards are the same ones for as long as the group shows, and what they say follows the language.
 */
export function ModeCards<Mode extends string>(props: {
  modes: readonly { id: Mode; label: () => string; note: () => string; art: () => JSX.Element }[];
  chosen: (mode: Mode) => boolean;
  onChoose: (mode: Mode) => void;
  label: string;
  testID: string;
  groupTestID?: string;
  class?: string;
}) {
  return (
    <View role="radiogroup" accessibilityLabel={props.label} class={props.class ?? "gap-2.5"} testID={props.groupTestID ?? props.testID}>
      {props.modes.map((mode) => (
        <BaseButton
          role="radio"
          selected={props.chosen(mode.id)}
          accessibilityLabel={mode.label()}
          accessibilityDescription={mode.note()}
          onPress={() => props.onChoose(mode.id)}
          testID={`${props.testID}-option-${mode.id}`}
          class={`${modeCardClass(props.chosen(mode.id))} active:bg-hover`}
          style={modeCardHalo(props.chosen(mode.id))}
        >
          <ModeCardBody art={mode.art()} label={mode.label()} note={mode.note()} selected={props.chosen(mode.id)} />
        </BaseButton>
      ))}
    </View>
  );
}

// The interface's font size: five levels on one fader (the settings' threshold control,
// SettingPercent's look), with the level's name read out inside it, and a short sample of text. Settings › General and Setup's appearance step show the same control.
// A change shows at once, everywhere, this control included, and is kept on this device
// (lib/stores/fontSizeStore.js).
import { cleanup, effect, keymap, PanResponder, signal, Text, untracked, View, type ViewRef } from "nsh";
import { translate } from "../../lib/core/context.js";
import { DEFAULT_FONT_LEVEL, FONT_LEVEL_MAX, FONT_LEVEL_MIN, FONT_LEVELS } from "../../lib/core/typography.js";
import { fontSizeState } from "../../lib/stores/index.js";
import { settingControlBox } from "../settings-page/parts";
import { useRevealRow } from "../settings-page/reveal";
import { CARD_CORNERS } from "../corners";
import { BUBBLE_CLASS } from "../chat/userBubble";
import { isMobile } from "../../lib/shell";
import { FADER_BOX_CLASS, FADER_HOVER_CLASS, FaderFace } from "../shared/Fader";
import { fontSizeAt } from "./fontSizeTrack";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

const COUNT = FONT_LEVELS.length;

/** A level's name ("Standard"): what the fader shows inside its bar. */
export const fontLevelName = (level: number) => t(FONT_LEVELS[level - 1].nameKey);
const levelName = fontLevelName;
/** "2 of 5 — Standard (default)": what the control reads out, to the eye and to a screen reader. */
export const fontLevelText = (level: number) =>
  t(level === DEFAULT_FONT_LEVEL ? "settings_font_size_value_default" : "settings_font_size_value", { level, name: levelName(level) });

/**
 * The slider. nsh/base's Slider says a bare number to screen readers; this one says the level's
 * name, so it is the console's own: one view that is the slider for the pointer, the keyboard
 * (arrows by one level, Home and End to the ends) and assistive technology (an adjustable with its
 * value, and increment and decrement actions). The bar is five equal columns, a press anywhere in
 * a column is that level, and the fill ends at that column's far edge.
 */
function FontSizeSlider(props: { label: string }) {
  const level = () => fontSizeState.level;
  const set = (next: number) => fontSizeState.setLevel(next);
  const step = (by: number) => set(untracked(level) + by);
  let node: ViewRef | undefined;
  let width = 0;
  const focused = signal(false);
  effect(() => {
    if (!focused()) return;
    cleanup(
      keymap.bind(
        {
          right: () => step(1),
          up: () => step(1),
          left: () => step(-1),
          down: () => step(-1),
          pageup: () => step(1),
          pagedown: () => step(-1),
          home: () => set(FONT_LEVEL_MIN),
          end: () => set(FONT_LEVEL_MAX),
        },
        { when: "always" },
      ),
    );
  });
  // Where the finger went down in the track, and on the page: a drag goes on from there, wherever
  // the text that grows around the slider moves it meanwhile.
  let from = { x: 0, pageX: 0 };
  const at = (x: number) => {
    const next = fontSizeAt(x, width);
    if (next !== null && next !== untracked(level)) set(next);
  };
  const pan = PanResponder.create({
    onStartShouldSetPanResponder: () => true,
    onMoveShouldSetPanResponder: () => true,
    onPanResponderGrant: (event) => {
      from = { x: event.locationX, pageX: event.pageX };
      node?.focus();
      at(from.x);
    },
    onPanResponderMove: (event) => at(from.x + event.pageX - from.pageX),
    onPanResponderTerminationRequest: () => false,
  });
  return (
    <View
      ref={(view: ViewRef) => {
        node = view;
      }}
      accessible
      focusable
      role="adjustable"
      accessibilityLabel={props.label}
      accessibilityValue={{ min: FONT_LEVEL_MIN, max: FONT_LEVEL_MAX, now: level(), text: fontLevelText(level()) }}
      accessibilityActions={[{ name: "increment" }, { name: "decrement" }]}
      onAccessibilityAction={({ actionName }) => {
        if (actionName === "increment") step(1);
        else if (actionName === "decrement") step(-1);
      }}
      onFocus={() => focused.set(true)}
      onBlur={() => focused.set(false)}
      // A press makes it a stop of the keyboard focus, as nsh/base's slider; the pan takes the press itself.
      onPress={() => {}}
      onLayout={({ bounds }) => {
        width = bounds.size.width;
      }}
      class={`group h-[38px] ${FADER_BOX_CLASS} ${FADER_HOVER_CLASS} focus-visible:ring-2 focus-visible:ring-ring`}
      testID="font-size-slider"
      {...pan.panHandlers}
    >
      {/* The shared fader's face: the bar fills to the level's column, and reads the level out. */}
      <View class="absolute inset-0" style={{ pointerEvents: "none" }} testID={`font-size-slider-${focused() ? "focused" : "idle"}`}>
        <FaderFace
          fraction={level() / COUNT}
          // Past the middle the name moves onto the fill, at the bar's start: the handle never runs under it.
          readoutAt={level() / COUNT > 0.5 ? "start" : "end"}
          fillTestID={`font-size-thumb-${level()}`}
          readoutTestID="font-size-value"
          // The level's name alone: short enough to stay clear of the handle (a screen reader hears the
          // whole of it, "2 of 5 — Standard (default)", as the slider's value).
          readout={<Text class="text-sm text-(--text-sm) font-medium text-foreground">{levelName(level())}</Text>}
        />
      </View>
    </View>
  );
}

/**
 * The sample: a short exchange as the chat shows one, a sent message in its bubble (userBubble.ts)
 * and the reply's text under it.
 */
function FontSizeSample() {
  return (
    <View class={`gap-2.5 ${CARD_CORNERS} border border-line-faint bg-paper p-3`} testID="font-size-sample">
      <View class={`self-end ${BUBBLE_CLASS}`} testID="font-size-sample-bubble">
        <View class="px-3.5 pb-[11px] pt-2.5">
          <Text class="text-base text-(--text-base) leading-(--leading-28-5) text-foreground">{t("settings_font_size_sample_message")}</Text>
        </View>
      </View>
      <Text class="text-base text-(--text-base) leading-(--leading-27-2) text-foreground">{t("settings_font_size_sample_text")}</Text>
    </View>
  );
}

/** The fader, which reads its level out itself, over the sample (Setup's appearance step). */
export function FontSizeControl() {
  return (
    <View class="gap-2" testID="font-size">
      <FontSizeSlider label={t("settings_font_size_title")} />
      <FontSizeSample />
    </View>
  );
}

/**
 * Settings › General's Font size row, under the theme's: the fader at the row's right, in the
 * Language row's column (settingControlBox: 260pt on a desktop, under the title on phones), and
 * the sample under the row.
 */
export function FontSizeSetting() {
  // Found by the settings search under "Font size", and ringed when it leads here.
  const reveal = useRevealRow(() => t("settings_font_size_title"));
  return (
    <View
      ref={reveal.ref}
      style={reveal.style()}
      class={`gap-3 rounded-(--radius) border-t border-line-soft py-3 ${reveal.ringed() ? "ring-2 ring-blue" : ""}`}
      testID="settings-font-size"
    >
      <View class={isMobile() ? "gap-4" : "flex-row items-center gap-4"}>
        <View class="min-w-0 flex-1 gap-1">
          <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("settings_font_size_title")}</Text>
          <Text class="text-xs text-(--text-xs) leading-(--leading-20-3) text-muted-foreground">{t("settings_font_size_hint")}</Text>
        </View>
        <View class={settingControlBox()}>
          <FontSizeSlider label={t("settings_font_size_title")} />
        </View>
      </View>
      <FontSizeSample />
    </View>
  );
}

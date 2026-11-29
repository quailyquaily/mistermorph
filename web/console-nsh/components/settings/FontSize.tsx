// The interface's font size: five levels on one slider, with the level's name read out beside it
// and a short sample of text. Settings › General and Setup's appearance step show the same control.
// A change shows at once, everywhere, this control included, and is kept on this device
// (lib/stores/fontSizeStore.js).
import { cleanup, effect, keymap, PanResponder, signal, Text, untracked, View, type ViewRef } from "nsh";
import { translate } from "../../lib/core/context.js";
import { DEFAULT_FONT_LEVEL, FONT_LEVEL_MAX, FONT_LEVEL_MIN, FONT_LEVELS } from "../../lib/core/typography.js";
import { fontSizeState, textScale } from "../../lib/stores/index.js";
import { useRevealRow } from "../settings-page/reveal";
import { CARD_CORNERS, CONTROL_CORNERS } from "../corners";
import { fontSizeAt } from "./fontSizeTrack";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

const COUNT = FONT_LEVELS.length;
/** A stop's column needs this much room for its name, at the standard size; narrower, only the ends are named. */
const NAME_ROOM = 88;

const levelName = (level: number) => t(FONT_LEVELS[level - 1].nameKey);
/** "2 of 5 — Standard (default)": what the control reads out, to the eye and to a screen reader. */
export const fontLevelText = (level: number) =>
  t(level === DEFAULT_FONT_LEVEL ? "settings_font_size_value_default" : "settings_font_size_value", { level, name: levelName(level) });

/**
 * The slider. nsh/base's Slider says a bare number to screen readers; this one says the level's
 * name, so it is the console's own: one view that is the slider for the pointer, the keyboard
 * (arrows by one level, Home and End to the ends) and assistive technology (an adjustable with its
 * value, and increment and decrement actions). Its five stops are the middles of five equal
 * columns, so a press anywhere in a column is that level.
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
  /** A stop's middle along the track. */
  const middle = (index: number) => `${((index + 0.5) * 100) / COUNT}%` as const;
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
      class={`group h-12 justify-center ${CONTROL_CORNERS} focus-visible:ring-2 focus-visible:ring-ring`}
      testID="font-size-slider"
      {...pan.panHandlers}
    >
      <View class="absolute inset-0" style={{ pointerEvents: "none" }} accessibilityElementsHidden testID={`font-size-slider-${focused() ? "focused" : "idle"}`}>
        <View class="absolute h-1 rounded-full bg-line" style={{ left: middle(0), right: middle(0), top: "50%", marginTop: -2 }} />
        <View
          class="absolute h-1 rounded-full bg-blue"
          style={{ left: middle(0), width: `${((level() - 1) * 100) / COUNT}%`, top: "50%", marginTop: -2 }}
        />
        <Each of={FONT_LEVELS}>
          {(item, index) => (
            <View
              class={`absolute size-2.5 rounded-full border ${item().level <= level() ? "border-blue bg-blue" : "border-muted-foreground bg-card"}`}
              style={{ left: middle(index()), top: "50%", marginLeft: -5, marginTop: -5 }}
            />
          )}
        </Each>
        <View
          class="absolute size-6 rounded-full border-2 border-blue bg-card shadow-sm group-hover:border-ink group-active:border-ink"
          style={{ left: middle(level() - 1), top: "50%", marginLeft: -12, marginTop: -12 }}
          testID={`font-size-thumb-${level()}`}
        />
      </View>
    </View>
  );
}

/** The slider with its value over it, its names under it and a sample of text. */
export function FontSizeControl() {
  const width = signal(0);
  const named = () => width() / COUNT >= NAME_ROOM * Math.max(1, textScale());
  return (
    <View class="gap-2" testID="font-size">
      <View accessibilityElementsHidden testID="font-size-value">
        <Text class="text-sm text-(--text-sm) font-medium text-foreground">{fontLevelText(fontSizeState.level)}</Text>
      </View>
      <View onLayout={({ bounds }) => width.set(bounds.size.width)}>
        <FontSizeSlider label={t("settings_font_size_title")} />
        {/* The names are the slider's own value to a screen reader. */}
        <View accessibilityElementsHidden importantForAccessibility="no-hide-descendants" testID={`font-size-names-${named() ? "all" : "ends"}`}>
          <View class="flex-row">
            <Each of={FONT_LEVELS}>
              {(item) => (
                <View class="min-w-0 flex-1 basis-0 items-center px-0.5">
                  <Text
                    class={`text-center text-xs text-(--text-xs) ${item().level === fontSizeState.level ? "font-semibold text-foreground" : "text-muted-foreground"}`}
                  >
                    {named() ? levelName(item().level) : String(item().level)}
                  </Text>
                </View>
              )}
            </Each>
          </View>
          <If when={!named()}>
            <View class="flex-row justify-between gap-3">
              <Text class="text-xs text-(--text-xs) text-muted-foreground">{levelName(FONT_LEVEL_MIN)}</Text>
              <Text class="text-right text-xs text-(--text-xs) text-muted-foreground">{levelName(FONT_LEVEL_MAX)}</Text>
            </View>
          </If>
        </View>
      </View>
      <View class={`gap-1 ${CARD_CORNERS} border border-line-faint bg-paper p-3`} testID="font-size-sample">
        <Text class="text-base text-(--text-base) leading-(--leading-27-2) text-foreground">{t("settings_font_size_sample_text")}</Text>
        <Text class="text-sm text-(--text-sm) font-medium text-foreground">{t("settings_font_size_sample_label")}</Text>
        <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("settings_font_size_sample_note")}</Text>
      </View>
    </View>
  );
}

/** Settings › General's Font size row, under the theme's. */
export function FontSizeSetting() {
  // Found by the settings search under "Font size", and ringed when it leads here.
  const reveal = useRevealRow(() => t("settings_font_size_title"));
  return (
    <View
      ref={reveal.ref}
      style={reveal.style()}
      class={`gap-2 rounded-(--radius) border-t border-line-soft py-3 ${reveal.ringed() ? "ring-2 ring-blue" : ""}`}
      testID="settings-font-size"
    >
      <View class="gap-1">
        <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("settings_font_size_title")}</Text>
        <Text class="text-xs text-(--text-xs) leading-(--leading-20-3) text-muted-foreground">{t("settings_font_size_hint")}</Text>
      </View>
      <FontSizeControl />
    </View>
  );
}

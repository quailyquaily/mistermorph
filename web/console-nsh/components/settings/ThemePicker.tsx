// The console's theme, in Settings › General: one quiet row (the Theme label, the current theme's
// name, its line and its picture) that opens the Themes dialog as a whole, and the dialog, with
// every theme's picture, grouped by light and dark, the current one outlined and ticked, in a grid
// of two columns on phones and three on desktops (lib/layout.ts `isMobile`).
// Setup's appearance step shows the same row as a field under its label (`field`).
// Choosing a theme shows it at once and keeps it on this device (lib/stores/themeStore.js).
import { signal, Text, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { translate } from "../../lib/core/context.js";
import { THEMES, themeOf, themePreview } from "../../lib/core/themes.js";
import { textScale, themeState } from "../../lib/stores/index.js";
import { NARROW_PHONE } from "../../lib/layout";
import { isMobile } from "../../lib/shell";
import { ART_HEIGHT, ART_WIDTH } from "../chat/ChatModeMenu";
import { Icon, Modal } from "../ui";
import { CARD_CORNERS } from "../corners";
import { useRevealRow } from "../settings-page/reveal";
import { createPartProbe, type PartLayoutListener } from "../shared/partProbe";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

type Theme = (typeof THEMES)[number];

/** A preview's width over its height (the old fixed 220 × 124 picture). */
const PREVIEW_RATIO = 220 / 124;

/**
 * A small picture of a theme, drawn only from its own colours whatever theme the console shows:
 * its main navigation with the current row, the ground, a sent bubble, a reply and the composer
 * with its button. With `width` and `height` it has that size; without, it fills its parent's
 * width at the preview's proportions.
 */
export function ThemePreview(props: { theme: Theme; width?: number; height?: number; testID?: string }) {
  const c = () => themePreview(props.theme);
  const pct = (share: number) => `${Math.round(share * 1000) / 10}%` as const;
  const bar = (left: number, top: number, width: number, color: string, height = 3) => (
    <View class="absolute rounded-[1px]" style={{ left: pct(left), top: pct(top), width: pct(width), height, backgroundColor: color }} />
  );
  const box = (left: number, top: number, width: number, height: number) => ({ left: pct(left), top: pct(top), width: pct(width), height: pct(height) });
  return (
    <View
      class={`relative overflow-hidden rounded-[4px] border ${props.width ? "" : "self-stretch"}`}
      style={{
        ...(props.width ? { width: props.width, height: props.height ?? Math.round(props.width / PREVIEW_RATIO) } : { aspectRatio: PREVIEW_RATIO }),
        backgroundColor: c().ground,
        borderColor: c().line,
      }}
      accessibilityElementsHidden
      testID={props.testID}
    >
      <View class="absolute bottom-0 left-0 top-0" style={{ width: pct(0.3), backgroundColor: c().nav }} />
      {bar(0.07, 0.1, 0.14, c().mark, 4)}
      <View class="absolute rounded-[2px]" style={{ ...box(0.04, 0.3, 0.22, 0.12), backgroundColor: c().navSelection }} />
      {bar(0.07, 0.345, 0.12, c().navText)}
      {bar(0.07, 0.52, 0.15, c().navMuted)}
      {bar(0.07, 0.63, 0.11, c().navMuted)}
      {bar(0.07, 0.74, 0.13, c().navMuted)}
      <View class="absolute rounded-[2px]" style={{ ...box(0.63, 0.1, 0.3, 0.15), backgroundColor: c().bubble }} />
      {bar(0.36, 0.36, 0.13, c().accent)}
      {bar(0.36, 0.46, 0.52, c().ink, 4)}
      {bar(0.36, 0.56, 0.44, c().muted, 4)}
      <View class="absolute rounded-[2px] border" style={{ ...box(0.36, 0.76, 0.57, 0.16), backgroundColor: c().panel, borderColor: c().line }} />
      <View class="absolute rounded-[2px]" style={{ ...box(0.83, 0.795, 0.08, 0.09), backgroundColor: c().primary }} />
    </View>
  );
}

const schemeLabel = (theme: Theme) => t(theme.scheme === "dark" ? "settings_theme_dark" : "settings_theme_light");

/** One theme's card in the dialog: its picture, name and line, ticked while it is the current one. */
function ThemeCard(props: { theme: Theme; onPartLayout?: PartLayoutListener }) {
  const current = () => themeState.theme === props.theme.id;
  const probe = createPartProbe(() => props.onPartLayout);
  return (
    <View class="min-w-0" {...probe.probe(() => `card:${props.theme.id}`)}>
      <BaseButton
        selected={current()}
        onPress={() => themeState.setTheme(props.theme.id)}
        accessibilityLabel={`${props.theme.name}, ${schemeLabel(props.theme)}`}
        testID={`settings-theme-${props.theme.id}`}
        class={`flex-1 gap-2.5 ${CARD_CORNERS} border p-2.5 pb-3 hover:bg-hover active:bg-selection ${
          current() ? "border-blue bg-selection" : "border-line-faint bg-card"
        }`}
      >
        <ThemePreview theme={props.theme} />
        <View class="flex-row items-start gap-2 px-0.5">
          <View class="min-w-0 flex-1 gap-0.5" {...probe.probe(() => `copy:${props.theme.id}`)}>
            <Text class="text-sm text-(--text-sm) font-semibold text-foreground">{props.theme.name}</Text>
            <Text class="text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground">{t(props.theme.summaryKey)}</Text>
          </View>
          <If when={current()}>
            <View class="size-5 shrink-0 items-center justify-center rounded-full bg-primary" testID="settings-theme-current">
              <Icon name="PhCheck" size={12} color="primary-foreground" />
            </View>
          </If>
        </View>
      </BaseButton>
    </View>
  );
}

/** The grid's columns. Enlarged text on a narrow phone takes one: half its width cuts names in two. */
function gridColumns() {
  if (!isMobile()) return "grid-cols-3";
  return windowSize().width < NARROW_PHONE * textScale() && textScale() > 1 ? "grid-cols-1" : "grid-cols-2";
}

/**
 * Every theme (the Themes dialog's): light ones first, then dark
 * ones, each group a grid of two equal columns on phones and three on desktops; a short last row
 * starts at the left, its cards as wide as the others. `themes` and `onPartLayout` are for tests
 * (another list of themes; where the
 * grids and cards lie on the page: `group:<scheme>`, `card:<id>`, `copy:<id>`).
 */
export function ThemeGroups(props: { themes?: readonly Theme[]; onPartLayout?: PartLayoutListener }) {
  const groups = () =>
    (["light", "dark"] as const)
      .map((scheme) => ({ scheme, themes: (props.themes ?? THEMES).filter((theme) => theme.scheme === scheme) }))
      .filter((group) => group.themes.length > 0);
  const probe = createPartProbe(() => props.onPartLayout);
  return (
    <View class="gap-4">
      <Each of={groups()} key={(group) => group.scheme}>
        {(group) => (
          <View class="gap-2" testID={`settings-themes-${group().scheme}`}>
            <Text class="font-mono text-xs text-(--text-xs) uppercase text-muted-foreground">
              {`${t(group().scheme === "dark" ? "settings_theme_dark" : "settings_theme_light")} · ${group().themes.length}`}
            </Text>
            <View class={`grid gap-3 ${gridColumns()}`} {...probe.probe(() => `group:${group().scheme}`)}>
              <Each of={group().themes} key={(theme) => theme.id}>
                {(theme) => <ThemeCard theme={theme()} onPartLayout={props.onPartLayout} />}
              </Each>
            </View>
          </View>
        )}
      </Each>
    </View>
  );
}

/** The Themes dialog: the themes, opened from Settings' row. */
function ThemesDialog(props: {
  open: boolean;
  onClose: () => void;
  themes?: readonly Theme[];
  onPartLayout?: PartLayoutListener;
}) {
  return (
    <Modal open={props.open} onClose={props.onClose} title={t("settings_themes_title")} size="lg" testID="settings-themes">
      <ThemeGroups themes={props.themes} onPartLayout={props.onPartLayout} />
    </Modal>
  );
}

/**
 * Settings › General's Theme row: the Theme label with the current theme's name, line and picture,
 * one button as a whole that opens the Themes dialog. The dialog sits beside the button, not in it,
 * so its cards are no controls inside another; closing it gives the focus back to the row.
 */
export function ThemeSetting(props: {
  themes?: readonly Theme[];
  onPartLayout?: PartLayoutListener;
  /** Setup's appearance step: a field under its own label, so a bordered box with no Theme label in it. */
  field?: boolean;
}) {
  const open = signal(false);
  const theme = () => themeOf(themeState.theme);
  // Found by the settings search under "Theme", and ringed when it leads here.
  const reveal = useRevealRow(() => t("settings_theme_title"));
  return (
    <View
      ref={reveal.ref}
      style={reveal.style()}
      class={`rounded-(--radius) ${props.field ? "" : "border-t border-line-soft"} ${reveal.ringed() ? "ring-2 ring-blue" : ""}`}
      testID="settings-theme"
    >
      <BaseButton
        onPress={() => open.set(true)}
        accessibilityLabel={`${t("settings_theme_title")}, ${theme().name}`}
        testID="settings-theme-row"
        class={`flex-row items-center gap-4 transition-colors duration-120 active:bg-selection ${
          props.field
            ? `${CARD_CORNERS} border border-line-faint bg-card py-3 pl-4 pr-3 hover:bg-hover-soft focus-visible:bg-hover-soft`
            : "-mx-2 rounded-(--radius) px-2 py-3 hover:bg-hover focus-visible:bg-hover"
        }`}
      >
        <View class="min-w-0 flex-1 gap-1">
          <If when={!props.field}>
            <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground" testID="settings-theme-label">
              {t("settings_theme_title")}
            </Text>
          </If>
          <Text class={props.field ? "text-sm text-(--text-sm) font-semibold text-foreground" : "text-(--text-13) leading-(--leading-17) text-foreground"} testID="settings-theme-name">
            {theme().name}
          </Text>
          <Text class="text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground">{t(theme().summaryKey)}</Text>
        </View>
        <View class="shrink-0 flex-row items-center gap-3" testID="settings-theme-trailing">
          {/* As wide as the Chat mode row's drawing above it, so the two pictures line up. */}
          <ThemePreview theme={theme()} width={ART_WIDTH} height={ART_HEIGHT} testID="settings-theme-preview" />
          <Icon name="PhCaretRight" size={14} color="muted-foreground" />
        </View>
      </BaseButton>
      <ThemesDialog open={open()} onClose={() => open.set(false)} themes={props.themes} onPartLayout={props.onPartLayout} />
    </View>
  );
}

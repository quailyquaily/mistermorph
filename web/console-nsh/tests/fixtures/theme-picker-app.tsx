// A test entry for tests/theme-picker-grid.test.tsx: Settings › General's real Theme row on its
// own (components/settings/ThemePicker.tsx), a plain button before it (a Tab stop to start from),
// the Themes dialog it opens, and, after "many", a longer list of themes with long names and short
// last rows ("only-light": a list with no dark theme). Where the dialog's groups, cards and card
// texts lie on the page (`onPartLayout`) is read out beside it as JSON.
import { mount, signal, Text, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { localeState } from "../../lib/core/context.js";
import { THEMES } from "../../lib/core/themes.js";
import { boot } from "../../lib/platform";
import { themeState } from "../../lib/stores/index.js";
import type { PartFrame } from "../../components/shared/partProbe";
import { ThemeSetting } from "../../components/settings/ThemePicker";

type Theme = (typeof THEMES)[number];

const LONG = [
  "Aojashin with a very long name that cannot fit on one line of a card",
  "S.P.Q.R.",
  "Supercalifragilisticexpialidociousthemenamewithoutanyspaces",
  "Paper",
  "A theme",
  "Another theme with a fairly long name",
  "Last light",
];

/** Seven light themes and five dark ones: short last rows in two and in three columns. */
const REAL = { light: THEMES.filter((theme) => theme.scheme === "light"), dark: THEMES.filter((theme) => theme.scheme === "dark") };
const MANY: Theme[] = [
  ...LONG.map((name, index) => ({ ...REAL.light[index % 2], id: `light${index + 1}`, name })),
  ...Array.from({ length: 5 }, (_, index) => ({ ...REAL.dark[index % 2], id: `dark${index + 1}`, name: `Dark ${index + 1}` })),
] as Theme[];

const frames = signal<Record<string, PartFrame>>({});
const list = signal<Theme[] | undefined>(undefined);
const before = signal(0);

function FixtureApp() {
  return (
    <View class="flex-1 bg-paper px-4 pt-4">
      <BaseButton onPress={() => before.update((n) => n + 1)} accessibilityLabel="Before" testID="before" class="h-8 self-start px-2">
        <Text class="text-sm text-foreground">{`before=${before()}`}</Text>
      </BaseButton>
      <ThemeSetting themes={list()} onPartLayout={(name, frame) => frames.update((all) => ({ ...all, [name]: frame }))} />
      <BaseButton onPress={() => list.set(MANY)} accessibilityLabel="Many" testID="use-many" class="h-8 self-start px-2">
        <Text class="text-sm text-foreground">many</Text>
      </BaseButton>
      <BaseButton onPress={() => list.set(THEMES.filter((theme) => theme.scheme === "light"))} accessibilityLabel="Only light" testID="use-light" class="h-8 self-start px-2">
        <Text class="text-sm text-foreground">only-light</Text>
      </BaseButton>
      <Text testID="frames">{JSON.stringify(frames())}</Text>
      <Text testID="current">{`theme=${themeState.theme}`}</Text>
    </View>
  );
}

async function start() {
  await boot();
  localeState.hydrateLanguage();
  themeState.hydrateTheme();
  mount(FixtureApp);
}

void start();

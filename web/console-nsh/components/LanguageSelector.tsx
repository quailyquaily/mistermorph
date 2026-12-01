// The language menu (the Vue console's AppLanguageSelector): one row for each language.
import { Text, View } from "nsh";
import { localeState } from "../lib/stores/index.js";
import { DropdownMenu, Icon } from "./ui";
import { cornersClass, fittingRadius, RADIUS } from "./corners";

/** The trigger is a 24pt button: the controls' corners, cut to the radius whose curve fits it. */
const TRIGGER_CORNERS = cornersClass(fittingRadius(RADIUS.control, 24));

/** Every language the console has (lib/i18n), with its own name. */
export const LANGUAGES = [
  { value: "en", label: "English" },
  { value: "zh", label: "中文" },
  { value: "zh-tw", label: "繁體中文（台灣）" },
  { value: "ja", label: "日本語" },
  { value: "es", label: "Español" },
  { value: "ko", label: "한국어" },
  { value: "fr", label: "Français" },
];

export function LanguageSelector(props: { class?: string }) {
  const current = () => LANGUAGES.find((item) => item.value === localeState.lang) ?? LANGUAGES[0];
  return (
    <DropdownMenu
      align="center"
      testID="language-menu"
      trigger={
        <View role="button" accessibilityLabel={current().label} class={`flex-row items-center gap-1.5 ${TRIGGER_CORNERS} px-2 py-1 hover:bg-hover ${props.class ?? ""}`}>
          <Icon name="PhGlobe" size={14} color="muted-foreground" />
          <Text class="text-xs text-(--text-xs) text-subtle">{current().label}</Text>
        </View>
      }
      items={LANGUAGES.map((item) => ({
        id: item.value,
        label: item.label,
        checked: item.value === localeState.lang,
        onSelect: () => localeState.setLanguage(item.value),
      }))}
    />
  );
}

// A plugin's mark in the navigation (the sidebar's Plugins group and its rail, the phone's Plugins
// sheet and slot): its logo (PluginLogo), and until that shows, or for a plugin that ships none,
// its monogram: the first letter or digit of its title, in capitals, on the logos' rounded-square
// plate. Several plugins without a logo are then told apart at a glance, which a puzzle piece each
// never were. A title with neither a letter nor a digit keeps the puzzle piece, on the same plate.
import { Text, View } from "nsh";
import { cornersClass, fittingRadius, RADIUS } from "../corners";
import { Icon } from "../ui";
import { PluginLogo } from "./PluginLogo";

/** The monogram of `title`: its first letter or digit, in capitals; "" when it has neither. */
export function pluginMonogram(title: string): string {
  for (const char of String(title || "")) {
    if (/^[\p{L}\p{N}]/u.test(char)) return char.toUpperCase();
  }
  return "";
}

/** The plate a plugin without a logo shows: `size` points a side. */
export function PluginMonogram(props: { title: string; size: number; testID?: string }) {
  const letter = () => pluginMonogram(props.title);
  return (
    <View
      accessibilityElementsHidden
      testID={props.testID}
      class={`items-center justify-center overflow-hidden border border-line bg-logo ${cornersClass(fittingRadius(RADIUS.control, props.size))}`}
      style={{ width: props.size, height: props.size }}
    >
      <If when={letter()} else={<Icon name="PhPuzzlePiece" size={Math.max(10, Math.round(props.size * 0.6))} color="logo-foreground" />}>
        <Text
          class={`font-mono font-semibold text-logo-foreground ${props.size >= 20 ? "text-(--text-11) leading-(--leading-14)" : "text-(--text-10) leading-(--leading-12)"}`}
          style={{ numberOfLines: 1 }}
        >
          {letter()}
        </Text>
      </If>
    </View>
  );
}

/**
 * The mark of the navigation's plugin `name` titled `title`, `size` points a side. Its parts' test
 * ids: `<testID>` the mark, `<testID>-image` the logo once fetched, `<testID>-monogram` the plate.
 */
export function PluginNavLogo(props: {
  endpointRef: string;
  name?: string;
  title: string;
  logoHash?: string;
  size: number;
  class?: string;
  testID?: string;
}) {
  return (
    <PluginLogo
      endpointRef={props.endpointRef}
      name={props.name}
      logoHash={props.logoHash}
      size={props.size}
      class={props.class}
      testID={props.testID}
      fallback={<PluginMonogram title={props.title} size={props.size} testID={props.testID ? `${props.testID}-monogram` : undefined} />}
    />
  );
}

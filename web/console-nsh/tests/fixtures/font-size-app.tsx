// The font size control with lines of text whose heights it reports: one text in an explicit line
// height, one in its named size's own, and a multiline field (tests/web/font-size.test.tsx). It
// also reports the fader's width and that of its value's text, laid out again beside it in the same
// type (`fader=`: tests/font-size.test.tsx places the fill's handle and the value from them).
import { mount, signal, Text, View } from "nsh";
import { Input } from "nsh/base";
import { FontSizeControl, fontLevelName } from "../../components/settings/FontSize";
import { fontSizeState } from "../../lib/stores/index.js";

const heights = signal<Record<string, number>>({});
const measured = (name: string) => ({
  onLayout: ({ bounds }: { bounds: { size: { height: number } } }) => heights.update((all) => ({ ...all, [name]: bounds.size.height })),
});
const draft = signal("a draft");
const fader = signal<{ bar?: number; value?: number; level?: number }>({});

mount(() => (
  <View class="flex-1 gap-2 bg-paper p-4">
    <View onLayout={({ bounds }) => fader.update((all) => ({ ...all, bar: bounds.size.width }))}>
      <FontSizeControl />
    </View>
    {/* The value's text as the fader draws it (FontSize.tsx `font-size-value`), measured. */}
    <View class="items-start">
      <Text
        class="text-sm text-(--text-sm) font-medium text-foreground"
        onLayout={({ bounds }) => fader.update((all) => ({ ...all, value: bounds.size.width, level: fontSizeState.level }))}
        testID="value-twin"
      >
        {fontLevelName(fontSizeState.level)}
      </Text>
    </View>
    <View class="items-start">
      <Text class="text-base text-(--text-base) leading-(--leading-27-2) text-foreground" {...measured("reading")}>
        {"one\ntwo\nthree\nfour\nfive"}
      </Text>
      <Text class="text-sm text-(--text-sm) text-foreground" {...measured("label")}>
        {"one\ntwo\nthree\nfour\nfive"}
      </Text>
    </View>
    <Input
      value={draft()}
      onChange={({ value }) => draft.set(value)}
      class="rounded border border-input px-2 py-1 text-sm text-(--text-sm) text-foreground"
      testID="draft"
    />
    <Text class="text-foreground">{`heights=${JSON.stringify(heights())}`}</Text>
    <Text class="text-foreground">{`fader=${JSON.stringify(fader())}`}</Text>
  </View>
));

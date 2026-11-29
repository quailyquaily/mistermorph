// The font size control with lines of text whose heights it reports: one text in an explicit line
// height, one in its named size's own, and a multiline field (tests/web/font-size.test.tsx).
import { mount, signal, Text, View } from "nsh";
import { Input } from "nsh/base";
import { FontSizeControl } from "../../components/settings/FontSize";

const heights = signal<Record<string, number>>({});
const measured = (name: string) => ({
  onLayout: ({ bounds }: { bounds: { size: { height: number } } }) => heights.update((all) => ({ ...all, [name]: bounds.size.height })),
});
const draft = signal("a draft");

mount(() => (
  <View class="flex-1 gap-2 bg-paper p-4">
    <FontSizeControl />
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
  </View>
));

// A test entry for tests/usable-image.test.tsx: one image followed as a profile image follows it
// (components/shared/usableImage.tsx), its source changed and its events sent by buttons, since
// headless runs load no image.
import { mount, signal, Text, View } from "nsh";
import { Button } from "nsh/base";
import { createImageUse } from "../../components/shared/usableImage";

const source = signal("https://a.test/a.png");
const scope = signal("one");
const log = signal<string[]>([]);
const note = (text: string) => log.update((lines) => [...lines, text]);
/** Every turn there was, by its order. */
const turns: any[] = [];

function Follower() {
  const image = createImageUse(() => source(), {
    scope,
    onFailed: (src) => note(`failed ${src}`),
    onUsable: (at) => note(`usable ${at.src}`),
  });
  const turn = () => {
    const now = image.attempt();
    if (now && !turns.includes(now)) turns.push(now);
    return now;
  };
  const buttons: Record<string, () => void> = {
    "load-first": () => image.loaded(turns[0], { width: 12, height: 8 }),
    "load-last": () => image.loaded(turns.at(-1), { width: 12, height: 8 }),
    "zero-last": () => image.loaded(turns.at(-1), { width: 0, height: 0 }),
    "flat-last": () => image.loaded(turns.at(-1), { width: 12, height: 0 }),
    "unsized-last": () => image.loaded(turns.at(-1), undefined),
    "fail-first": () => image.failed(turns[0]),
    "fail-last": () => image.failed(turns.at(-1)),
  };
  return (
    <View class="gap-2">
      <Text testID="state">{`${image.usable()?.src ?? "default"} | ${turn()?.src ?? "no view"}`}</Text>
      <Each of={Object.keys(buttons)} key={(id) => id}>
        {(id) => (
          <Button testID={id()} onPress={() => buttons[id()]()}>
            <Text>{id()}</Text>
          </Button>
        )}
      </Each>
    </View>
  );
}

const SOURCES: Record<string, () => void> = {
  a: () => source.set("https://a.test/a.png"),
  b: () => source.set("https://a.test/b.png"),
  none: () => source.set("  "),
  "scope-two": () => scope.set("two"),
};

mount(() => (
  <View class="flex-1 gap-2 p-3">
    <Follower />
    <Each of={Object.keys(SOURCES)} key={(id) => id}>
      {(id) => (
        <Button testID={id()} onPress={() => SOURCES[id()]()}>
          <Text>{id()}</Text>
        </Button>
      )}
    </Each>
    <Text testID="log">{log().join(", ") || "nothing"}</Text>
  </View>
));

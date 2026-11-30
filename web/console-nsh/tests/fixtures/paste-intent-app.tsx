// A test entry for tests/paste-intent-dialog.test.tsx: the question a pasted path asks
// (components/chat/PasteIntentDialog.tsx) for a file, an image, a directory and a directory that
// cannot be had, over a field; the answers and where the cards lie (`onPartLayout`) are read out
// beside it. `dark` shows the dark theme.
import { mount, signal, Text, View, type InputRef } from "nsh";
import { Input } from "nsh/base";
import { PasteIntentDialog, type PasteQuestion } from "../../components/chat/PasteIntentDialog";
import type { PartFrame } from "../../components/shared/partProbe";
import { localeState } from "../../lib/core/context.js";
import { THEMES } from "../../lib/core/themes.js";
import { boot } from "../../lib/platform";
import { themeState } from "../../lib/stores/index.js";

const question = signal<PasteQuestion | null>(null);
const answers = signal<string[]>([]);
const closed = signal(0);
const reason = signal("");
const value = signal("draft");
const frames = signal<Record<string, PartFrame>>({});
let field: InputRef | undefined;

const ask = (kind: "file" | "directory", name: string, image = false) => {
  frames.set({});
  question.set({ choice: { kind, name, image, path: `/home/me/projects/${name}` }, unavailable: () => reason() });
};
const steps: Record<string, () => void> = {
  file: () => ask("file", "report final 文.pdf"),
  image: () => ask("file", "a-screenshot-with-a-very-long-name-that-cannot-fit-on-one-line-of-a-card-2026-11-30.png", true),
  directory: () => ask("directory", "mistermorph"),
  refuse: () => reason.set("Atlas runs on another machine and cannot work in a folder of this computer. Use Attach Workspace to choose a folder on its machine."),
  dark: () => themeState.setTheme(THEMES.find((theme) => theme.scheme === "dark")!.id),
};

function FixtureApp() {
  return (
    <View class="flex-1 gap-2 bg-paper px-4 pt-4">
      <View class="flex-row flex-wrap gap-3">
        {Object.entries(steps).map(([name, step]) => (
          <View testID={`do-${name}`} onPress={step}>
            <Text class="text-sm text-foreground">{name}</Text>
          </View>
        ))}
      </View>
      <Input ref={field} value={value()} onChange={({ value: next }) => value.set(next)} testID="field" class="h-9 text-foreground" />
      <Text testID="answers">{`answers=${JSON.stringify(answers())} closed=${closed()}`}</Text>
      <Text testID="frames">{JSON.stringify(frames())}</Text>
      <PasteIntentDialog
        question={question()}
        onAnswer={(answer) => {
          question.set(null);
          answers.update((all) => [...all, answer]);
        }}
        onClosed={() => {
          closed.update((n) => n + 1);
          field?.focus();
        }}
        onPartLayout={(name, frame) => frames.update((all) => ({ ...all, [name]: frame }))}
      />
    </View>
  );
}

void boot().then(() => {
  localeState.hydrateLanguage();
  mount(FixtureApp);
});

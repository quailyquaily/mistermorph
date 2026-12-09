// A test entry for tests/confirm-rows.test.tsx: `confirm()` with rows under its sentence (a skill
// page's arguments, as PluginCanvasView passes them), opened by a button each, with `ConfirmHost`
// drawing it; `id:enlarge` turns the text up to the largest size, `id:dark` shows the dark theme,
// and the last answer is read out.
import { mount, signal, Text, View } from "nsh";
// The Console's own faces (App.tsx), so a browser draws the rows as the Console does.
import "../../assets/fonts/ibm-plex-sans-latin-400-normal.woff2";
import "../../assets/fonts/ibm-plex-sans-latin-500-normal.woff2";
import "../../assets/fonts/ibm-plex-sans-latin-600-normal.woff2";
import "../../assets/fonts/ibm-plex-mono-latin-400-normal.woff2";
import { Button, confirm, ConfirmHost, type ConfirmRow } from "../../components/ui";
import { THEMES } from "../../lib/core/themes.js";
import { fontSizeState, themeState } from "../../lib/stores/index.js";
import { canvasArgRows } from "../../components/plugins/PluginCanvasView";

const SENTENCE = "This plugin's page asks to run one of its actions.";
const NOTE = "Ship only what the review still holds for, and leave the Android build for the next run.";

const CASES: Record<string, { title: string; rows?: ConfirmRow[] }> = {
  one: { title: "Run “build”?", rows: canvasArgRows({ repo: "legiod/legiod" }) },
  several: {
    title: "Run “ship”?",
    rows: canvasArgRows({ repo: "legiod/legiod", items: ["FT265", "FT266"], note: NOTE, options: { tag: true, push: false } }),
  },
  none: { title: "Run “review”?", rows: canvasArgRows({}) },
  plain: { title: "Delete it?" },
  many: {
    title: "Run “many”?",
    rows: canvasArgRows(Object.fromEntries(Array.from({ length: 16 }, (_, index) => [`arg_${index}`, `value ${index}`]))),
  },
  word: { title: "Run “word”?", rows: canvasArgRows({ token: "x".repeat(300) }) },
};

function App() {
  const answer = signal("none");
  return (
    <View class="gap-2 p-4">
      <Text testID="answer">answer={answer()}</Text>
      {Object.entries(CASES).map(([id, item]) => (
        <Button
          testID={`open-${id}`}
          label={id}
          onPress={() =>
            void confirm({ title: item.title, text: SENTENCE, rows: item.rows, confirmLabel: "Run", cancelLabel: "Cancel" }).then((ok) =>
              answer.set(String(ok)),
            )
          }
        />
      ))}
      <Button testID="enlarge" label="enlarge" onPress={() => fontSizeState.setLevel(5)} />
      <Button testID="dark" label="dark" onPress={() => themeState.setTheme(THEMES.find((theme) => theme.scheme === "dark")!.id)} />
      <ConfirmHost />
    </View>
  );
}

mount(() => <App />);

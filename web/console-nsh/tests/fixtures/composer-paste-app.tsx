// A test entry for tests/chat-image-paste-web.test.tsx: the real ChatComposer with the chat's paste
// handling (components/chat/imagePaste.ts `createComposerPaste`) and a stand-in for the draft's
// attachments. Each attached image is logged as `name|type|size`, each refusal as its words; the
// field's text is shown too. Run headless and in Chrome (`nsh test --target web`), where the test's
// paste is a real ClipboardEvent the page's runtime reads (nsh.js `pasted`).
// The host's part is played here: with the "desktop" button the paths of a paste are asked for in
// `asked`, and answered when "answer" is pressed, with a file for each ("none": with nothing). With
// "hold" (before the field is made: a new composer) the field holds the text of its pastes
// (heldPaste.ts), and a path that is only text is asked about: `question` is its path, answered by
// "take", "text" and "cancel".
import { mount, signal, Text, View } from "nsh";
import { ChatComposer } from "../../components/chat/ChatComposer";
import { createComposerPaste, type PasteAnswer } from "../../components/chat/filePaste";
import type { PastedNames } from "../../lib/platform";

const draft = signal("");
const attached = signal<string[]>([]);
const refusals = signal<string[]>([]);
const asked = signal<string[][]>([]);
const released = signal<string[]>([]);
const desktop = signal(false);
const draftName = signal(1);
const sent = signal(0);
const holds = signal(false);
const question = signal("");
const waiting: ((found: boolean) => void)[] = [];
let answerQuestion: ((answer: PasteAnswer) => void) | null = null;

function answer(value: PasteAnswer) {
  const settle = answerQuestion;
  answerQuestion = null;
  question.set("");
  settle?.(value);
}

const paste = createComposerPaste({
  draft: () => `draft-${draftName()}`,
  endpoint: () => "agent",
  blocked: () => "",
  pathsAvailable: () => desktop(),
  resolve: (entries) => {
    asked.update((all) => [...all, entries]);
    return new Promise<PastedNames>((settle) => {
      waiting.push((found) =>
        settle(
          found
            ? { ok: true, directory: "", files: entries.map((entry) => ({ id: entry, name: entry.split("/").pop() ?? "", size: 4, type: "text/plain", preview: "", head: [1, 2, 3, 4], tail: [1, 2, 3, 4] })) }
            : { ok: false, directories: [] },
        ),
      );
    });
  },
  release: (file) => released.update((all) => [...all, file.id]),
  resolveTimeoutMs: 60_000,
  takeFiles: (files) => attached.update((all) => [...all, ...files.map((file) => `${file.name}|${file.type}|${file.size}`)]),
  choose: (choice, settle) => {
    question.set(choice.path);
    answerQuestion = settle;
    return () => question.set("");
  },
  refuse: (text) => refusals.update((all) => [...all, text]),
  text: (key, values) => `${key}:${values.names ?? ""}:${values.format ?? ""}`,
});

mount(() => (
  <View class="flex-1 bg-paper p-4 gap-2">
    <Text testID="attached">{`attached=${JSON.stringify(attached())}`}</Text>
    <Text testID="refusals">{`refusals=${JSON.stringify(refusals())}`}</Text>
    <Text testID="asked">{`asked=${JSON.stringify(asked())}`}</Text>
    <Text testID="released">{`released=${JSON.stringify(released())}`}</Text>
    <Text testID="draft">{`draft=${JSON.stringify(draft())}`}</Text>
    <Text testID="question">{`question=${JSON.stringify(question())}`}</Text>
    <Text testID="sent">{`sent=${sent()}`}</Text>
    <View class="flex-row gap-4">
      <View testID="desktop" onPress={() => desktop.set(true)}>
        <Text>desktop</Text>
      </View>
      <View testID="hold" onPress={() => holds.set(true)}>
        <Text>hold</Text>
      </View>
      <View testID="answer" onPress={() => waiting.shift()?.(true)}>
        <Text>answer</Text>
      </View>
      <View testID="none" onPress={() => waiting.shift()?.(false)}>
        <Text>none</Text>
      </View>
      <View testID="take" onPress={() => answer("take")}>
        <Text>take</Text>
      </View>
      <View testID="text" onPress={() => answer("text")}>
        <Text>as text</Text>
      </View>
      <View testID="cancel" onPress={() => answer("cancel")}>
        <Text>cancel</Text>
      </View>
      <View testID="next-draft" onPress={() => draftName.update((n) => n + 1)}>
        <Text>next draft</Text>
      </View>
    </View>
    <Each of={[holds()]} key={(each) => String(each)}>
      {(each) => (
        <ChatComposer
          testID="composer"
          value={draft()}
          onChange={(value) => draft.set(value)}
          placeholder="Message"
          onSubmit={() => sent.update((n) => n + 1)}
          holdPasteText={each()}
          onPasteContent={(content, insertion) => void paste(content, insertion)}
        />
      )}
    </Each>
  </View>
));

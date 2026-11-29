// A test entry for tests/chat-image-paste-web.test.tsx: the real ChatComposer with the chat's paste
// handling (components/chat/imagePaste.ts `createComposerPaste`) and a stand-in for the draft's
// attachments. Each attached image is logged as `name|type|size`, each refusal as its words; the
// field's text is shown too. Run headless and in Chrome (`nsh test --target web`), where the test's
// paste is a real ClipboardEvent the page's runtime reads (nsh.js `pasted`).
// The host's part is played here: the paths of `pathsAvailable` (the "desktop" button) are asked for
// in `asked`, and answered when "answer" is pressed, with a file for each.
import { mount, signal, Text, View } from "nsh";
import { ChatComposer } from "../../components/chat/ChatComposer";
import { createComposerPaste } from "../../components/chat/filePaste";
import type { PastedReference } from "../../lib/platform";

const draft = signal("");
const attached = signal<string[]>([]);
const refusals = signal<string[]>([]);
const asked = signal<string[][]>([]);
const released = signal<string[]>([]);
const desktop = signal(false);
const draftName = signal(1);
const sent = signal(0);
const waiting: (() => void)[] = [];

const paste = createComposerPaste({
  draft: () => `draft-${draftName()}`,
  endpoint: () => "agent",
  blocked: () => "",
  pathsAvailable: () => desktop(),
  resolve: (entries) => {
    asked.update((all) => [...all, entries]);
    return new Promise<PastedReference[]>((settle) => {
      waiting.push(() => settle(entries.map((entry) => ({ id: entry, name: entry.split("/").pop() ?? "", size: 4, type: "text/plain", preview: "", head: [1, 2, 3, 4], tail: [1, 2, 3, 4] }))));
    });
  },
  release: (file) => released.update((all) => [...all, file.id]),
  resolveTimeoutMs: 60_000,
  takeFiles: (files) => attached.update((all) => [...all, ...files.map((file) => `${file.name}|${file.type}|${file.size}`)]),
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
    <Text testID="sent">{`sent=${sent()}`}</Text>
    <View class="flex-row gap-4">
      <View testID="desktop" onPress={() => desktop.set(true)}>
        <Text>desktop</Text>
      </View>
      <View testID="answer" onPress={() => waiting.shift()?.()}>
        <Text>answer</Text>
      </View>
      <View testID="next-draft" onPress={() => draftName.update((n) => n + 1)}>
        <Text>next draft</Text>
      </View>
    </View>
    <ChatComposer
      testID="composer"
      value={draft()}
      onChange={(value) => draft.set(value)}
      placeholder="Message"
      onSubmit={() => sent.update((n) => n + 1)}
      onPasteContent={(content) => void paste(content)}
    />
  </View>
));

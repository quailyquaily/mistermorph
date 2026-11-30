// A test entry for tests/web/chat-paste-reads.test.tsx: a field with the composer's paste handling
// (components/chat/filePaste.ts, as ChatComposer and the chat's controller use it) in a page whose
// host is the console's own. An app takes a page's host from its own folder, so
// scripts/make-paste-fixtures.mjs writes the console's host.js beside this file, with reads of files
// that wait for the test (`morph.test.hold`, `morph.test.read`). `told` logs the ids of the pastes the
// page told of as they were made, `came` the ids that came with the pastes.
import { host, mount, signal, Text, View } from "nsh";
import { Input } from "nsh/base";
import { createComposerPaste, pastedContent } from "../../../components/chat/filePaste";
import { boot, onPasteMade } from "../../../lib/platform";

const field = signal("");
const attached = signal<string[]>([]);
const refusals = signal<string[]>([]);
const told = signal<string[]>([]);
const came = signal<string[]>([]);
const state = { draft: 1, endpoint: "a", left: false };

const paste = createComposerPaste({
  draft: () => (state.left ? "" : `draft-${state.draft}`),
  endpoint: () => state.endpoint,
  blocked: () => "",
  pathsAvailable: () => false,
  resolve: async () => ({ ok: false, directories: [] }),
  release: () => {},
  takeFiles: (files, endpoint) => attached.update((all) => [...all, ...files.map((file) => `${endpoint}:${file.name}|${file.type}|${file.size}`)]),
  refuse: (text) => refusals.update((all) => [...all, text]),
  text: (key) => key,
});

const steps: Record<string, () => void> = {
  "next-draft": () => void (state.draft += 1),
  "next-agent": () => void (state.endpoint = "b"),
  "leave-page": () => {
    state.left = true;
    paste.close();
  },
  hold: () => void host.call("morph.test.hold"),
  "read-first": () => void host.call("morph.test.read", { at: 0 }),
  "read-last": () => void host.call("morph.test.read", { at: -1 }),
  "fail-first": () => void host.call("morph.test.read", { at: 0, fail: true }),
};

const shown = { field, attached, refusals, told, came };

void boot().then(() => {
  onPasteMade({
    start: (id) => {
      paste.start(id);
      told.update((all) => [...all, id]);
    },
    end: paste.end,
  });
  mount(() => (
    <View class="flex-1 p-4 gap-2">
      {Object.entries(shown).map(([name, value]) => (
        <Text>{`${name}=${JSON.stringify(value())}`}</Text>
      ))}
      <View class="flex-row gap-4">
        {Object.entries(steps).map(([name, step]) => (
          <View testID={name} onPress={step}>
            <Text>{name}</Text>
          </View>
        ))}
      </View>
      <Input
        testID="field"
        value={field()}
        multiline
        onChange={({ value }) => field.set(value)}
        onPaste={(event) => {
          const content = pastedContent(event);
          if (content.files.length) came.update((all) => [...all, content.id ?? ""]);
          void paste(content);
        }}
      />
    </View>
  ));
});

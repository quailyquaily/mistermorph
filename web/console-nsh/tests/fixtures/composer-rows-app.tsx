// A test entry for tests/chat-composer-rows.test.tsx and tests/web/chat-composer-rows.test.tsx: the
// real ChatComposer, with voice input, a list of profiles and the add menu, the height of its box each
// time it changed and what its controls heard read out as text. `edit` starts and ends an edit.
import { mount, signal, Text, View } from "nsh";
import { ChatComposer } from "../../components/chat/ChatComposer";

const draft = signal("");
const edit = signal(false);
const heights = signal<number[]>([]);
const heard = signal<string[]>([]);
const hear = (what: string) => heard.update((all) => [...all, what]);

mount(() => (
  <View class="flex-1 justify-between bg-paper p-4">
    <View class="gap-2">
      <Text>{`heights=${JSON.stringify(heights())}`}</Text>
      <Text>{`heard=${heard().join(",")}`}</Text>
      <View class="px-2 py-1" testID="edit" onPress={() => edit.update((on) => !on)}>
        <Text>edit</Text>
      </View>
    </View>
    <View onLayout={({ bounds }) => heights.update((all) => [...all, bounds.size.height])}>
      <ChatComposer
        testID="composer"
        landing
        value={draft()}
        onChange={(value) => draft.set(value)}
        placeholder="Message"
        addLabel="Add"
        attachLabel="Attach Workspace"
        uploadLabel="Upload Files"
        voiceAvailable
        voiceLabel="Voice"
        onVoice={() => hear("voice")}
        onSubmit={() => hear("send")}
        onUpload={() => hear("upload")}
        editQuote={edit() ? "a sent message" : undefined}
        llmProfileItems={[
          { id: "a", title: "First", value: "a" },
          { id: "b", title: "Second", value: "b" },
        ]}
        llmProfileValue="a"
        llmProfileLabel="Model"
        onLLMProfileChange={(value) => hear(`profile ${value}`)}
      />
    </View>
  </View>
));

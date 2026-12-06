// A test entry for tests/chat-worker-names.test.tsx: a task's worker roster (ChatWorkerRoster) at
// phone width, as the runtime records its workers: scientists by name index, a nested coder, a
// repeat once the pool ran out, a worker from before the scientist pool, and workers named from
// the musician and artist sets (one a repeat) and two that took roles of a role set beside them in
// the same roster, with buttons that
// switch the Console's language. A chip opens its worker in the detail panel (ActivityDetailPanel)
// beside the roster, as the chat page does.
import { mount, signal, View } from "nsh";
import { Button } from "../../components/ui";
import { ChatWorkerRoster } from "../../components/chat/ChatWorkerRoster";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { ActivityDetailPanel } from "../../pages/chat/ActivityDetailPanel";
import { normalizeActivity } from "../../lib/core/chat-task-history.js";
import { localeState } from "../../lib/core/context.js";
import { WORKER_NAME_POOLS } from "../../lib/core/worker-identity.js";

const order = [4, 1, 0, 31, 23, 6, 15, 29, 2, 3, 7, 28];
const workers: Record<string, unknown>[] = order.map((nameIndex, n) => ({
  id: `worker-${n + 1}`,
  name: WORKER_NAME_POOLS.en[nameIndex],
  name_index: nameIndex,
  profile_image_index: n % 7,
  kind: n % 2 ? "coder" : "subagent",
  status: n < 3 ? "running" : "done",
}));
workers.push(
  { id: "worker-33", name: "Darwin-2", name_index: 35, profile_image_index: 4, kind: "coder", status: "done" },
  { id: "worker-34", name: "Hazel", name_index: 13, profile_image_index: 5, kind: "subagent", status: "failed" },
  { id: "worker-35", name: "Chopin", name_set: "musicians", name_index: 3, profile_image_index: 6, kind: "subagent", status: "done" },
  { id: "worker-36", name: "Van Gogh-2", name_set: "artists", name_index: 37, profile_image_index: 0, kind: "coder", status: "done" },
  // Workers that took a role: they go by the role's name as recorded, in every language, even
  // one that reads like a name of a pool.
  { id: "worker-37", name: "Builder", role_set: "engineering", role: "builder", profile_image_index: 1, kind: "subagent", status: "done" },
  { id: "worker-38", name: "Curie-2", role_set: "crew", role: "curie", profile_image_index: 2, kind: "coder", status: "done" },
);
const activity = normalizeActivity({ workers });
const selected = signal("");
const previews = createArtifactPreviews();
const item = { id: "task-1", role: "agent", text: "", status: "running", activity };

function Gallery() {
  return (
    <View class="w-[360px] gap-3 bg-paper p-4">
      <View class="flex-row gap-2">
        {["en", "zh", "ja", "fr"].map((lang) => (
          <Button testID={`lang-${lang}`} variant="outlined" size="xs" label={lang} onPress={() => localeState.setLanguage(lang)} />
        ))}
      </View>
      <ChatWorkerRoster
        itemID="task-1"
        activity={activity}
        status="running"
        selectedID={selected()}
        onSelect={(id) => selected.set(selected() === id ? "" : id)}
      />
      <If when={selected()}>
        {(workerID) => (
          <ActivityDetailPanel
            detail={{ itemID: "task-1", kind: "worker", workerID: workerID() }}
            item={item}
            context=""
            endpointRef=""
            topicID=""
            previews={previews}
            phone
            onClose={() => selected.set("")}
          />
        )}
      </If>
    </View>
  );
}

mount(() => <Gallery />);

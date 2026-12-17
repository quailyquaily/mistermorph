// A test entry for tests/chat-detail-panel.test.tsx: the detail panel (ActivityDetailPanel) beside
// nothing, showing a reply that the buttons change as the history would: a plan step added while
// it is open, the reply gone, a selection with nothing to show, progress with nothing yet, a coder
// that wrote nothing yet and a failed reply.
import { mount, signal, Text, View } from "nsh";
import { Button, probeTabStrips } from "../../components/ui";
import { activityDetailSheetKey, type ActivityDetailRef } from "../../components/chat/activityDetail";
import { createArtifactPreviews } from "../../components/chat/ArtifactPreviewCard";
import { Workbench, useWorkbench } from "../../components/frame/Workbench";
import { ActivityDetailPanel } from "../../pages/chat/ActivityDetailPanel";

const previews = createArtifactPreviews();
const steps = signal([{ step: "Look around", status: "in_progress" }]);
const history = signal<any[]>([]);
const reasoning = signal("");
const gone = signal(false);
const detail = signal<ActivityDetailRef>({ itemID: "r1", kind: "plan" });
const closes = signal(0);
const workers = signal<any[] | null>(null);
const failed = signal(false);
const workbenchMode = signal(false);
const workbenchMounts = signal(0);
const lastStrip = signal(0);

probeTabStrips((frame) => {
  if (frame.testID === "chat-detail-tabs") lastStrip.set(frame.strip);
});

const item = () =>
  gone()
    ? null
    : {
        id: detail().itemID,
        role: "agent",
        text: "",
        taskId: "t1",
        status: failed() ? "failed" : "running",
        plan: { steps: steps() },
        activity: workers() || history().length ? { ...(history().length ? { history: history() } : {}), ...(workers() ? { workers: workers() } : {}) } : null,
        reasoning: reasoning(),
      };

function TrackedPanel() {
  workbenchMounts.update((n) => n + 1);
  return (
    <ActivityDetailPanel
      detail={detail()}
      item={item()}
      context="Clean the disk"
      endpointRef=""
      topicID=""
      previews={previews}
      dark
      class="flex-1"
      onClose={() => closes.update((n) => n + 1)}
      onSelectKind={(next) => detail.set({ ...detail(), kind: next })}
    />
  );
}

function Gallery() {
  useWorkbench(
    () => workbenchMode(),
    () => activityDetailSheetKey(detail()),
    () => <TrackedPanel />,
  );
  return (
    <View class="flex-1 bg-paper">
      <View class="flex-1">
        <View class="flex-row flex-wrap items-center gap-1 p-2">
          <Button testID="add-step" size="xs" label="add" onPress={() => steps.update((list) => [...list.map((s) => ({ ...s, status: "completed" })), { step: `Step ${list.length + 1}`, status: "in_progress" }])} />
          <Button testID="add-activity" size="xs" label="add-act" onPress={() => history.set([{ id: "a1", kind: "tool", name: "bash", status: "done", args: { cmd: "ls -la" } }])} />
          <Button testID="add-reasoning" size="xs" label="add-reason" onPress={() => reasoning.set("Thinking through the steps.")} />
          <Button testID="drop-reply" size="xs" label="drop" onPress={() => gone.set(true)} />
          <Button testID="show-reasoning" size="xs" label="reasoning" onPress={() => detail.set({ itemID: "r1", kind: "reasoning" })} />
          <Button testID="show-missing-worker" size="xs" label="worker" onPress={() => detail.set({ itemID: "r1", kind: "worker", workerID: "w9" })} />
          <Button testID="show-activity" size="xs" label="activity" onPress={() => detail.set({ itemID: "r1", kind: "activity" })} />
          <Button
            testID="show-coder"
            size="xs"
            label="coder"
            onPress={() => {
              workers.set([
                { id: "w1", name: "Curie", kind: "coder", status: "running", output: "" },
                { id: "w2", name: "Noether", kind: "subagent", status: "running", output: "" },
              ]);
              detail.set({ itemID: "r1", kind: "worker", workerID: "w1" });
            }}
          />
          <Button testID="show-subagent" size="xs" label="subagent" onPress={() => detail.set({ itemID: "r1", kind: "worker", workerID: "w2" })} />
          <Button testID="show-reply-2" size="xs" label="reply-2" onPress={() => detail.set({ itemID: "r2", kind: "activity" })} />
          <Button testID="toggle-workbench" size="xs" label="wb" onPress={() => workbenchMode.update((v) => !v)} />
          <Button testID="fail" size="xs" label="fail" onPress={() => failed.set(true)} />
          <Button testID="closes" size="xs" label={`closed ${closes()}`} onPress={() => {}} />
          <Text testID="workbench-mounts">{`mounts:${workbenchMounts()}`}</Text>
          <Text testID="tab-strip-id">{`strip:${lastStrip()}`}</Text>
        </View>
        <If when={!workbenchMode()}>
          <View class="w-[314px] flex-1 pl-1">
            <ActivityDetailPanel
              detail={detail()}
              item={item()}
              context="Clean the disk"
              endpointRef=""
              topicID=""
              previews={previews}
              class="flex-1"
              onClose={() => closes.update((n) => n + 1)}
              onSelectKind={(next) => detail.set({ ...detail(), kind: next })}
            />
          </View>
        </If>
      </View>
      <Workbench room={700} />
    </View>
  );
}

mount(() => <Gallery />);

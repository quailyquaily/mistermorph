// Motion transitions on phones for the bottom navigation capsule (foot rise + exit glide) and
// the chat page bar's plain -> island condensation and in-place generated topic title update.
import { expect, open, test } from "nsh/test";
import { NAV_ENTER_DELAY_MS, NAV_ENTER_MS, NAV_EXIT_MS, NAV_FOOT_TRAVEL } from "../components/frame/MobileBottomNav";
import { PHONE_BAR_ISLAND_ENTER_MS, PHONE_BAR_PLAIN_EXIT_MS, PHONE_BAR_TITLE_FLIP_MS } from "../components/frame/phoneBar";
import { openConsole, type ApiHandler, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const PHONE = { width: 390, height: 844 };
const AVATAR = { name_set: "scientists", name_index: 0, profile_image_index: 2 };

test("motion timing constants keep the staggered foot rise and island emergence", () => {
  expect(NAV_ENTER_DELAY_MS).toBe(65);
  expect(NAV_ENTER_MS).toBe(235);
  expect(NAV_EXIT_MS).toBe(165);
  expect(NAV_FOOT_TRAVEL).toBe(44);
  expect([PHONE_BAR_ISLAND_ENTER_MS, PHONE_BAR_PLAIN_EXIT_MS, PHONE_BAR_TITLE_FLIP_MS]).toEqual([210, 135, 200]);
});

test("bottom nav glides down on hide, waits its lead delay before rising on show, and reverses immediately if interrupted mid-exit", async () => {
  const app = await open("./fixtures/mobile-nav-presence-app.tsx", { ...PHONE, platform: "android", locale: "en-US" });
  const readEvents = () => {
    const raw = app.texts().find((t) => t.startsWith("events:")) ?? "events:[]";
    return JSON.parse(raw.slice(7)) as { visible: boolean; delayed: boolean; samples: { t: number; p: number }[] }[];
  };

  await app.waitFor("id:mobile-bottom-nav");
  await app.press("id:nav-hide");
  await app.waitFor("id:mobile-bottom-nav", { state: "gone" });
  await app.waitUntil(() => readEvents().length === 1);
  const hideEvent = readEvents()[0];
  expect(hideEvent.visible).toBe(false);
  expect(hideEvent.delayed).toBe(false);
  expect(hideEvent.samples.at(-1)!.p).toBe(0);

  await app.press("id:nav-show");
  await app.waitFor("id:mobile-bottom-nav");
  await app.waitUntil(() => readEvents().length === 2);
  const showEvent = readEvents()[1];
  expect(showEvent.visible).toBe(true);
  expect(showEvent.delayed).toBe(true);
  // Held at 0 during the initial lead delay, then smoothly rises to 1.
  expect(showEvent.samples[0].p).toBe(0);
  expect(showEvent.samples.at(-1)!.p).toBe(1);

  // Interrupted mid-exit: turns around immediately without the 65ms delay.
  await app.press("id:nav-interrupt");
  await app.waitUntil(() => readEvents().length >= 4);
  const reverseEvent = readEvents().find((e, idx) => idx >= 2 && e.visible === true)!;
  expect(reverseEvent.delayed).toBe(false);
  expect(reverseEvent.samples.at(-1)!.p).toBe(1);
  await app.dispose();
});

test("new topic plain bar condenses into an avatar island on first send and updates cleanly when the generated title arrives", async () => {
  let topics = [{ id: "topic-existing", title: "Earlier chat", created_at: NOW, updated_at: NOW, avatar: AVATAR }];
  let tasks: unknown[] = [];

  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": () => ({ body: { items: topics } }),
    "GET /proxy:/tasks": (req: ApiRequest) => {
      if ((req.uri || "").includes("topic_id=topic-new")) return { body: { items: tasks } };
      return { body: { items: [] } };
    },
    "POST /proxy:/tasks": (req: ApiRequest) => {
      const prompt = String(req.json?.task || "First question");
      topics = [
        { id: "topic-new", title: "New Topic", created_at: NOW, updated_at: NOW, avatar: AVATAR },
        ...topics,
      ];
      tasks = [
        {
          id: "task-new-1",
          topic_id: "topic-new",
          task: prompt,
          status: "done",
          created_at: NOW,
          started_at: NOW,
          finished_at: NOW,
          result: { final: { output: "Done." } },
        },
      ];
      return { body: { id: "task-new-1", topic_id: "topic-new", status: "queued" } };
    },
  };

  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat", api });
  await app.waitFor("id:chat-topic-new-fab");
  await app.press("id:chat-topic-new-fab");

  // 1. Before sending: Plain bar ("New Topic"), no middle island.
  await app.waitFor("id:phone-bar-title");
  expect(app.shows("id:chat-bar >> text:New Topic")).toBe(true);
  expect(app.count("id:chat-bar-island")).toBe(0);

  // 2. First send creates the topic with an avatar -> Plain dissolves and Island + pill emerge.
  await app.type("id:chat-composer-input", "Drop the staging target");
  await app.press("id:chat-composer-send");
  await app.waitFor("id:chat-bar-island");
  expect(app.count("id:phone-bar-title")).toBe(0);
  expect(app.count("id:chat-bar-pill >> id:chat-workspace-toggle")).toBe(1);

  // 3. Backend generates the final topic title -> updates cleanly inside the island.
  topics = topics.map((item) => (item.id === "topic-new" ? { ...item, title: "Deploy script cleanup" } : item));
  await app.press("id:chat-back");
  await app.waitFor("id:chat-topic-topic-new");
  await app.press("id:chat-topic-topic-new");
  await app.waitFor("id:chat-bar-island >> text:Deploy script cleanup");
});

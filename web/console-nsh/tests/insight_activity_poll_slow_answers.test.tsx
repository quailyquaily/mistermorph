// The topics' activity is asked for every five seconds, and only the latest request's answer is
// taken (lib/topicActivity.ts). So no new request goes out while one is still on its way: on a
// connection where an answer takes longer than the interval, each answer is still the latest one
// when it comes, and the list keeps up instead of never hearing anything.
import { expect, test } from "nsh/test";
import { type ApiRequest, openConsole } from "./harness";

const at = (minute: number) => new Date(Date.UTC(2026, 0, 5, 9, minute)).toISOString();

test("a topic's finished run is marked though every activity answer takes longer than the poll's interval", async () => {
  let slow = false;
  let activity = [
    { id: "topic-1", status: "", running: 0, pending: 0, latest_done_task_id: "a1", latest_done_at: at(1) },
    { id: "topic-2", status: "", running: 0, pending: 0, latest_done_task_id: "b1", latest_done_at: at(2) },
  ];
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      "GET /proxy:/topics": {
        body: {
          items: [
            { id: "topic-1", title: "Ops", created_at: at(1), updated_at: at(1) },
            { id: "topic-2", title: "Plans", created_at: at(2), updated_at: at(2) },
          ],
        },
      },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/topics/activity": (_request: ApiRequest) => ({ delay: slow ? 6000 : 0, body: { topics: activity } }),
    },
  });
  const asked = () => calls.filter((call) => call.uri?.split("?")[0] === "/topics/activity").length;
  await app.waitFor("text:Plans");
  await app.waitUntil(() => asked() > 0);
  await app.wait(500);
  expect(app.count("id:chat-topic-status-done")).toBe(0);

  // The network turns slow (six seconds an answer), and a run of the other topic ends.
  slow = true;
  activity = [activity[0], { ...activity[1], latest_done_task_id: "b2", latest_done_at: at(3) }];
  await app.waitFor("id:chat-topic-status-done", { timeout: 25000 });
});

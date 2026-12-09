// Going from one agent's chat to another's loads the new agent's chat once. A chat page works for
// the agent its own address names (`pageEndpointRef`, pages/chat/chatController.ts), not for the
// agent selected now: the router selects the next agent while the page going out is still alive,
// and that page asks the next agent nothing.
import { expect, test } from "nsh/test";
import { localEndpoint, openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const TWO = localEndpoint({ endpoint_ref: "ep_two", name: "Two", agent_name: "Atlas", url: "https://two.example.com", instance_id: "two" });

test("opening another agent's chat asks that agent for its topic list once", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    endpoints: [localEndpoint(), TWO],
    api: {
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
      "GET /proxy:/tasks": { body: { items: [] } },
    },
  });
  await app.waitFor("text:Tell Morph anything");
  const asked = (uri: string) => calls.filter((call: ApiRequest) => call.endpoint === "ep_two" && call.uri?.split("?")[0] === uri).length;
  expect(asked("/topics")).toBe(0);

  await app.host.send("morph.pop", { location: "/e/ep_two/chat" });
  await app.waitFor("text:Tell Atlas anything");
  await app.wait(1000);
  // One page shows Atlas' chat: one request for each of its lists.
  expect(asked("/topics")).toBe(1);
  expect(asked("/llm/profiles")).toBe(1);
  // And nobody asks Atlas for the conversation the page left behind was showing (Morph's topic-1).
  expect(calls.filter((call: ApiRequest) => call.endpoint === "ep_two" && call.uri?.startsWith("/tasks?") && call.uri.includes("topic_id=topic-1")).length).toBe(0);
});

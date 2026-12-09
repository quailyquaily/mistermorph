// A navigation that a newer one took over changes nothing, the state every page shares included:
// the guard only collects what a navigation sets there (the account, the selected agent), and
// `run` applies it after it has seen that the navigation is still the latest (lib/router.ts). So
// the agent selected, and saved, is the one of the page shown, whichever guard answered last.
import { expect, test } from "nsh/test";
import { localEndpoint, openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const TWO = localEndpoint({ endpoint_ref: "ep_two", name: "Two", agent_name: "Atlas", url: "https://two.example.com", instance_id: "two" });

test("two navigations in a row: the agent selected is the last one's, though the first one's session check answers later", async () => {
  let slowNext = false;
  const expires = new Date(Date.now() + 24 * 60 * 60 * 1000).toISOString();
  const { app } = await openConsole({
    location: "/e/default/chat",
    endpoints: [localEndpoint(), TWO],
    api: {
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
      "GET /proxy:/tasks": { body: { items: [] } },
      // The guard's session check: the one armed below takes a second and a half (a slow network).
      "GET /auth/me": (_request: ApiRequest) => {
        const slow = slowNext;
        slowNext = false;
        return { delay: slow ? 1500 : 0, body: { account: "console", expires_at: expires } };
      },
    },
  });
  await app.waitFor("text:Tell Morph anything");
  const shown = app.count("text:Tell Morph anything");

  // The browser's history goes to Atlas' chat (its guard waits on the slow check) ...
  slowNext = true;
  await app.host.send("morph.pop", { location: "/e/ep_two/chat" });
  // ... and at once on to Morph's chat again, whose guard is answered first.
  await app.host.send("morph.pop", { location: "/e/default/chat?from=atlas" });
  await app.waitFor("text:Tell Morph anything");

  // The first navigation's check answers now; that navigation was taken over long ago.
  await app.wait(2500);
  // The agent saved as selected is the last navigation's (lib/stores/endpointStore.js).
  const saved = app.host
    .calls()
    .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph_console_endpoint_ref_v1")
    .map((call) => String((call.data as any)?.value));
  expect(saved.at(-1)).toBe("ep_console_local");
  // The page is Morph's (the last navigation's), and so is the agent it works for.
  expect(app.count("text:Tell Atlas anything")).toBe(0);
  expect(app.count("text:Tell Morph anything")).toBe(shown);
});

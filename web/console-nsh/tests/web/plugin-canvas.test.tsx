// A plugin's canvas in a browser: with the agent's policy as its first element, the page reaches
// nothing on the network and nothing of the Console, while the message bridge still works both
// ways (a headless run loads no pages). Its viewport never has `viewport-fit=cover`: not the meta
// in its text (lib/pluginCanvas.ts `normalizeCanvas`), not one its script makes and then changes
// (`canvasViewportGuardScript`, which the page's policy does not stop).
import { expect, open, test } from "nsh/test";

test("a canvas page can call out to nothing and read nothing of the Console, and still talks to it", async () => {
  const app = await open("../fixtures/plugin-canvas-app.tsx", { width: 600, height: 700 });
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("report={")), { timeout: 20000 });
  const report = JSON.parse(app.texts().find((text) => text.startsWith("report="))!.slice(7));
  expect(report).toEqual({
    bridge: true,
    init: { hello: "from the console" },
    fetch: "blocked",
    fetchConsole: "blocked",
    image: "blocked",
    script: "blocked",
    socket: "blocked",
    parent: "blocked",
    storage: "blocked",
    viewports: ["width=device-width", "initial-scale=2"],
  });
});

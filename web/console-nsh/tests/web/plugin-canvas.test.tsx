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

test("standalone HTML Canvas pages at 390×844 consume --morph-bottom-inset so bottom controls scroll clear of the floating capsule and reset cleanly at 0", async () => {
  const app = await open("../fixtures/plugin-canvas-bottom-inset-app.tsx", { width: 390, height: 844 });
  const capsuleCeiling = 844 - 118; // 726: expanded capsule 64 + BAR_BELOW 8 + BAR_CLEARANCE 12 + safeArea.bottom 34 = 118.

  // 1. Swarm Board at 390×844 with bottomInset = 118: #composer background spans to 844 while textarea/Post and last post sit <= 726.
  await app.waitUntil(() => app.texts().some((t) => t.startsWith("swarm={")), { timeout: 20000 });
  const swarmInset = JSON.parse(app.texts().find((t) => t.startsWith("swarm="))!.slice(6));
  expect(swarmInset.viewportHeight).toBe(844);
  expect(swarmInset.rootVar).toBe("118px");
  expect(swarmInset.mainPaddingBottom).toBe("130px");
  expect(swarmInset.composerPaddingBottom).toBe("128px");
  expect(swarmInset.composerBottom).toBe(844);
  expect(swarmInset.textBottom).toBeLessThanOrEqual(capsuleCeiling);
  expect(swarmInset.sendBottom).toBeLessThanOrEqual(capsuleCeiling);
  expect(swarmInset.lastPostBottom).toBeLessThanOrEqual(swarmInset.composerTop);
  expect(swarmInset.lastPostBottom).toBeLessThanOrEqual(capsuleCeiling);
  expect(swarmInset.settleBottom).toBeLessThanOrEqual(capsuleCeiling);

  // Live appearance update to bottomInset = 0 restores desktop/chat padding identically.
  await app.press("id:zero-swarm");
  await app.waitUntil(() => app.texts().some((t) => t.startsWith("swarm={")), { timeout: 20000 });
  const swarmZero = JSON.parse(app.texts().find((t) => t.startsWith("swarm="))!.slice(6));
  expect(swarmZero.rootVar).toBe("0px");
  expect(swarmZero.mainPaddingBottom).toBe("12px");
  expect(swarmZero.composerPaddingBottom).toBe("10px");

  // 2. Rearview at 390×844 with bottomInset = 118: Show more (#more) at end of scroll and .veil/.sheet Copy/Close sit <= 726.
  await app.press("id:show-rearview");
  await app.waitUntil(() => app.texts().some((t) => t.startsWith("rearview={")), { timeout: 20000 });
  const rvInset = JSON.parse(app.texts().find((t) => t.startsWith("rearview="))!.slice(9));
  expect(rvInset.viewportHeight).toBe(844);
  expect(rvInset.rootVar).toBe("118px");
  expect(rvInset.mainPaddingBottom).toBe("130px");
  expect(rvInset.veilPaddingBottom).toBe("128px");
  expect(rvInset.moreBottom).toBeLessThanOrEqual(capsuleCeiling);
  expect(rvInset.copyBottom).toBeLessThanOrEqual(capsuleCeiling);
  expect(rvInset.closeBottom).toBeLessThanOrEqual(capsuleCeiling);

  await app.press("id:zero-rearview");
  await app.waitUntil(() => app.texts().some((t) => t.startsWith("rearview={")), { timeout: 20000 });
  const rvZero = JSON.parse(app.texts().find((t) => t.startsWith("rearview="))!.slice(9));
  expect(rvZero.rootVar).toBe("0px");
  expect(rvZero.mainPaddingBottom).toBe("12px");
  expect(rvZero.veilPaddingBottom).toBe("10px");
});

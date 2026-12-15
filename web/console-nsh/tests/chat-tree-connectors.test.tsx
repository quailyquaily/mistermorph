// The Processes and Progress trees' connectors (components/chat/TreeBranch.tsx): strokes laid out
// beside each row, never box-drawing glyphs in its text. Fixture: tests/fixtures/tree-connectors-app.tsx.
import { expect, open, test } from "nsh/test";

async function openTrees() {
  const app = await open("./fixtures/tree-connectors-app.tsx", { width: 700, height: 2400, platform: "linux", locale: "en-US" });
  await app.waitFor("id:chat-process-row");
  await app.wait(100);
  return app;
}

test("the trees draw no box-drawing glyphs: what reads out is the rows' own text", async () => {
  const app = await openTrees();
  for (const text of app.texts()) expect(/[├└│┆─]/.test(text)).toBe(false);
  expect(app.shows("id:process-tree >> text:10 npm")).toBe(true);
  expect(app.shows("id:process-tree >> text:12 esbuild")).toBe(true);
});

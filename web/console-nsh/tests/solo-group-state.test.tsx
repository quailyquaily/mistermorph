// The words in place of a group's rows on Solo's dashboard (pages/solo/SoloRows.tsx `SoloGroupState`,
// FT227): under an accordion's heading they begin where its title does.
import { expect, open, test } from "nsh/test";
import { ACCORDION_TITLE_INSET } from "../components/shared/Accordion";

test("the words begin where the heading's title does, with the indent in place of the rows' padding", async () => {
  // The heading's px-3, its caret and its gap-2.
  expect(ACCORDION_TITLE_INSET).toBe(12 + 11 + 8);
  const app = await open("./fixtures/solo-group-state-app.tsx", { width: 400, height: 400, locale: "en-US" } as any);
  await app.waitFor("id:state-indented-empty");
  // Past the px-3 (12) the words have without it, and not on top of it.
  await app.waitUntil(() => app.texts().includes(`further in by: ${ACCORDION_TITLE_INSET - 12}`));
});

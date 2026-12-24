// A settings card's head with only a title (no actions) at an enlarged text size: the head wraps
// then (components/shared/headRow.ts), and its one line must still sit in the middle of the head,
// not at its top (seen in the Linux desktop app).
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

test("an enlarged title alone in a card's head is centred in it", async () => {
  for (const fontSize of ["3", "5"]) {
    const { app } = await openConsole({ location: "/e/default/settings/agent", kv: { "mistermorph.fontSize": fontSize } });
    await app.waitFor("id:settings-routes");
    const card = app.layout("id:settings-routes");
    const title = app.layout("id:settings-routes >> text:MODEL ROUTES");
    expect(card && title).toBeTruthy();
    // The head is 48pt under the card's 1pt border while its title fits one line.
    const middle = title!.y + title!.height / 2 - card!.y;
    expect(Math.abs(middle - 25)).toBeLessThan(1);
  }
});

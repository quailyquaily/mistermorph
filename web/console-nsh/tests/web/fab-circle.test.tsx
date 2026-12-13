// The Fab's shape, in a browser: what is pressed there is what is drawn, so a press in a corner of
// the button's 52pt box, outside the circle, is not the button's (a headless run presses boxes).
import { expect, open, test } from "nsh/test";

test("the Fab is a circle: it is pressed across its diameter, and not in its box's corners", async () => {
  const app = await open("../fixtures/fab-app.tsx", { width: 390, height: 640, locale: "en-US" });
  await app.waitFor("id:fab");
  // The entry motion moves it: wait for it to rest.
  await app.wait(600);
  let presses = 0;
  // The middles of its sides, and 10pt in from a corner (22.6pt from the centre, of 26).
  for (const position of [{ x: 26, y: 2 }, { x: 50, y: 26 }, { x: 26, y: 50 }, { x: 2, y: 26 }, { x: 10, y: 10 }, { x: 42, y: 42 }]) {
    await app.press("id:fab", { position });
    await app.waitFor(`text:presses=${++presses}`);
  }
  // 5pt in from each corner: 29.7pt from the centre. A rounded square's corner is pressed there.
  for (const position of [{ x: 5, y: 5 }, { x: 47, y: 5 }, { x: 47, y: 47 }, { x: 5, y: 47 }]) {
    await app.press("id:fab", { position }).catch(() => {});
    await app.wait(100);
    expect(app.texts()).toContain(`presses=${presses}`);
  }
});

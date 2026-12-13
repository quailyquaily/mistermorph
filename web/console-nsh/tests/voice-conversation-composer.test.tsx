// The composer's part of a voice conversation: its last button, which is Send with something to
// send and the way into a conversation without, its glyph moving from the one to the other; and, in
// a conversation, its bar (what it does now) in place of the mic.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { SEND_GLYPH_STROKES } from "../components/chat/ChatComposer";

const SEND = "id:chat-composer-send";
const TALK = "id:chat-composer-talk";
const MIC = "id:chat-composer-voice";
const INPUT = "id:chat-composer-input";

const openComposer = (platform: "linux" | "android" = "linux") =>
  open("./fixtures/talk-composer-app.tsx", { width: 800, height: 700, locale: "en-US", platform } as any);
const heard = (app: App) => app.texts().find((text) => text.startsWith("heard="))!.slice(6);

/** The one button there is: Send in a look ("empty", "ready", "busy"), or the conversation's ("idle", "on"). */
function button(app: App) {
  const found: string[] = [];
  for (const look of ["empty", "ready", "busy"]) {
    if (app.count(`${SEND} >> id:chat-composer-send-icon.PhPaperPlaneTilt.${look}`)) found.push(`send.${look}`);
  }
  for (const look of ["idle", "on"]) {
    if (app.count(`${TALK} >> id:chat-composer-talk-icon.PhWaveform.${look}`)) found.push(`talk.${look}`);
  }
  expect(app.count(SEND) + app.count(TALK)).toBe(1);
  return found.join(",");
}

test("in a conversation the composer's bar says what it does and takes no press, and its button ends it", async () => {
  const app = await openComposer();
  await app.waitFor(TALK);
  await app.waitFor(MIC);
  await app.waitFor("label:Voice conversation");
  expect(app.count("id:chat-composer-talk-strip")).toBe(0);
  await app.press(TALK);
  await app.waitFor("heard=talk");

  // Listening: the bar, the button now ends the conversation, and the mic is away.
  await app.press("id:next");
  await app.waitFor("id:chat-composer-talk-strip");
  await app.waitFor("Listening...");
  await app.waitFor("label:End voice conversation");
  expect(button(app)).toBe("talk.on");
  expect(app.count(MIC)).toBe(0);
  expect(app.count("id:chat-composer-talk-dot.listening")).toBe(1);

  await app.press("id:next");
  await app.waitFor("Hearing you...");
  // Plain text: no button for a screen reader either.
  type Node = { role?: string | null; children?: Node[] | null };
  const roles = (node: Node | null): string[] => (node ? [String(node.role ?? ""), ...(node.children ?? []).flatMap(roles)] : []);
  const strip = roles(app.accessibility("id:chat-composer-talk-strip") as Node | null);
  expect([strip.length > 0, strip.includes("button")]).toEqual([true, false]);

  // With words in the field too: the button ends the conversation, it does not send them.
  await app.type(INPUT, "typed meanwhile");
  expect(button(app)).toBe("talk.on");
  await app.press(TALK);
  await app.waitFor("heard=talk,talk");
  await app.clear(INPUT);

  await app.press("id:next");
  await app.waitFor("Thinking...");
  await app.press("id:next");
  await app.waitFor("Speaking...");
  expect(app.texts().some((text) => text.startsWith("Tap to"))).toBe(false);
  // Nothing new starts in a disabled composer, but a conversation can be ended.
  await app.press("id:toggle-disabled");
  expect(app.enabled(TALK)).toBe(true);

  // Over: the bar goes and the mic is back.
  await app.press("id:next");
  await app.waitFor("id:chat-composer-talk-strip", { state: "gone" });
  await app.waitFor(MIC);
  expect(button(app)).toBe("talk.idle");
  expect(app.enabled(TALK)).toBe(false);
});

for (const platform of ["linux", "android"] as const) {
  test(`${platform}: with nothing to send the button starts a conversation, with a draft it sends, and it keeps its place`, async () => {
    const app = await openComposer(platform);
    await app.waitFor(TALK);
    expect(button(app)).toBe("talk.idle");
    expect(app.enabled(TALK)).toBe(true);
    expect(app.count("label:Voice conversation")).toBe(1);
    expect(app.count("label:Send Task")).toBe(0);
    // On two rows, as with a draft, once they are in place.
    await app.press(INPUT);
    await app.waitUntil(() => app.shows("id:chat-composer-voice-icon.PhMicrophone.idle.subtle"));
    await app.wait(400);
    const place = app.layout(TALK);
    expect([place?.width, place?.height]).toEqual([38, 38]);

    await app.type(INPUT, "hello");
    expect(button(app)).toBe("send.ready");
    expect(app.count("label:Send Task")).toBe(1);
    expect(app.count("label:Voice conversation")).toBe(0);
    expect(app.layout(SEND)).toEqual(place);
    await app.press(SEND);
    expect(heard(app)).toBe("send");

    // Blanks are nothing to send.
    await app.clear(INPUT);
    await app.type(INPUT, "  ");
    expect(button(app)).toBe("talk.idle");
    expect(app.layout(TALK)).toEqual(place);
    // Not as the second press of a double one on Send: a while after it.
    await app.wait(500);
    await app.press(TALK);
    expect(heard(app)).toBe("send,talk");
  });
}

/** Whether the field has the focus, with which the keyboard is up on a phone: a key typed lands in it. */
async function fieldFocused(app: App) {
  const before = app.value(INPUT) ?? "";
  await app.keyboard.press("`");
  const landed = app.value(INPUT) !== before;
  if (landed) await app.keyboard.press("backspace");
  expect(app.value(INPUT) ?? "").toBe(before);
  return landed;
}

for (const [platform, stays] of [["android", false], ["linux", true]] as const) {
  test(`${platform}: starting a conversation ${stays ? "leaves the field its focus" : "lowers the keyboard"}`, async () => {
    const app = await openComposer(platform);
    await app.waitFor(TALK);
    await app.press(INPUT);
    expect(await fieldFocused(app)).toBe(true);
    await app.press(TALK);
    expect(heard(app)).toBe("talk");
    expect(await fieldFocused(app)).toBe(stays);
  });
}

test("the button is never the conversation's with a file attached, while a message is sent, while the mic records, or where there are none", async () => {
  const app = await openComposer();
  await app.waitFor(TALK);
  await app.press("id:toggle-file");
  expect(button(app)).toBe("send.ready");
  await app.press("id:toggle-file");
  expect(button(app)).toBe("talk.idle");

  // Sent, the field is empty and the request under way: the busy Send.
  await app.press("id:toggle-sending");
  expect(button(app)).toBe("send.busy");
  expect(app.count("id:chat-composer-send-beam")).toBe(1);
  expect(app.enabled(SEND)).toBe(false);
  // In a conversation too, whose words are sent as any message.
  await app.press("id:next");
  expect(button(app)).toBe("send.busy");
  for (let i = 0; i < 4; i += 1) await app.press("id:next");
  await app.press("id:toggle-sending");
  expect(button(app)).toBe("talk.idle");

  // The microphone is the mic's: its button stays to stop it, and there is nothing to send.
  await app.press("id:toggle-recording");
  expect(app.count(MIC)).toBe(1);
  expect(button(app)).toBe("send.empty");
  expect(app.enabled(SEND)).toBe(false);
  await app.press("id:toggle-recording");
  expect(button(app)).toBe("talk.idle");

  await app.press("id:toggle-available");
  expect(button(app)).toBe("send.empty");
  expect(app.enabled(SEND)).toBe(false);
  expect(heard(app)).toBe("");
});

test("the glyph's strokes are the two icons': each edge of the plane meets the next, and is one bar of the waveform", () => {
  const ends = SEND_GLYPH_STROKES.flatMap(({ plane }) => [plane[0], plane[plane.length - 1]].map(String));
  // The plane is closed: its nose, its two wings' tips and the crease's foot, and the crease's free end.
  const count = (end: string) => ends.filter((other) => other === end).length;
  expect([...new Set(ends)].map(count).sort()).toEqual([1, 2, 2, 2, 3]);
  // waveform.svg's lines.
  expect(SEND_GLYPH_STROKES.map(({ bar }) => bar)).toEqual([
    [48, 96, 160],
    [88, 32, 224],
    [128, 64, 192],
    [168, 96, 160],
    [208, 80, 176],
  ]);
});

// As the glyph names itself.
const GLYPHS = { plane: "chat-composer-send-icon.PhPaperPlaneTilt.alone", wave: "chat-composer-talk-icon.PhWaveform.alone" };
/** The glyph's shape at each frame since it was last turned: 0 the plane, 1 the waveform. */
const shapes = (app: App) => JSON.parse(app.texts().find((text) => text.startsWith("shapes="))!.slice(7)) as number[];

test("the glyph moves from the plane to the waveform and back; with reduced motion it is the other at once", async () => {
  const openGlyph = async (reducedMotion: boolean) => {
    const app = await open("./fixtures/send-talk-glyph-app.tsx", { width: 400, height: 300, locale: "en-US", platform: "linux", reducedMotion } as any);
    await app.waitFor(`id:${GLYPHS.plane}`);
    return app;
  };
  const app = await openGlyph(false);
  for (const [look, end] of [["wave", 1], ["plane", 0]] as const) {
    await app.press("id:turn");
    await app.waitFor(`id:${GLYPHS[look]}`);
    await app.waitUntil(() => shapes(app).at(-1) === end);
    const seen = shapes(app);
    expect(seen.some((shape) => shape > 0.05 && shape < 0.95)).toBe(true);
    expect(seen).toEqual([...seen].sort((a, b) => (end ? a - b : b - a)));
  }
  const still = await openGlyph(true);
  for (const [look, end] of [["wave", 1], ["plane", 0]] as const) {
    await still.press("id:turn");
    await still.waitFor(`id:${GLYPHS[look]}`);
    await still.waitUntil(() => shapes(still).length > 2);
    expect(shapes(still).every((shape) => shape === end)).toBe(true);
  }
});

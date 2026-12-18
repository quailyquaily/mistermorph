// Voice mode's composer (docs/feat/feat_20261218_console_composer_voice_mode.md): an empty composer
// shows the speak bar in the field's place (components/chat/ComposerSpeakBar.tsx), on one row in
// every state; a draft, a composition, an edit or the person asking to type shows the field. The
// page's own focus goes to whichever shows and never brings the field back; only the keyboard
// button, the page's shortcut, a press on the field or input in it do. From
// tests/fixtures/speak-composer-app.tsx, the real ChatComposer with a voice input the test steps
// through. tests/web/chat-composer-speak.test.tsx has what only a browser shows (the Tab order),
// tests/chat-voice-first.test.tsx the chat page with the setting and the agent's route.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { SPEAK_GUARD_MS } from "../components/chat/ChatComposer";
import { speakBarName, speakBarText } from "../components/chat/ComposerSpeakBar";

const BAR = "id:chat-composer-speak";
const INPUT = "id:chat-composer-input";
const KEYBOARD = "id:chat-composer-keyboard";
const MIC = "id:chat-composer-voice";
const STRIP = "id:chat-composer-voice-strip";
/** The frame's 1pt border all round the one row (8 + 38 + 8). */
const ONE = 54 + 2;

const line = (app: App, name: string) => app.texts().find((text) => text.startsWith(`${name}=`))!.slice(name.length + 1);
const heard = (app: App) => line(app, "heard");
const heights = (app: App) => JSON.parse(line(app, "heights")) as number[];
const isOne = (app: App) => Math.abs((heights(app).at(-1) ?? 0) - ONE) <= 1;
/** Which surface shows: the bar or the field. Under the bar the field is hidden: no selector finds it. */
const surface = (app: App) => `${app.count(BAR) ? "bar" : ""}${app.count(INPUT) ? "field" : ""}`;
const barFocused = (app: App) => app.count("id:chat-composer-speak-focused") === 1;
/** Whether the text field has the focus, as the composer's handle says (`focused()`). */
async function fieldFocused(app: App) {
  await app.press("id:probe");
  return line(app, "field") === "focused";
}
/** A key typed lands in the field only while it has the focus. */
async function keyLands(app: App) {
  const before = app.value(INPUT) ?? "";
  await app.keyboard.press("q");
  await app.wait(30);
  return (app.value(INPUT) ?? "") !== before;
}

type Node = { role?: string | null; label?: string | null; name: string; disabled: boolean; selected: boolean; busy: boolean; children?: Node[] | null };
const bar = (app: App) => app.accessibility(BAR) as Node;

async function openComposer(options: Record<string, unknown> = {}) {
  const app = await open("./fixtures/speak-composer-app.tsx", { width: 1200, height: 700, locale: "en-US", platform: "linux", ...options } as any);
  await app.waitFor(BAR);
  return app;
}
/** Past the moment the bar takes no press after it came or was focused. */
const settle = (app: App) => app.wait(SPEAK_GUARD_MS + 50);

test("the bar's words: what a press does is its name in full, the short Stop only what a narrow screen shows", () => {
  const labels = { idle: "Tap to speak", stop: "Stop and transcribe", stopShort: "Stop", transcribing: "Transcribing...", discard: "Discard recording" };
  expect(speakBarName("idle", labels)).toBe("Tap to speak");
  expect(speakBarName("recording", labels)).toBe("Stop and transcribe");
  expect(speakBarName("transcribing", labels)).toBe("Transcribing...");
  expect(speakBarText("idle", labels, { narrow: true, preview: "words" })).toBe("Tap to speak");
  expect(speakBarText("recording", labels)).toBe("Stop and transcribe");
  expect(speakBarText("recording", labels, { narrow: true })).toBe("Stop");
  // A live preview's words take the label's place, on a wide screen and a narrow one.
  expect(speakBarText("recording", labels, { preview: " book a table " })).toBe("book a table");
  expect(speakBarText("recording", labels, { narrow: true, preview: "book" })).toBe("book");
  expect(speakBarText("transcribing", labels, { narrow: true, preview: "book" })).toBe("Transcribing...");
});

test("the bar shows only for an empty composer in Voice mode: a draft, an edit, a composition or Text mode show the field", async () => {
  const app = await openComposer();
  expect(surface(app)).toBe("bar");
  expect(isOne(app)).toBe(true);
  // The keyboard button has the mic's place; the add button, the model picker and the last button stay.
  expect([app.count(KEYBOARD), app.count(MIC)]).toEqual([1, 0]);
  expect([app.count("id:chat-composer-add"), app.count("id:chat-composer-profile"), app.count("id:chat-composer-talk")]).toEqual([1, 1, 1]);
  // The field under the bar is hidden, and no placeholder is drawn.
  expect([app.count(INPUT), app.count("id:chat-composer-placeholder")]).toEqual([0, 0]);

  // Text mode, or Voice mode where voice input is not to be had: today's composer.
  await app.press("id:toggle-voice-first");
  await app.waitFor(BAR, { state: "gone" });
  expect(surface(app)).toBe("field");
  expect([app.count(KEYBOARD), app.count(MIC), app.count("id:chat-composer-placeholder")]).toEqual([0, 1, 1]);
  await app.press("id:toggle-voice-first");
  await app.waitFor(BAR);

  // A sent message being edited, even if the edit box is cleared before cancelling.
  await app.press("id:toggle-edit");
  await app.waitFor("id:chat-composer-edit-quote");
  expect(surface(app)).toBe("field");
  await app.type(INPUT, "edited");
  await app.clear(INPUT);
  await app.press("id:toggle-edit");
  await app.waitFor(BAR);
  expect(surface(app)).toBe("bar");

  // A draft is never hidden: with words in it the field shows, the mic is back and Send is Send.
  await app.press("id:words-quiet");
  await app.waitFor(BAR, { state: "gone" });
  expect(surface(app)).toBe("field");
  expect(app.value(INPUT)).toBe("book a table");
  expect([app.count(KEYBOARD), app.count(MIC), app.count("id:chat-composer-send")]).toEqual([0, 1, 1]);
  // Sent: the empty composer is the bar again.
  await app.press("id:send");
  await app.waitFor(BAR);
  expect(isOne(app)).toBe(true);

  // An input method composing: nothing in the draft yet, and still the field.
  await app.press("id:toggle-voice-first");
  await app.waitFor(BAR, { state: "gone" });
  await app.compose(INPUT, "ni");
  await app.press("id:toggle-voice-first");
  await app.wait(200);
  expect(surface(app)).toBe("field");
  await app.compose(INPUT, "");
});

test("a tap records, a second tap transcribes, and the words bring the field with the draft: one row all the way", async () => {
  const app = await openComposer();
  await settle(app);
  // Idle: a mic and "Tap to speak"; one button, neither selected nor busy.
  expect(app.count("id:chat-composer-speak-state.idle")).toBe(1);
  expect(app.shows(`${BAR} >> text:Tap to speak`)).toBe(true);
  expect(bar(app)).toMatchObject({ role: "button", name: "Tap to speak", selected: false, busy: false, disabled: false });

  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.recording");
  expect(heard(app)).toBe("voice");
  // Recording: the dot, the time, what a tap does, and the cross; selected, as the mic is.
  expect(app.count("id:chat-composer-speak-dot.pulsing")).toBe(1);
  expect(app.shows("id:chat-composer-speak-elapsed")).toBe(true);
  expect(app.texts()).toContain("0:07");
  expect(app.shows(`${BAR} >> text:Stop and transcribe`)).toBe(true);
  expect(bar(app)).toMatchObject({ role: "button", name: "Stop and transcribe", selected: true, busy: false });
  expect(app.count("label:Discard recording")).toBe(1);
  // No strip above the field, and no second row: the composer is as tall as before.
  expect(app.count(STRIP)).toBe(0);
  expect(heights(app)).toEqual([ONE]);
  // The live preview's words take the label's place; the name stays what a press does.
  await app.press("id:preview");
  await app.waitFor(`${BAR} >> text:book a table`);
  expect(app.count(`${BAR} >> text:Stop and transcribe`)).toBe(0);
  expect(bar(app).name).toBe("Stop and transcribe");

  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.transcribing");
  expect(heard(app)).toBe("voice,voice");
  // Transcribing: busy, the cross gone, and a tap does nothing.
  expect(bar(app)).toMatchObject({ role: "button", name: "Transcribing...", selected: false, busy: true });
  expect(app.count("id:chat-composer-speak-dot.still")).toBe(1);
  expect(app.count("label:Discard recording")).toBe(0);
  await app.press(BAR);
  await app.wait(50);
  expect(heard(app)).toBe("voice,voice");
  expect([app.count(STRIP), heights(app)]).toEqual([0, [ONE]]);

  // The words arrive: the field with the draft, nothing sent.
  await app.press("id:words");
  await app.waitFor(BAR, { state: "gone" });
  expect(app.value(INPUT)).toBe("book a table");
  expect(surface(app)).toBe("field");
  expect(heard(app)).toBe("voice,voice");
  // With a draft the mic adds more words, and its recording has the strip above the field, as in Text mode.
  await app.press(MIC);
  await app.waitFor(STRIP);
  expect(surface(app)).toBe("field");
});

test("the cross discards the recording, and the bar is idle again", async () => {
  const app = await openComposer();
  await settle(app);
  await app.press(BAR);
  await app.waitFor("label:Discard recording");
  await app.press("label:Discard recording");
  await app.waitFor("id:chat-composer-speak-state.idle");
  expect(heard(app)).toBe("voice,cancel");
  expect(surface(app)).toBe("bar");
  expect(heights(app)).toEqual([ONE]);
  // Nothing heard, or an error: the page's voice input goes back to idle, and so does the bar.
  await settle(app);
  await app.press(BAR);
  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.transcribing");
  await app.press("id:voice-idle");
  await app.waitFor("id:chat-composer-speak-state.idle");
  expect(surface(app)).toBe("bar");
  // And the draft is as it was: empty.
  await app.press("id:focus-typing");
  await app.waitFor(INPUT);
  expect(app.value(INPUT)).toBe("");
});

test("in Text mode a recording still expands the composer under its strip", async () => {
  const app = await openComposer();
  await app.press("id:toggle-voice-first");
  await app.waitFor(MIC);
  await app.press(MIC);
  await app.waitFor(STRIP);
  await app.waitUntil(() => !isOne(app));
  expect(app.count(BAR)).toBe(0);
});

test("on a narrow screen the bar says Stop, keeps its full name, and has the model picker's room", async () => {
  const app = await openComposer({ platform: "android", width: 390 });
  expect(app.count("id:chat-composer-profile")).toBe(0);
  await settle(app);
  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.recording");
  expect(app.shows(`${BAR} >> text:/^Stop$/`)).toBe(true);
  expect(bar(app).name).toBe("Stop and transcribe");
  expect(app.count("id:chat-composer-profile")).toBe(0);
  expect(heights(app)).toEqual([ONE]);
  // With the words in the draft the picker is back.
  await app.press(BAR);
  await app.press("id:words-quiet");
  await app.waitFor(BAR, { state: "gone" });
  expect(app.count("id:chat-composer-profile")).toBe(1);
});

test("reduced motion: the recording's dot does not pulse", async () => {
  const app = await openComposer({ reducedMotion: true });
  await settle(app);
  await app.press(BAR);
  await app.waitFor("id:chat-composer-speak-state.recording");
  expect([app.count("id:chat-composer-speak-dot.still"), app.count("id:chat-composer-speak-dot.pulsing")]).toEqual([1, 0]);
});

// A manual clock, and no animation for a step to run it through: the gaps are the test's own.
test("the bar takes no press for half a second after it comes, or after the page focuses it", async () => {
  const app = await openComposer({ clock: {}, reducedMotion: true });
  // Just there: a tap meant for the field it replaced records nothing.
  await app.press(BAR);
  await app.wait(SPEAK_GUARD_MS - 150);
  await app.press(BAR);
  expect(heard(app)).toBe("");
  await app.wait(200);
  await app.press(BAR);
  expect(heard(app)).toBe("voice");
  await app.press("label:Discard recording");
  expect(heard(app)).toBe("voice,cancel");

  // Focused by the page (after a send, on opening a topic): the second Enter of two is no press.
  await app.wait(SPEAK_GUARD_MS);
  await app.press("id:focus");
  await app.wait(20);
  expect(barFocused(app)).toBe(true);
  await app.keyboard.press("enter");
  await app.wait(SPEAK_GUARD_MS - 150);
  await app.keyboard.press("enter");
  expect(heard(app)).toBe("voice,cancel");
  await app.wait(200);
  await app.keyboard.press("enter");
  expect(heard(app)).toBe("voice,cancel,voice");
  await app.press("label:Discard recording");

  // Back after a draft was sent: the same.
  await app.press("id:words-quiet");
  await app.waitFor(BAR, { state: "gone" });
  await app.wait(SPEAK_GUARD_MS);
  await app.press("id:send");
  await app.waitFor(BAR);
  await app.press(BAR);
  expect(heard(app)).toBe("voice,cancel,voice,cancel");
  await app.wait(SPEAK_GUARD_MS + 50);
  await app.press(BAR);
  expect(heard(app)).toBe("voice,cancel,voice,cancel,voice");
});

test("the page's focus lands on the bar and never brings the field back; asking to type does", async () => {
  const app = await openComposer();
  // focus(): the bar takes it, the field stays under it, and a key typed lands nowhere.
  await app.press("id:focus");
  await app.wait(50);
  expect([surface(app), barFocused(app), await fieldFocused(app)]).toEqual(["bar", true, false]);
  expect(await keyLands(app)).toBe(false);
  expect(surface(app)).toBe("bar");
  // The handle's focused() is the text field's alone.
  expect(line(app, "field")).toBe("unfocused");

  // focus({ typing: true }): the field, focused, with the mic back in its place.
  await app.press("id:focus-typing");
  await app.waitFor(BAR, { state: "gone" });
  await app.wait(50);
  expect([surface(app), await fieldFocused(app)]).toEqual(["field", true]);
  expect([app.count(KEYBOARD), app.count(MIC)]).toEqual([0, 1]);
  expect(await keyLands(app)).toBe(true);
  expect(app.value(INPUT)).toBe("q");
  // Cleared while the person is at it, the empty field stays.
  await app.clear(INPUT);
  await app.wait(300);
  expect(surface(app)).toBe("field");
  // Left alone, it gives way to the bar again.
  await app.press("id:blur");
  await app.waitFor(BAR);
  expect(surface(app)).toBe("bar");
});

test("the keyboard button opens the field and focuses it; a send, or another conversation, ends the typing", async () => {
  const app = await openComposer();
  await app.press(KEYBOARD);
  await app.waitFor(BAR, { state: "gone" });
  await app.wait(50);
  expect([surface(app), await fieldFocused(app)]).toEqual(["field", true]);
  // No recording was started by it.
  expect(heard(app)).toBe("");

  // A send clears the draft: the bar is back, and the focus the field had is the bar's.
  await app.type(INPUT, "hello");
  await app.press("id:send");
  await app.waitFor(BAR);
  await app.wait(50);
  expect([surface(app), barFocused(app), await fieldFocused(app)]).toEqual(["bar", true, false]);
  expect(await keyLands(app)).toBe(false);

  // Another conversation: the person asked to type in the one before.
  await app.press(KEYBOARD);
  await app.waitFor(BAR, { state: "gone" });
  await app.wait(50);
  expect(await fieldFocused(app)).toBe(true);
  await app.press("id:scope");
  await app.waitFor(BAR);
  await app.wait(50);
  expect([surface(app), await fieldFocused(app)]).toEqual(["bar", false]);
});

test("a field the person typed in stays when Voice mode comes late; an untouched one gives way, and its focus moves to the bar", async () => {
  // As at startup: the field shows until the agent has answered about transcription.
  const open = async () => {
    const app = await openComposer();
    await app.press("id:toggle-voice-first");
    await app.waitFor(BAR, { state: "gone" });
    return app;
  };
  // Untouched, with the page's own focus: the bar replaces it and has the focus.
  let app = await open();
  await app.press("id:focus");
  await app.wait(50);
  expect(await fieldFocused(app)).toBe(true);
  await app.press("id:toggle-voice-first");
  await app.waitFor(BAR);
  await app.wait(50);
  expect([surface(app), barFocused(app), await fieldFocused(app)]).toEqual(["bar", true, false]);

  // Typed in (and emptied again): it stays, with its focus.
  app = await open();
  await app.type(INPUT, "h");
  await app.clear(INPUT);
  await app.press("id:toggle-voice-first");
  await app.wait(300);
  expect([surface(app), await fieldFocused(app)]).toEqual(["field", true]);

  // Pressed on the frame: it stays too.
  app = await open();
  await app.press("id:chat-composer-frame");
  await app.wait(50);
  await app.press("id:toggle-voice-first");
  await app.wait(300);
  expect([surface(app), await fieldFocused(app)]).toEqual(["field", true]);

  // Pressed directly on the input: it stays too.
  app = await open();
  await app.press(INPUT);
  await app.wait(50);
  await app.press("id:toggle-voice-first");
  await app.wait(300);
  expect([surface(app), await fieldFocused(app)]).toEqual(["field", true]);
});

for (const [device, options, button, focused] of [
  ["a desktop", { platform: "linux" }, "words", true],
  ["a touch screen", { platform: "android", width: 390 }, "words-quiet", false],
] as const) {
  test(`on ${device} the transcript ${focused ? "focuses the field, so Enter sends" : "goes into the draft without focusing the field"}`, async () => {
    const app = await openComposer(options);
    await settle(app);
    await app.press(BAR);
    await app.press(BAR);
    await app.waitFor("id:chat-composer-speak-state.transcribing");
    await app.press(`id:${button}`);
    await app.waitFor(BAR, { state: "gone" });
    await app.wait(50);
    expect(app.value(INPUT)).toBe("book a table");
    expect(await fieldFocused(app)).toBe(focused);
    // Where the focus did not move, a screen reader is told the words (a live region); not where it did.
    expect(app.texts().filter((text) => text === "book a table")).toHaveLength(focused ? 0 : 1);
    expect(app.count("id:chat-composer-announced")).toBe(1);
    // Nothing was sent by the words arriving.
    expect(heard(app)).toBe("voice,voice");
  });
}

test("while a voice conversation runs, or the composer is read-only, the bar takes no press", async () => {
  const app = await openComposer();
  await settle(app);
  await app.press("id:toggle-talk");
  await app.waitFor("id:chat-composer-talk-strip");
  expect(surface(app)).toBe("bar");
  expect(bar(app).disabled).toBe(true);
  await expect(app.press(BAR)).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  expect(heard(app)).toBe("");
  await app.press("id:toggle-talk");
  await app.waitFor("id:chat-composer-talk-strip", { state: "gone" });
  await app.press("id:toggle-disabled");
  await app.wait(50);
  expect(bar(app).disabled).toBe(true);
  expect(app.enabled(KEYBOARD)).toBe(false);
  await app.press("id:toggle-disabled");
  await app.wait(50);
  expect(bar(app).disabled).toBe(false);
});

test("under the bar the field is out of a screen reader's reach, and the bar is one button", async () => {
  const app = await openComposer();
  const names = (node: Node | null): string[] => (node ? [`${node.role ?? ""}:${node.name}`, ...(node.children ?? []).flatMap(names)] : []);
  const tree = names(app.accessibility("id:composer") as Node | null);
  expect(tree.filter((name) => name === "button:Tap to speak")).toHaveLength(1);
  expect(tree).toContain("button:Type instead");
  // The field's own name (its placeholder) is not in the tree, and no selector finds the field.
  expect(tree.filter((name) => name.endsWith(":Message"))).toEqual([]);
  expect([app.count(INPUT), app.count("label:Message")]).toEqual([0, 0]);
  // With the field showing it is there again.
  await app.press("id:focus-typing");
  await app.waitFor(INPUT);
  expect(names(app.accessibility("id:composer") as Node | null).filter((name) => name.endsWith(":Message"))).toHaveLength(1);
});

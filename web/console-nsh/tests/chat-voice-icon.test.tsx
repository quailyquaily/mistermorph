// The voice button: an outlined circle button (a ring, no fill, the plain glyphs' subtle microphone)
// while idle, red with the microphone in the colour written on red while it records (the same button
// still stops the recording, under its Stop label), Send's busy primary look while the recording is
// transcribed, and outlined again once it ends. Headless nsh has no image or style query, so the glyph carries a testID that
// names what it draws: `chat-composer-voice-icon.<icon>.<look>.<tint token>`; the looks' fills are
// checked on the circle buttons' classes. The fixture (tests/fixtures/voice-control-app.tsx) mounts
// the real ChatComposer; chat-voice.test.tsx and android-voice.test.tsx walk the same states
// through the real recording flows.
import { expect, open, test } from "nsh/test";
import { voiceButtonLook } from "../components/chat/ChatComposer";
import { circleButtonClass, circleIconColor, circleSolidTone } from "../components/ui";

const IDLE = "id:chat-composer-voice-icon.PhMicrophone.idle.subtle";
const RED = "id:chat-composer-voice-icon.PhMicrophone.recording.on-accent";
const BUSY = "id:chat-composer-voice-icon.PhMicrophone.busy.ink";
const LOOKS = [IDLE, RED, BUSY];
// The FT88 looks (a plain button, a muted or red microphone) are gone, and the filled primary one.
const OLD = ["primary.primary-foreground", "subtle", "danger", "plain-disabled-text", "primary.on-disabled", "recording.danger-disabled-text"].map((tint) => `id:chat-composer-voice-icon.PhMicrophone.${tint}`);

/** The glyph's colours in each theme (theme.json), as token() gives them: #rrggbbaa. */
const SUBTLE = { light: "#2c435cff", dark: "#c9cfd9ff" } as const;
const ON_ACCENT = { light: "#ffffffff", dark: "#0f141cff" } as const;

/** The one glyph the voice button draws now, and no other (and no Stop square). */
function expectLook(app: { count(selector: string): number }, look: string) {
  for (const other of LOOKS) expect(app.count(other)).toBe(other === look ? 1 : 0);
  for (const old of OLD) expect(app.count(old)).toBe(0);
  expect(app.count("id:chat-composer-voice-icon.PhStop.ink")).toBe(0);
}

test("idle, the voice button is an outlined circle, never Send's filled one; recording, a red one; neither hover reads as the other", () => {
  const classes = (value: string) => value.split(/\s+/).filter(Boolean);
  const idle = voiceButtonLook("idle");
  expect(idle).toEqual({ look: "idle", variant: "outlined", tint: "subtle", busy: false });
  // No voice state yet is idle.
  expect(voiceButtonLook(undefined)).toEqual(idle);
  // The glyph's colour is its variant's, never what is written on a fill.
  expect(idle.tint).toBe(circleIconColor(idle.variant));
  // The composer's own 38pt circle (`size="md"`), not the default round button's 44pt: a hairline
  // ring with nothing in it, and no solid finish.
  const outlined = classes(circleButtonClass({ size: "md", variant: idle.variant }));
  for (const c of ["size-[38px]", "rounded-full", "border", "border-line-soft", "bg-transparent", "hover:bg-hover", "active:bg-press"]) expect(outlined).toContain(c);
  for (const c of outlined) expect(/primary|destructive|danger/.test(c)).toBe(false);
  expect(circleSolidTone(idle.variant)).toBe(undefined);

  const recording = voiceButtonLook("recording");
  expect(recording).toEqual({ look: "recording", variant: "danger", tint: "on-accent", busy: false });
  const red = classes(circleButtonClass({ size: "md", variant: recording.variant }));
  // The same circle, red (the solid buttons' finish: its hover and pressed reds), never the primary ink.
  for (const c of ["size-[38px]", "rounded-full", "bg-danger", "border-danger-line", "hover:bg-danger-hover", "active:bg-danger-press"]) expect(red).toContain(c);
  for (const c of red) expect(/primary|ink|hover:bg-hover/.test(c)).toBe(false);

  const busy = voiceButtonLook("transcribing");
  expect(busy).toEqual({ look: "busy", variant: "plain", tint: "ink", busy: true });
});

// The light theme only: the dark palette's tints are not checked here any more.
for (const platform of ["linux", "android"] as const) {
  for (const colorScheme of ["light"] as ("light" | "dark")[]) {
    test(`${platform}, ${colorScheme}: the microphone on red while recording, the stop action and label kept, outlined again after`, async () => {
      const app = await open("./fixtures/voice-control-app.tsx", { width: 760, height: 600, locale: "en-US", platform, colorScheme });
      const report = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as { presses: number; tint: string };
      const presses = () => report().presses;
      await app.waitFor("id:chat-composer-voice");
      if (colorScheme === "dark") await app.press("id:set-dark");
      expectLook(app, IDLE);
      // The theme's subtle glyph, dark on the light composer, light on the dark one, and no fill.
      expect(report().tint).toBe(SUBTLE[colorScheme]);
      const fill = () => app.viewStyle("id:chat-composer-voice")?.backgroundColor;
      expect(fill()).toBe(undefined);
      expect(app.count("label:Voice input")).toBe(1);
      expect(app.enabled("id:chat-composer-voice")).toBe(true);
      expect(app.count("id:chat-composer-voice-beam")).toBe(0);

      await app.press("id:set-recording");
      expectLook(app, RED);
      // On red, in either theme.
      expect(report().tint).toBe(ON_ACCENT[colorScheme]);
      expect(fill()).toBe(colorScheme === "dark" ? "#f4a097ff" : "#b23b24ff");
      // Still the button that ends the recording, named for it.
      expect(app.count("label:Stop and transcribe")).toBe(1);
      expect(app.enabled("label:Stop and transcribe")).toBe(true);
      await app.press("label:Stop and transcribe");
      expect(presses()).toBe(1);

      // Transcribing: the busy primary button (as Send while sending), not red, not pressable.
      await app.press("id:set-transcribing");
      expectLook(app, BUSY);
      expect(app.enabled("id:chat-composer-voice")).toBe(false);
      expect(app.count("id:chat-composer-voice-beam")).toBe(1);

      await app.press("id:set-idle");
      expectLook(app, IDLE);
      expect(report().tint).toBe(SUBTLE[colorScheme]);
      await app.waitUntil(() => fill() === undefined);
      expect(app.count("id:chat-composer-voice-beam")).toBe(0);
      expect(app.count("label:Voice input")).toBe(1);

      // A disabled composer disables the button in either look: it keeps its microphone and look,
      // faded as every disabled control is (DISABLED_OPACITY).
      const faded = () => app.viewStyle("id:chat-composer-voice")?.opacity === 0.5;
      expect(faded()).toBe(false);
      await app.press("id:toggle-disabled");
      expectLook(app, IDLE);
      expect(faded()).toBe(true);
      expect(app.enabled("id:chat-composer-voice")).toBe(false);
      await app.press("id:set-recording");
      expectLook(app, RED);
      expect(faded()).toBe(true);
      expect(app.enabled("id:chat-composer-voice")).toBe(false);
      await app.press("id:toggle-disabled");
      expectLook(app, RED);
      expect(faded()).toBe(false);
      expect(app.enabled("id:chat-composer-voice")).toBe(true);
      await app.press("id:set-idle");
      expectLook(app, IDLE);
      expect(presses()).toBe(1);
    });
  }
}

// FT199: a running task changes neither the mic nor Send. The frame's beam travels; the mic stays
// (recording and transcribing as ever), and with a draft Send is Send, ready, sending on a press
// (lowering a touch keyboard), never Stop.
for (const platform of ["linux", "android"] as const) {
  test(`${platform}: while a task runs the mic and Send are as they are without one`, async () => {
    const app = await open("./fixtures/voice-control-app.tsx", { width: 760, height: 600, locale: "en-US", platform });
    const report = () =>
      JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as { presses: number; sends: { text: string; keyboardDismissed: boolean }[] };
    await app.waitFor("id:chat-composer-voice");
    await app.press("id:toggle-running");
    await app.waitFor("id:chat-composer-beam");
    expectLook(app, IDLE);
    expect(app.count("label:Voice input")).toBe(1);
    expect(app.enabled("id:chat-composer-voice")).toBe(true);

    await app.press("id:set-recording");
    expectLook(app, RED);
    await app.press("label:Stop and transcribe");
    expect(report().presses).toBe(1);
    await app.press("id:set-transcribing");
    expectLook(app, BUSY);
    await app.press("id:set-idle");
    expectLook(app, IDLE);

    await app.type("id:chat-composer-input", "one more thing");
    await app.waitUntil(() => app.count("id:chat-composer-send-icon.PhPaperPlaneTilt.ready") === 1);
    expect(app.count("label:Send Task")).toBe(1);
    expect(app.count("label:Stop Task")).toBe(0);
    expect(app.enabled("id:chat-composer-send")).toBe(true);
    await app.press("id:chat-composer-send");
    expect(report().sends).toEqual([{ text: "one more thing", keyboardDismissed: platform === "android" }]);
    // Sent, the beam still travels (the task still runs) and the mic is as it was.
    await app.waitUntil(() => app.value("id:chat-composer-input") === "");
    expect(app.count("id:chat-composer-beam")).toBe(1);
    await app.waitUntil(() => app.count(IDLE) === 1);
    expect(report().presses).toBe(1);
  });
}

// The mic and Send are side by side: with voice input both are there, whatever the draft and the
// voice state, and each takes its own presses; without it there is Send alone.
for (const platform of ["linux", "android"] as const) {
  test(`${platform}: with voice input the mic and Send are both there; without it Send alone`, async () => {
    const app = await open("./fixtures/voice-control-app.tsx", { width: 760, height: 600, locale: "en-US", platform });
    const report = () =>
      JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as { presses: number; sends: { text: string }[] };
    // Counted under their labels too: a control hidden from screen readers is not found by its label.
    const both = (voiceLabel = "Voice input") => {
      expect(app.count("id:chat-composer-voice")).toBe(1);
      expect(app.shows("id:chat-composer-voice")).toBe(true);
      expect(app.count(`label:${voiceLabel}`)).toBe(1);
      expect(app.count("id:chat-composer-send")).toBe(1);
      expect(app.shows("id:chat-composer-send")).toBe(true);
      expect(app.count("label:Send Task")).toBe(1);
      expect(app.count("id:chat-composer-voice-send")).toBe(0);
    };
    await app.waitFor("id:chat-composer-voice");
    both();
    expect(app.enabled("id:chat-composer-send")).toBe(false);
    expect(app.count("id:chat-composer-send-icon.PhPaperPlaneTilt.empty")).toBe(1);

    // With a draft the mic stays and is pressable, as Send is.
    await app.type("id:chat-composer-input", "a draft");
    await app.waitUntil(() => app.count("id:chat-composer-send-icon.PhPaperPlaneTilt.ready") === 1);
    both();
    await app.press("id:chat-composer-voice");
    expect(report().presses).toBe(1);
    expect(report().sends).toEqual([]);

    // Send stays while the mic records and the recording is transcribed.
    await app.press("id:set-recording");
    both("Stop and transcribe");
    await app.press("id:set-transcribing");
    both();
    expect(app.enabled("id:chat-composer-voice")).toBe(false);
    expect(app.enabled("id:chat-composer-send")).toBe(true);
    await app.press("id:set-idle");
    await app.press("id:chat-composer-send");
    expect(report().sends.map((sent) => sent.text)).toEqual(["a draft"]);
    expect(report().presses).toBe(1);
    await app.waitUntil(() => app.value("id:chat-composer-input") === "");
    both();

    // Without voice input: Send alone, empty or not.
    await app.press("id:toggle-voice");
    expect(app.count("id:chat-composer-voice")).toBe(0);
    expect(app.count("id:chat-composer-send")).toBe(1);
    await app.type("id:chat-composer-input", "typed");
    expect(app.count("id:chat-composer-voice")).toBe(0);
    expect(app.count("id:chat-composer-send")).toBe(1);
    await app.press("id:chat-composer-send");
    expect(report().sends.map((sent) => sent.text)).toEqual(["a draft", "typed"]);
    // And back.
    await app.press("id:toggle-voice");
    both();
  });
}

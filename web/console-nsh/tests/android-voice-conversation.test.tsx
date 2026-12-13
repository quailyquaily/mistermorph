// What a voice conversation needs of the Android app's host (lib/mobileHost.ts): the microphone's
// level while it records (feature "voiceLevel") and a speaker for the replies (feature
// "audioPlay"). The APK's native part (android/src: VoiceController, AudioController) answers
// `morph.voice.*` and `morph.audio.*` over nsh's host channel: here the test plays it, and a test
// entry (fixtures/android-talk-host-app.tsx) makes the calls through lib/platform as the
// conversation does.
import { expect, open, test } from "nsh/test";

type Handlers = Record<string, unknown>;

/** The native part, as the APK's MorphApplication answers it; `played` is every clip it was given. */
function nativeHost(overrides: Handlers = {}): Handlers {
  return {
    "morph.voice.support": "",
    "morph.voice.levels": true,
    "morph.voice.start": { ok: true, echoCancelled: true },
    "morph.voice.stop": null,
    "morph.voice.cancel": null,
    "morph.audio.play": { ok: true },
    "morph.audio.stop": null,
    ...overrides,
  };
}

/** A native part built before the conversation: it records, and knows nothing of levels or clips. */
const OLD_NATIVE: Handlers = { "morph.voice.support": "", "morph.voice.start": { ok: true }, "morph.voice.stop": null, "morph.voice.cancel": null };

async function openPhone(handlers: Handlers | null) {
  const app = await open("./fixtures/android-talk-host-app.tsx", {
    width: 390,
    height: 844,
    platform: "android",
    locale: "en-US",
    storage: {},
    host: handlers ? { handlers } : null,
  } as any);
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("features=")));
  return app;
}

const line = (app: { texts(): string[] }, start: string) => app.texts().find((text) => text.startsWith(start)) ?? "";
const named = (app: { host: { calls(): { name: string; data: unknown }[] } }, name: string) => app.host.calls().filter((call) => call.name === name);

test("the features follow what the native part answers", async () => {
  const app = await openPhone(nativeHost());
  expect(line(app, "features=")).toBe("features=voiceRecord,voiceLevel,audioPlay");
  expect(line(app, "can=")).toBe("can=record,levels,play");
  // Before the conversation: it records as before, and offers neither.
  const old = await openPhone(OLD_NATIVE);
  expect(line(old, "features=")).toBe("features=voiceRecord");
  expect(line(old, "can=")).toBe("can=record");
  // No native part at all (an APK `nsh package` built alone).
  const bare = await openPhone(null);
  expect(line(bare, "features=")).toBe("features=");
  // A speaker without a recorder plays; the level is the recorder's.
  const speaker = await openPhone({ "morph.audio.play": { ok: true }, "morph.audio.stop": null, "morph.voice.levels": true });
  expect(line(speaker, "features=")).toBe("features=audioPlay");
});

test("a recording started with level asks the native part for it, and its levels reach the app, as does whether it cancels the echo", async () => {
  const app = await openPhone(nativeHost());
  await app.press("id:start-level");
  await app.waitUntil(() => line(app, "said=").includes('started {"echoCancelled":true,"ok":true}'));
  expect(named(app, "morph.voice.start").map((call) => call.data)).toEqual([{ level: true }]);
  await app.host.send("morph.voice.level", { level: 0 });
  await app.host.send("morph.voice.level", { level: 0.25 });
  await app.host.send("morph.voice.level", { level: 1 });
  await app.waitUntil(() => line(app, "said=").includes("level 1"));
  expect(line(app, "said=")).toBe('said=started {"echoCancelled":true,"ok":true} | level 0 | level 0.25 | level 1');
  // Without `level` the native part is not asked to measure.
  await app.press("id:cancel");
  await app.press("id:start-plain");
  await app.waitUntil(() => named(app, "morph.voice.start").length === 2);
  expect(named(app, "morph.voice.start")[1].data).toEqual({ level: false });
  // One that is there for its level alone says so: the native part judges no microphone by it.
  await app.press("id:cancel");
  await app.press("id:start-level-only");
  await app.waitUntil(() => named(app, "morph.voice.start").length === 3);
  expect(named(app, "morph.voice.start")[2].data).toEqual({ level: true, levelOnly: true });
});

test("an older native part is never asked for the level", async () => {
  const app = await openPhone(OLD_NATIVE);
  await app.press("id:start-level");
  await app.waitUntil(() => named(app, "morph.voice.start").length === 1);
  expect(named(app, "morph.voice.start")[0].data).toEqual({ level: false });
  // Nor is a clip sent to it: the call fails in the app.
  await app.press("id:play-one");
  await app.waitUntil(() => line(app, "said=").includes("refused UklGRg== Playing audio is not available"));
  expect(named(app, "morph.audio.play").length).toBe(0);
});

test("a clip goes to the native part as it came, and its answer comes back", async () => {
  const answers: unknown[] = [{ ok: true }, { ok: false, error: "stopped" }, { ok: false, error: "The clip is not a WAV file." }, null];
  const app = await openPhone(nativeHost({ "morph.audio.play": () => answers.shift() }));
  // Asked once at boot, to hear that the native part plays.
  const probes = named(app, "morph.audio.stop").length;
  expect(probes).toBe(1);
  await app.press("id:play-one");
  await app.waitUntil(() => line(app, "said=").includes("played UklGRg=="));
  expect(named(app, "morph.audio.play").map((call) => call.data)).toEqual([{ data: "UklGRg==", type: "audio/wav" }]);
  expect(line(app, "said=")).toBe('said=played UklGRg== {"ok":true}');
  await app.press("id:play-two");
  await app.waitUntil(() => line(app, "said=").includes("played V0FWRQ=="));
  expect(line(app, "said=")).toContain('played V0FWRQ== {"ok":false,"error":"stopped"}');
  await app.press("id:play-one");
  await app.waitUntil(() => line(app, "said=").includes("not a WAV file"));
  expect(line(app, "said=")).toContain('{"ok":false,"error":"The clip is not a WAV file."}');
  // An answer that says nothing is a failure, not a clip that played.
  await app.press("id:play-two");
  await app.waitUntil(() => line(app, "said=").includes('"error":"failed"'));
  // Stop is the native part's to do: it answers the clip that plays.
  await app.press("id:stop");
  await app.waitUntil(() => named(app, "morph.audio.stop").length === probes + 1);
});

test("leaving the app silences the speaker as it ends the recording", async () => {
  const app = await openPhone(nativeHost());
  const probes = named(app, "morph.audio.stop").length;
  await app.press("id:start-level");
  await app.waitUntil(() => line(app, "said=").includes("started"));
  // A permission question only makes the app inactive: nothing ends.
  await app.setLifecycle("inactive");
  await app.setLifecycle("active");
  expect(named(app, "morph.audio.stop").length).toBe(probes);
  await app.setLifecycle("background");
  await app.waitUntil(() => named(app, "morph.audio.stop").length === probes + 1);
  expect(named(app, "morph.voice.cancel").length).toBeGreaterThan(0);
  await app.waitUntil(() => line(app, "said=").includes("ended background"));
});

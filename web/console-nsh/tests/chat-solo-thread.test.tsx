// A work thread's card in Solo (FT203): the whole card opens the thread, once, from any region and
// from the keyboard; it has one link, named after the thread and its state, with no control nested
// in it; the summary's own links and buttons (disabled ones too) do not open it; while the thread
// runs the border beam stands for the state mark, and every other state keeps its mark and words.
// tests/web/chat-solo-thread.test.tsx presses the same card in Chrome, where presses are hit-tested.
import { expect, open, test, type App } from "nsh/test";
import { SOLO_THREAD_SUMMARY_LINE_HEIGHT, SOLO_THREAD_SUMMARY_MAX_LINES } from "../components/chat/ChatSoloThread";
import { scalePoints } from "../lib/core/typography.js";

const CARD = "id:chat-solo-thread.card";
const SUMMARY = "id:chat-solo-thread.summary";

async function openCards(options: Record<string, unknown> = {}) {
  const app = await open("./fixtures/solo-thread-app.tsx", { width: 1000, height: 1600, locale: "en-US", platform: "linux", ...options } as any);
  await app.waitFor(`${CARD}.running`);
  return app;
}

/** What pressing `selector` opened, and then nothing. */
async function pressed(app: App, selector: string) {
  await app.press(selector);
  const line = app.texts().find((text) => text.startsWith("opened: ")) || "";
  await app.press("id:before");
  return line.slice("opened: ".length).split(";")[0];
}

/** Tabs until `selector` has its focus background; how many stops that took. */
async function tabTo(app: App, selector: string) {
  const rest = app.viewStyle(selector)?.backgroundColor;
  for (let stops = 1; stops <= 30; stops++) {
    await app.keyboard.press("tab");
    if (app.viewStyle(selector)?.backgroundColor !== rest) return stops;
  }
  throw new Error(`no focus on ${selector}`);
}

for (const [name, options] of [
  ["desktop", {}],
  ["phone", { width: 390, height: 1800, platform: "android" }],
] as const) {
  test(`${name}: every region of the card and of the summary opens the thread once`, async () => {
    const app = await openCards(options);
    for (const [card, opens] of [[`${CARD}.running`, "card"], [`${SUMMARY}.done`, "summary"]]) {
      for (const region of [
        "id:chat-solo-thread-title",
        "id:chat-solo-thread-workspace",
        `text:${opens === "card" ? "Work thread started" : "Work thread done"}`,
        "id:chat-solo-participant-name",
        // An ended thread's worker has ended with it.
        `id:chat-solo-participant.subagent.${opens === "card" ? "running" : "done"}`,
      ]) {
        expect(await pressed(app, `${card} >> ${region}`)).toBe(opens);
      }
    }
    expect(await pressed(app, `${SUMMARY}.done >> id:chat-solo-thread-state.done`)).toBe("summary");
    expect(await pressed(app, `${SUMMARY}.done >> text:/plain words/`)).toBe("summary");
  });
}

test("there is no separate button; each card has one link, named after the thread and its state", async () => {
  const app = await openCards();
  expect(app.count("id:chat-solo-thread-open")).toBe(0);
  expect(app.count("text:Open thread")).toBe(0);
  expect(app.count("role:link[Open thread: Build report, Running]")).toBe(1);
  expect(app.count("role:link[Open thread: Build report, Done]")).toBe(1);
  // Beside the content, not around it: nothing is in the link.
  expect(app.count("id:chat-solo-thread-link >> id:chat-solo-thread-title")).toBe(0);
  expect(app.count("id:chat-solo-thread-link >> id:chat-code-copy")).toBe(0);
  // The participants are no controls, and the card is a group.
  expect(app.count("id:chat-solo-participants >> role:button")).toBe(0);
  expect(app.count("id:chat-solo-participants >> role:link")).toBe(0);
  expect(app.count("role:group[Work thread started: Build report, Running]")).toBe(1);
  expect(app.count("role:group[Work thread done: Build report, Done]")).toBe(1);
});

test("the card is one Tab stop with a focus style, and Enter and Space open it", async () => {
  const app = await openCards();
  const link = `${CARD}.running >> id:chat-solo-thread-link`;
  const rest = app.viewStyle(link)?.backgroundColor;
  await tabTo(app, link);
  await app.keyboard.press("enter");
  await app.waitFor("text:/^opened: card;/");
  await app.keyboard.press("space");
  await app.waitFor("text:/^opened: card card;/");
  // The next stop is the summary's link: the cards themselves are none.
  expect(await tabTo(app, `${SUMMARY}.done >> id:chat-solo-thread-link`)).toBe(1);
  expect(app.viewStyle(link)?.backgroundColor).toBe(rest);
  await app.keyboard.press("enter");
  await app.waitFor("text:/^opened: card card summary;/");
});

test("the summary's links and buttons act alone, and a disabled one opens nothing", async () => {
  const app = await openCards();
  const summary = `${SUMMARY}.done`;
  expect(await pressed(app, `${summary} >> id:chat-code-copy`)).toBe("none");
  await app.waitFor("text:/tickets: 0$/");
  // The code block itself is the card's.
  expect(await pressed(app, `${summary} >> id:chat-code-block`)).toBe("summary");
  // Artifact cards inside a summary keep their own presses (disabled ones too).
  await app.press("id:summary-artifacts");
  await app.waitFor(`${summary} >> text:report.html`);
  expect(await pressed(app, `${summary} >> id:chat-artifact >> nth=0 >> label:Expand preview`)).toBe("none");
  await app.waitFor("text:/tickets: 1$/");
  expect(await pressed(app, `${summary} >> text:report.html`)).toBe("none");
  // Disabled: its press would go to the card, were the artifact card not keeping its own.
  expect(app.enabled(`${summary} >> id:chat-artifact >> nth=1 >> label:Fullscreen preview`)).toBe(false);
  await expect(app.press(`${summary} >> id:chat-artifact >> nth=1 >> label:Fullscreen preview`)).rejects.toMatchObject({ code: "ERR_NSH_TEST_DISABLED" });
  expect(app.shows("text:/^opened: none;/")).toBe(true);
  expect(await pressed(app, `${summary} >> text:report.bin`)).toBe("none");
});

for (const reducedMotion of [false, true]) {
  test(`the beam stands for running, and goes when the state changes${reducedMotion ? " (reduced motion)" : ""}`, async () => {
    const app = await openCards({ reducedMotion });
    expect(app.count("id:chat-solo-thread-beam")).toBe(1);
    expect(app.shows(`${CARD}.running >> id:chat-solo-thread-beam`)).toBe(true);
    // No mark and no words for it at the right; its name keeps the state.
    expect(app.count("id:chat-solo-thread-state.running")).toBe(0);
    expect(app.texts()).not.toContain("Running");
    for (const [state, words] of [
      ["waiting", "Waiting for you"],
      ["done", "Done"],
      ["failed", "Failed"],
      ["canceled", "Stopped"],
    ] as const) {
      await app.press(`id:state-${state}`);
      await app.waitFor(`${CARD}.${state}`);
      expect(app.count("id:chat-solo-thread-beam")).toBe(0);
      // An icon, with the state's words as its label, not on the card.
      expect(app.count(`${CARD}.${state} >> id:chat-solo-thread-state.${state}`)).toBe(1);
      expect(app.shows(`${CARD}.${state} >> text:${words}`)).toBe(false);
      expect(app.count(`role:link[Open thread: Build report, ${words}]`)).toBeGreaterThan(0);
      expect(await pressed(app, `${CARD}.${state} >> id:chat-solo-thread-title`)).toBe("card");
      // Running again, it is back.
      await app.press("id:state-running");
      await app.waitFor("id:chat-solo-thread-beam");
      expect(app.count(`id:chat-solo-thread-state.${state}`)).toBe(state === "done" ? 1 : 0);
    }
  });
}

test("a summary never has the beam, however its thread ended", async () => {
  const app = await openCards();
  for (const [state, kicker] of [["done", "Work thread done"], ["failed", "Work thread failed"], ["canceled", "Work thread stopped"]]) {
    await app.press(`id:ended-${state}`);
    await app.waitFor(`${SUMMARY}.${state} >> id:chat-solo-thread-state.${state}`);
    expect(app.shows(`${SUMMARY}.${state} >> text:${kicker}`)).toBe(true);
    expect(app.count(`${SUMMARY}.${state} >> id:chat-solo-thread-beam`)).toBe(0);
  }
});

test("a thread with an avatar: its logo heads the card in place of the split, and its name says what happened", async () => {
  const app = await openCards();
  expect(app.count("id:chat-solo-thread-avatar")).toBe(0);
  await app.press("id:avatar");
  await app.waitFor("id:chat-solo-thread-avatar");
  expect(app.count("id:chat-solo-thread-avatar")).toBe(2);
  expect(app.count("text:Frost Fox started")).toBe(1);
  expect(app.count("text:Frost Fox is done")).toBe(1);
  expect(app.count("role:group[Frost Fox started: Build report, Running]")).toBe(1);
  expect(app.count("role:group[Frost Fox is done: Build report, Done]")).toBe(1);
  await app.press("id:ended-failed");
  await app.waitFor("text:Frost Fox failed");
  // Without it, as before.
  await app.press("id:avatar");
  await app.waitFor("text:Work thread started");
  expect(app.count("id:chat-solo-thread-avatar")).toBe(0);
});

test("a thread with a model profile shows it alongside its workspace, and pressing it opens the thread", async () => {
  const app = await openCards();
  expect(app.count("id:chat-solo-thread-model-profile")).toBe(0);
  await app.press("id:model-profile");
  await app.waitFor("id:chat-solo-thread-model-profile");
  expect(app.count("id:chat-solo-thread-model-profile")).toBe(2);
  expect(app.count(`${CARD}.running >> id:chat-solo-thread-model-profile`)).toBe(1);
  expect(app.count(`${SUMMARY}.done >> id:chat-solo-thread-model-profile`)).toBe(1);
  expect(app.shows(`${CARD}.running >> text:cheap`)).toBe(true);
  expect(app.shows(`${SUMMARY}.done >> text:cheap`)).toBe(true);
  expect(await pressed(app, `${CARD}.running >> id:chat-solo-thread-model-profile`)).toBe("card");
  expect(await pressed(app, `${SUMMARY}.done >> id:chat-solo-thread-model-profile`)).toBe("summary");
  // Without it, omitted as before.
  await app.press("id:model-profile");
  await app.waitFor("id:chat-solo-thread-model-profile", { state: "gone" });
});

test("summary body matches card title font size, clips at 6 lines with fade when overflowing, and stays clickable", async () => {
  const app = await openCards();
  const summary = `${SUMMARY}.done`;
  const round2 = (n: number) => Math.round(n * 100) / 100;
  // Running card has no summary body wrapper.
  expect(app.count(`${CARD}.running >> id:chat-solo-thread-summary-body`)).toBe(0);
  expect(app.count(`${CARD}.running >> id:chat-solo-thread-summary-body.clamped`)).toBe(0);

  // Short summary: matches title font size, fits without clamping.
  await app.press("id:summary-short");
  await app.waitFor(`${summary} >> id:chat-solo-thread-summary-body`);
  const titleSelector = `${summary} >> id:chat-solo-thread-title >> text:Build report`;
  const titleSize = round2(app.spanStyle(titleSelector).fontSize);
  const bodySize = round2(app.spanStyle(`${summary} >> text:/Short summary first line/`).fontSize);
  expect(titleSize).toBe(14);
  expect(bodySize).toBe(titleSize);
  const shortBox = app.layout(`${summary} >> id:chat-solo-thread-summary-body`);
  const expectedMax = SOLO_THREAD_SUMMARY_LINE_HEIGHT * SOLO_THREAD_SUMMARY_MAX_LINES;
  expect(shortBox?.height ?? 0).toBeGreaterThan(0);
  expect(shortBox?.height ?? 0).toBeLessThan(expectedMax);
  expect(app.count(`${summary} >> id:chat-solo-thread-summary-body.clamped`)).toBe(0);

  // Long summary: clamped to 6 lines, overflow clipped, card still opens on press.
  await app.press("id:summary-long");
  const clamped = `${summary} >> id:chat-solo-thread-summary-body.clamped`;
  await app.waitFor(clamped);
  const headingSize = round2(app.spanStyle(`${summary} >> text:Summary heading`).fontSize);
  const longBodySize = round2(app.spanStyle(`${summary} >> text:/Line one of the detailed/`).fontSize);
  expect(headingSize).toBe(titleSize);
  expect(longBodySize).toBe(titleSize);
  expect(Math.round(app.layout(clamped)?.height ?? 0)).toBe(expectedMax);
  expect(app.shows(`${summary} >> text:/Line nine at the very end/`)).toBe(false);
  expect(await pressed(app, `${summary} >> text:/Line one of the detailed/`)).toBe("summary");

  // Font size scaling: title, body, and 6-line clamp max-height scale together.
  await app.press("id:font-level-4");
  const expectedScaledSize = scalePoints(14, 4);
  const expectedScaledMax = Math.ceil(scalePoints(SOLO_THREAD_SUMMARY_LINE_HEIGHT, 4) * SOLO_THREAD_SUMMARY_MAX_LINES);
  await app.waitFor(clamped);
  expect(round2(app.spanStyle(titleSelector).fontSize)).toBe(expectedScaledSize);
  expect(round2(app.spanStyle(`${summary} >> text:/Line one of the detailed/`).fontSize)).toBe(expectedScaledSize);
  expect(Math.round(app.layout(clamped)?.height ?? 0)).toBe(expectedScaledMax);
});

test("android fallback fade overlay renders when summary overflows", async () => {
  const app = await openCards({ width: 390, height: 1800, platform: "android" });
  const summary = `${SUMMARY}.done`;
  await app.press("id:summary-long");
  await app.waitFor(`${summary} >> id:chat-solo-thread-summary-body.clamped`);
  expect(app.count(`${summary} >> id:chat-solo-thread-summary-fade`)).toBe(1);
  expect(await pressed(app, `${summary} >> text:/Line one of the detailed/`)).toBe("summary");
});

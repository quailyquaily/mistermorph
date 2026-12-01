// A coder's output in the detail panel is drawn on the same dark terminal as the reply's progress
// (components/chat/ChatTerminal.tsx): the same surface, and the same text styles for what was
// printed, errors, labels and the empty state. Headless runs cannot read a view's background, so
// the surface is the shared `chat-terminal` view and the text is compared by its resolved style.
import { expect, test, type App } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
// When the coder last printed, as its answer's head shows it (local time).
const ANSWERED = new Date(2026, 10, 16, 7, 38, 29).toISOString();
const NO_WORKSPACE = { body: { workspace: { workspace_dir: "", source: "none" } } };

const TASK = {
  id: "t1",
  task: "Build the site",
  topic_id: "topic-1",
  created_at: NOW,
  started_at: NOW,
  status: "running",
  result: {
    activity: {
      history: [
        { id: "a1", kind: "tool", name: "bash", status: "done", args: { cmd: "make" }, output: "progress printed this", at: NOW },
        { id: "a2", kind: "tool", name: "read_file", status: "failed", error: "progress failed here" },
        // A task saved before progress stopped repeating a coder's output still carries it.
        { id: "a3", kind: "tool", name: "coder", status: "running", args: { coder: "codex" }, output: "coder printed this", at: NOW },
      ],
      workers: [
        {
          id: "w1",
          name: "Curie",
          name_index: 1,
          profile_image_index: 0,
          kind: "coder",
          status: "running",
          output: "coder printed this",
          at: ANSWERED,
          processes: [{ pid: 4242, program: "codex" }],
        },
        { id: "w2", name: "Hopper", name_index: 2, profile_image_index: 1, kind: "coder", status: "running" },
        { id: "w3", name: "Lovelace", name_index: 3, profile_image_index: 2, kind: "coder", status: "failed", error: "coder failed here", output: "half done" },
      ],
    },
  },
};

const API = {
  "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/tasks": (request: ApiRequest) => ({ body: { items: request.uri?.includes("topic_id=topic-1") ? [TASK] : [] } }),
  "GET /proxy:/tasks/t1": { body: TASK },
  "GET /proxy:/topic/topic-1/metadata": NO_WORKSPACE,
};

const TERMINAL = {
  note: "#e8eef5d1",
  muted: "#d5e0ecb2",
  error: "#e08a9e",
  // TerminalText.tsx's NEON: a kind chip (TOOL, CODER) and a number.
  chip: "#5ce1e6",
  number: "#7ee787",
};

function style(app: App, selector: string) {
  const { color, fontSize, fontWeight, italic } = app.spanStyle(selector);
  return { color: color.toLowerCase(), fontSize, fontWeight, italic };
}

async function openWorker(app: App, label: string) {
  await app.press(`label:${label}`);
  await app.waitFor("id:chat-detail-worker >> id:chat-terminal >> id:chat-worker-output");
}

test("a coder's output, empty output and error are drawn on the progress terminal in its text styles", async () => {
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: API });
  await app.waitFor("id:chat-status-card");

  // Progress: the reference.
  await app.press("id:chat-status-activity");
  await app.waitFor("id:chat-detail-activity >> id:chat-terminal");
  const printed = style(app, "id:chat-terminal >> text:progress printed this");
  const failed = style(app, "id:chat-terminal >> text:progress failed here");
  const chip = style(app, "id:chat-terminal >> text:TOOL >> nth=0");
  expect(printed.color).toBe(TERMINAL.note);
  // The coder's call is listed, without what the coder printed: that is its worker's.
  expect(app.shows("id:chat-detail-activity >> text:coder")).toBe(true);
  expect(app.shows("id:chat-detail-activity >> text:coder printed this")).toBe(false);
  expect(failed.color.slice(0, 7)).toBe(TERMINAL.error);
  expect(chip.color.slice(0, 7)).toBe(TERMINAL.chip);

  // A coder with output: on the terminal, its output styled as progress's printed output, its
  // kind as progress's kind chip; its PID still there, the number in its own colour.
  await openWorker(app, "Curie · Coder · Running");
  expect(app.count("id:chat-detail-panel >> id:chat-terminal")).toBe(1);
  expect(style(app, "id:chat-terminal >> text:coder printed this")).toEqual(printed);
  expect(style(app, "id:chat-terminal >> text:CODER")).toEqual(chip);
  expect(style(app, "id:chat-terminal >> text:codex PID 4242").color).toBe(TERMINAL.muted);
  expect(style(app, "id:chat-terminal >> text:4242").color.slice(0, 7)).toBe(TERMINAL.number);
  // What it printed is headed OUTPUT, apart from its answer (none yet: it runs).
  expect(style(app, "id:chat-terminal >> text:OUTPUT").color).toBe(TERMINAL.muted);
  expect(app.shows("id:chat-worker-answer >> text:Running…")).toBe(true);
  // Its answer's head carries the time, at its end.
  expect(app.shows("id:chat-worker-answer-head >> text:07:38:29")).toBe(true);

  // A coder with nothing printed yet: its answer is that it runs, in the muted text.
  await openWorker(app, "Hopper · Coder · Running");
  expect(style(app, "id:chat-worker-answer >> text:Running…").color).toBe(TERMINAL.muted);
  expect(app.shows("id:chat-terminal >> text:OUTPUT")).toBe(false);

  // A failed coder: what it printed under OUTPUT, then its error as its answer, in progress's
  // error style; its state tag says FAIL.
  await openWorker(app, "Lovelace · Coder · Failed");
  expect(style(app, "id:chat-worker-answer >> text:coder failed here")).toEqual(failed);
  expect(style(app, "id:chat-terminal >> text:half done")).toEqual(printed);
  expect(style(app, "id:chat-terminal >> text:OUTPUT").color).toBe(TERMINAL.muted);
  expect(app.texts()).toContain("[FAIL]");
});

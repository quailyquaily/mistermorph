import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

test("Plugin Showcase uses native controls and the existing Canvas action and confirmation flow", async () => {
  const items = [
    { id: "open", title: "Open Plugin Showcase", done: true },
    { id: "add", title: "Add a task of your own", done: false },
    { id: "filter", title: "Switch to the Done tab", done: false },
    { id: "chat", title: "Open this list beside a chat", done: false },
  ];
  const canvas = {
    runtime: "0.10.1", module: "example", id: "showcase", type: "native", name: "Plugin Showcase", surface: "both", entry: "canvas/Page.tsx",
    actions: ["add", "set_done", "clear_done"].map((name) => ({ name, has_entry: true, confirm: name === "clear_done" })),
    state: { items }, state_revision: "0",
  };
  let revision = 0;
  const { app } = await openConsole({
    runtime: "desktop", features: ["nativeCanvas"],
    location: "/e/default/plugins/showcase",
    api: {
      "GET /settings/plugins/canvas": { body: canvas },
      "GET /settings/plugins/canvas/state": () => ({ body: { state: { items }, state_revision: String(revision) } }),
      "POST /settings/plugins/canvas/action": ({ json }) => {
        if (json.action === "add") items.unshift({ id: "new", title: json.args.title, done: false });
        if (json.action === "set_done") items.find((item) => item.id === json.args.id)!.done = json.args.done;
        if (json.action === "clear_done") items.splice(0, items.length, ...items.filter((item) => !item.done));
        return { body: { ran: true, canvas_state: { state: { items }, state_revision: String(++revision) } } };
      },
    },
  });
  const panel = "id:plugin-canvas-native";
  await app.waitFor(panel);
  expect(app.count("id:plugin-canvas-web")).toBe(0);
  expect(app.nativeProps(panel)?.props).toEqual({ source: "example" });
  const send = (message: object) => app.nativeEvent(panel, "message", JSON.stringify(message));
  await send({ type: "ready" });
  await send({ type: "media_play", kind: "audio", src: "data:audio/wav;base64,QQ==" });
  await app.waitFor("id:plugin-canvas-media");
  await send({ type: "media_stop" });
  expect(app.count("id:plugin-canvas-media")).toBe(0);
  await send({ action: "add", args: { title: "Ship a plugin" } });
  await send({ action: "set_done", args: { id: "new", done: true } });
  expect(items[0].done).toBe(true);
  await send({ action: "clear_done", args: {} });
  await app.waitFor("text:Run “clear_done”?");
  expect(revision).toBe(2);
});

test("a client without native support cannot open a WebView even with HTML in the response", async () => {
  const { app } = await openConsole({
    location: "/e/default/plugins/showcase",
    api: {
      "GET /settings/plugins/canvas": { body: {
        id: "showcase", type: "native", entry: "canvas/Other.tsx", html: "<p>Fallback</p>", surface: "both",
        actions: ["add", "set_done", "clear_done"].map((name) => ({ name, has_entry: true, confirm: name === "clear_done" })),
      } },
    },
  });
  await app.waitFor("id:plugin-canvas-unsupported");
  expect(app.count("id:plugin-canvas-web")).toBe(0);
  expect(app.count("id:showcase")).toBe(0);
});

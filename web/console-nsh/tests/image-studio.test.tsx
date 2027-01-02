import type { LayoutTreeNode } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { normalizeCanvas, normalizeCanvasState, openCanvasSession } from "../lib/pluginCanvas";
import { openConsole } from "./harness";

// Valid 1x1 PNG data URLs so nsh decodes actual raster image dimensions in headless tests.
const THUMB_DATA_URL =
  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";
const PREVIEW_DATA_URL =
  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAEklEQVR42mNk+M9QzwAEjDAGACCDAv8cI7IoAAAAAElFTkSuQmCC";

const STUDIO_ACTIONS = [
  { name: "refresh", has_entry: true, confirm: false },
  { name: "preview", has_entry: true, confirm: false },
  { name: "generate", has_entry: true, confirm: false },
  { name: "edit", has_entry: true, confirm: false },
  { name: "clear_history", has_entry: true, confirm: true },
  { name: "generate_in_chat", has_entry: false, confirm: false },
  { name: "edit_in_chat", has_entry: false, confirm: false },
];

interface StudioGalleryItem {
  id: string;
  path: string;
  mime_type: string;
  bytes: number;
  width?: number;
  height?: number;
  missing?: boolean;
  thumbnail_data_url?: string;
  preview_data_url?: string;
  source: string;
  parent_ids?: string[];
  prompt?: string;
  revised_prompt?: string;
  provider?: string;
  model?: string;
  created_at: string;
}

interface StudioCanvasState {
  status?: {
    configured?: boolean;
    profile?: string;
    provider?: string;
    model?: string;
    error?: string;
  };
  items?: StudioGalleryItem[];
  preview_id?: string;
  selected_id?: string;
  refreshed_at?: string;
}

function findTreeNode(nodes: LayoutTreeNode[], testID: string): LayoutTreeNode | null {
  for (const node of nodes) {
    if (node.testID === testID) return node;
    const found = findTreeNode(node.children, testID);
    if (found) return found;
  }
  return null;
}

async function openStudioPage(options: {
  chat?: boolean;
  initialState: StudioCanvasState;
  onAction?: (
    action: string,
    args: Record<string, unknown>,
    currentState: StudioCanvasState,
  ) => StudioCanvasState | Promise<StudioCanvasState>;
}) {
  let revision = 1;
  let currentState: StudioCanvasState = options.initialState;
  const sentActions: { action: string; args: Record<string, unknown> }[] = [];

  const canvas = normalizeCanvas({
    id: "image-studio",
    name: "Image Studio",
    type: "native",
    surface: "both",
    entry: "canvas/Page.tsx",
    capabilities: ["image"],
    actions: STUDIO_ACTIONS,
    state: currentState,
    state_revision: `r${revision}`,
  });

  const outbox: string[] = [];

  const session = openCanvasSession({
    canvas,
    chat: options.chat ?? false,
    pollMs: 60_000,
    confirm: async () => true,
    readState: async () => ({
      state: currentState,
      revision: `r${revision}`,
      problem: "",
    }),
    sendAction: async (action, args) => {
      sentActions.push({ action, args });
      if (options.onAction) {
        currentState = await options.onAction(action, args, currentState);
        revision += 1;
      }
      return {
        taskId: "",
        state: normalizeCanvasState({
          state: currentState,
          state_revision: `r${revision}`,
        }),
      };
    },
  });

  session.attach((raw) => {
    outbox.push(raw);
  });

  const app = await open("./fixtures/image-studio-canvas/App.tsx", {
    width: 1180,
    height: 860,
    platform: "linux",
    locale: "en-US",
    host: {
      handlers: {
        "canvas.message": (raw: unknown) => {
          session.receive(raw);
          return null;
        },
      },
    },
  });

  const flush = async () => {
    for (let turn = 0; turn < 8; turn++) {
      await new Promise((resolve) => setTimeout(resolve, 0));
      if (outbox.length === 0) break;
      while (outbox.length > 0) {
        const next = outbox.shift()!;
        await app.host.send("canvas.message", next);
      }
    }
  };

  await flush();
  await app.waitFor("id:image-studio-page");
  const stop = async () => {
    session.close();
    outbox.length = 0;
  };
  return { app, flush, stop, sentActions };
}

test("standalone Image Studio (inChat=false) renders composer, direct generate workflow, and empty-state guidance", async () => {
  let holdResolve: (() => void) | null = null;
  const { app, flush, stop, sentActions } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: true, provider: "openai", model: "gpt-image-1", profile: "painter" },
      items: [],
    },
    onAction: async (action, args, prev) => {
      if (action === "generate") {
        await new Promise<void>((resolve) => {
          holdResolve = resolve;
        });
        const created: StudioGalleryItem = {
          id: "img_gen_1",
          path: "file_cache_dir/images/20270102-sunset.png",
          mime_type: "image/png",
          bytes: 40960,
          width: 1024,
          height: 1024,
          thumbnail_data_url: THUMB_DATA_URL,
          preview_data_url: PREVIEW_DATA_URL,
          source: "image_generate",
          prompt: String(args.prompt || ""),
          revised_prompt: "golden hour alpine cabin watercolor",
          provider: "openai",
          model: "gpt-image-1",
          created_at: "2027-01-02T11:30:00Z",
        };
        return {
          ...prev,
          selected_id: created.id,
          items: [created],
        };
      }
      return prev;
    },
  });

  // Always-visible Studio Composer in standalone mode (chat=false).
  expect(app.shows("id:image-studio-composer")).toBe(true);
  expect(app.shows("id:image-studio-prompt")).toBe(true);
  expect(app.shows("id:image-studio-submit")).toBe(true);
  expect(app.shows("id:image-studio-mode >> text:New Image")).toBe(true);
  expect(app.shows("id:image-studio-empty")).toBe(true);
  expect(app.enabled("id:image-studio-submit")).toBe(false);

  // Typing a prompt enables Generate; submitting calls direct `generate` action (never needing a chat topic).
  await app.type("id:image-studio-prompt", "watercolor alpine cabin");
  expect(app.enabled("id:image-studio-submit")).toBe(true);

  await app.press("id:image-studio-submit");
  await app.waitFor("id:image-studio-progress");
  expect(app.enabled("id:image-studio-submit")).toBe(false);
  expect(sentActions).toEqual([{ action: "generate", args: { prompt: "watercolor alpine cabin" } }]);

  // Complete generation: state updates immediately, selects new item, and renders real <Image> nodes.
  holdResolve!();
  await flush();
  await app.waitFor("id:image-studio-item-img_gen_1");
  await app.waitFor("id:image-studio-preview-image");
  expect(app.value("id:image-studio-prompt")).toBe("");

  const tree = app.layoutTree();
  const thumbNode = findTreeNode(tree, "image-studio-thumb-img_gen_1");
  const previewNode = findTreeNode(tree, "image-studio-preview-image");
  expect(thumbNode?.type).toBe("image");
  expect((thumbNode?.frame.width ?? 0) > 0 && (thumbNode?.frame.height ?? 0) > 0).toBe(true);
  expect(previewNode?.type).toBe("image");
  expect((previewNode?.frame.width ?? 0) > 0 && (previewNode?.frame.height ?? 0) > 0).toBe(true);

  // Primary card shows prompt without raw ID or filesystem path; path is tucked behind collapsible toggle.
  expect(app.shows("id:image-studio-detail-prompt")).toBe(true);
  expect(app.shows("id:image-studio-detail >> text:watercolor alpine cabin")).toBe(true);
  expect(app.count("id:image-studio-detail-path")).toBe(0);
  await app.press("id:image-studio-path-toggle");
  await app.waitFor("id:image-studio-detail-path");
  expect(app.shows("id:image-studio-detail >> text:file_cache_dir/images/20270102-sunset.png")).toBe(true);

  // Distinct revised prompt is collapsible.
  expect(app.count("id:image-studio-detail-revised")).toBe(0);
  await app.press("id:image-studio-revised-toggle");
  await app.waitFor("id:image-studio-detail-revised");
  expect(app.shows("id:image-studio-detail >> text:golden hour alpine cabin watercolor")).toBe(true);

  await stop();
});

test("Edit this image switches composer to explicit Edit mode with source chip, × returns to New Image, and parent lineage jumps to source", async () => {
  const first: StudioGalleryItem = {
    id: "img_first",
    path: "file_cache_dir/images/first.png",
    mime_type: "image/png",
    bytes: 20480,
    width: 800,
    height: 600,
    thumbnail_data_url: THUMB_DATA_URL,
    preview_data_url: PREVIEW_DATA_URL,
    source: "image_generate",
    prompt: "red lighthouse on rocky coast",
    revised_prompt: "red lighthouse on rocky coast",
    provider: "openai",
    model: "gpt-image-1",
    created_at: "2027-01-02T10:00:00Z",
  };
  const second: StudioGalleryItem = {
    id: "img_second",
    path: "file_cache_dir/images/second.png",
    mime_type: "image/png",
    bytes: 24576,
    width: 800,
    height: 600,
    thumbnail_data_url: THUMB_DATA_URL,
    preview_data_url: PREVIEW_DATA_URL,
    source: "image_generate",
    prompt: "quiet bamboo courtyard",
    provider: "openai",
    model: "gpt-image-1",
    created_at: "2027-01-02T10:05:00Z",
  };

  const { app, flush, stop, sentActions } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: true, provider: "openai", model: "gpt-image-1" },
      items: [first, second],
    },
    onAction: (action, args, prev) => {
      if (action === "edit") {
        const edited: StudioGalleryItem = {
          id: "img_edited_1",
          path: "file_cache_dir/images/edited.png",
          mime_type: "image/png",
          bytes: 30720,
          width: 800,
          height: 600,
          thumbnail_data_url: THUMB_DATA_URL,
          preview_data_url: PREVIEW_DATA_URL,
          source: "image_edit",
          parent_ids: ["img_second"],
          prompt: String(args.prompt || ""),
          provider: "openai",
          model: "gpt-image-1",
          created_at: "2027-01-02T10:10:00Z",
        };
        return {
          ...prev,
          selected_id: edited.id,
          items: [edited, ...(prev.items ?? [])],
        };
      }
      return prev;
    },
  });

  // Identical revised_prompt is not shown.
  expect(app.count("id:image-studio-revised-toggle")).toBe(0);
  // Default mode is New Image — never implicitly editing visible()[0].
  expect(app.count("id:image-studio-edit-source")).toBe(0);
  expect(app.shows("id:image-studio-mode >> text:New Image")).toBe(true);

  // Select second item and test Reuse prompt.
  await app.press("id:image-studio-item-img_second");
  await app.press("id:image-studio-reuse-prompt");
  expect(app.value("id:image-studio-prompt")).toBe("quiet bamboo courtyard");
  expect(app.count("id:image-studio-edit-source")).toBe(0);

  // Click "Edit this image" -> switches to Edit mode with source chip + thumbnail.
  await app.press("id:image-studio-edit-this");
  await app.waitFor("id:image-studio-edit-source");
  expect(app.shows("id:image-studio-mode >> text:Edit Image")).toBe(true);
  expect(app.shows("id:image-studio-edit-source >> text:quiet bamboo courtyard")).toBe(true);
  expect(findTreeNode(app.layoutTree(), "image-studio-edit-source-thumb")?.type).toBe("image");

  // Pressing × clears source chip back to New Image mode.
  await app.press("id:image-studio-edit-source-clear");
  await app.waitFor("id:image-studio-edit-source", { state: "gone" });
  expect(app.shows("id:image-studio-mode >> text:New Image")).toBe(true);

  // Re-enter Edit mode from the second item's gallery card button and submit an edit.
  await app.press("id:image-studio-item-edit-img_second");
  await app.waitFor("id:image-studio-edit-source");
  await app.clear("id:image-studio-prompt");
  await app.type("id:image-studio-prompt", "add stone lanterns at dusk");
  await app.press("id:image-studio-submit");
  await flush();

  await app.waitFor("id:image-studio-item-img_edited_1");
  expect(sentActions.filter((a) => a.action === "edit")).toEqual([
    {
      action: "edit",
      args: { prompt: "add stone lanterns at dusk", input_path: "file_cache_dir/images/second.png" },
    },
  ]);

  // After edit completes, composer resets to New Image mode and detail selects the new edited item with clickable parent lineage.
  expect(app.count("id:image-studio-edit-source")).toBe(0);
  expect(app.shows("id:image-studio-detail-prompt")).toBe(true);
  expect(app.shows("id:image-studio-detail >> text:add stone lanterns at dusk")).toBe(true);
  expect(app.shows("id:image-studio-detail-parent >> text:quiet bamboo courtyard")).toBe(true);

  // Clicking parent lineage jumps detail selection to the parent item.
  await app.press("id:image-studio-detail-parent");
  await app.waitUntil(() => !app.shows("id:image-studio-detail >> text:add stone lanterns at dusk") && app.shows("id:image-studio-detail >> text:quiet bamboo courtyard"));

  await stop();
});

test("missing image file renders File removed from disk placeholder while keeping remaining gallery images intact", async () => {
  const missingItem: StudioGalleryItem = {
    id: "img_gone",
    path: "file_cache_dir/images/deleted.png",
    mime_type: "image/png",
    bytes: 12000,
    missing: true,
    source: "image_generate",
    prompt: "deleted sketch",
    provider: "openai",
    model: "gpt-image-1",
    created_at: "2027-01-02T09:00:00Z",
  };
  const validItem: StudioGalleryItem = {
    id: "img_ok",
    path: "file_cache_dir/images/intact.png",
    mime_type: "image/png",
    bytes: 18000,
    width: 512,
    height: 512,
    thumbnail_data_url: THUMB_DATA_URL,
    preview_data_url: PREVIEW_DATA_URL,
    source: "image_generate",
    prompt: "intact forest stream",
    provider: "openai",
    model: "gpt-image-1",
    created_at: "2027-01-02T09:05:00Z",
  };

  const { app, stop } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: true, provider: "openai", model: "gpt-image-1" },
      items: [missingItem, validItem],
    },
  });

  // Missing item shows placeholder in both gallery card and detail stage, disables Edit, allows Reuse prompt.
  expect(app.shows("id:image-studio-thumb-missing-img_gone >> text:File removed from disk")).toBe(true);
  expect(app.shows("id:image-studio-missing-placeholder >> text:File removed from disk")).toBe(true);
  expect(app.count("id:image-studio-preview-image")).toBe(0);
  expect(app.enabled("id:image-studio-edit-this")).toBe(false);
  expect(app.enabled("id:image-studio-reuse-prompt")).toBe(true);

  // Remaining valid item still renders its thumbnail <Image> and switches cleanly to preview <Image>.
  expect(findTreeNode(app.layoutTree(), "image-studio-thumb-img_ok")?.type).toBe("image");
  await app.press("id:image-studio-item-img_ok");
  await app.waitFor("id:image-studio-preview-image");
  expect(findTreeNode(app.layoutTree(), "image-studio-preview-image")?.type).toBe("image");
  expect(app.enabled("id:image-studio-edit-this")).toBe(true);

  await stop();
});

test("unconfigured route shows Settings › Models guidance, disables submit, and inline composer surfaces generate errors", async () => {
  const { app: unconfApp, stop: unconfStop } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: false },
      items: [],
    },
  });

  expect(unconfApp.shows("id:image-studio-unconfigured")).toBe(true);
  expect(
    unconfApp.shows(
      "id:image-studio-unconfigured >> text:Set the Image route in Settings › Models to enable image generation and editing.",
    ),
  ).toBe(true);
  await unconfApp.type("id:image-studio-prompt", "ocean sunset");
  expect(unconfApp.enabled("id:image-studio-submit")).toBe(false);
  await unconfStop();

  // Configured route whose backend action throws surfaces the error inline inside the composer.
  const { app: errApp, flush: errFlush, stop: errStop } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: true, provider: "openai", model: "gpt-image-1" },
      items: [],
    },
    onAction: () => {
      throw new Error("Upstream rate limit exceeded for gpt-image-1");
    },
  });

  await errApp.type("id:image-studio-prompt", "stormy sea");
  await errApp.press("id:image-studio-submit");
  await errFlush();
  await errApp.waitFor("id:image-studio-error");
  expect(errApp.shows("id:image-studio-composer >> id:image-studio-error")).toBe(true);
  expect(errApp.shows("id:image-studio-composer >> text:Upstream rate limit exceeded for gpt-image-1")).toBe(true);
  // Prompt draft is preserved on failure so the user does not lose their input.
  expect(errApp.value("id:image-studio-prompt")).toBe("stormy sea");
  await errStop();
});

test("Console standalone /plugins/image-studio route executes direct generate and edit actions without a chat topic", async () => {
  const items: StudioGalleryItem[] = [];
  let revision = 0;
  const canvas = {
    runtime: "0.10.1",
    module: "image-studio-bundle",
    id: "image-studio",
    type: "native",
    name: "Image Studio",
    surface: "both",
    entry: "canvas/Page.tsx",
    capabilities: ["image"],
    actions: STUDIO_ACTIONS,
    state: { status: { configured: true, provider: "openai", model: "gpt-image-1" }, items },
    state_revision: "0",
  };

  const actionBodies: any[] = [];
  const { app } = await openConsole({
    runtime: "desktop",
    features: ["nativeCanvas"],
    location: "/e/default/plugins/image-studio",
    api: {
      "GET /settings/plugins/canvas": { body: canvas },
      "GET /settings/plugins/canvas/state": () => ({
        body: {
          state: { status: { configured: true, provider: "openai", model: "gpt-image-1" }, items },
          state_revision: String(revision),
        },
      }),
      "POST /settings/plugins/canvas/action": ({ json }) => {
        actionBodies.push(json);
        if (json.action === "generate") {
          items.unshift({
            id: "img_1",
            path: "file_cache_dir/images/1.png",
            mime_type: "image/png",
            bytes: 1024,
            thumbnail_data_url: THUMB_DATA_URL,
            source: "image_generate",
            prompt: json.args.prompt,
            created_at: "2027-01-02T12:00:00Z",
          });
        } else if (json.action === "edit") {
          items.unshift({
            id: "img_2",
            path: "file_cache_dir/images/2.png",
            mime_type: "image/png",
            bytes: 2048,
            thumbnail_data_url: THUMB_DATA_URL,
            source: "image_edit",
            parent_ids: ["img_1"],
            prompt: json.args.prompt,
            created_at: "2027-01-02T12:01:00Z",
          });
        }
        revision += 1;
        return {
          body: {
            ran: true,
            canvas_state: {
              state: {
                status: { configured: true, provider: "openai", model: "gpt-image-1" },
                selected_id: items[0]?.id,
                items,
              },
              state_revision: String(revision),
            },
          },
        };
      },
    },
  });

  const panel = "id:plugin-canvas-native";
  await app.waitFor(panel);
  const send = (message: object) => app.nativeEvent(panel, "message", JSON.stringify(message));
  await send({ type: "ready" });
  await send({ action: "generate", args: { prompt: "standalone mountain" } });
  await send({ action: "edit", args: { prompt: "add snow", input_path: "file_cache_dir/images/1.png" } });

  expect(actionBodies.map((b) => ({ action: b.action, topic_id: b.topic_id }))).toEqual([
    { action: "generate", topic_id: "" },
    { action: "edit", topic_id: "" },
  ]);
  expect(items.map((i) => i.id)).toEqual(["img_2", "img_1"]);
});

test("on-demand preview loads for budget-exhausted items without thumbnail, reloads across A -> B -> A switches, and does not loop on undecodable items", async () => {
  const itemA: StudioGalleryItem = {
    id: "img_a",
    path: "file_cache_dir/images/a.png",
    mime_type: "image/png",
    bytes: 16384,
    width: 1024,
    height: 1024,
    thumbnail_data_url: THUMB_DATA_URL,
    preview_data_url: PREVIEW_DATA_URL,
    source: "image_generate",
    prompt: "item A aurora",
    created_at: "2027-01-02T14:03:00Z",
  };
  const itemB: StudioGalleryItem = {
    id: "img_b",
    path: "file_cache_dir/images/b.png",
    mime_type: "image/png",
    bytes: 16384,
    width: 1024,
    height: 1024,
    thumbnail_data_url: THUMB_DATA_URL,
    source: "image_generate",
    prompt: "item B canyon",
    created_at: "2027-01-02T14:02:00Z",
  };
  // Simulates a decodable item past the 60-item thumbnail budget (no thumbnail_data_url yet).
  const itemPastBudget: StudioGalleryItem = {
    id: "img_past_budget",
    path: "file_cache_dir/images/tail.jpg",
    mime_type: "image/jpeg",
    bytes: 24576,
    width: 1024,
    height: 768,
    source: "image_generate",
    prompt: "tail item beyond thumbnail budget",
    created_at: "2027-01-02T14:01:00Z",
  };
  // Simulates an undecodable file on disk (missing=false, backend returns no preview_data_url).
  const itemUndecodable: StudioGalleryItem = {
    id: "img_undecodable",
    path: "file_cache_dir/images/anim.webp",
    mime_type: "image/webp",
    bytes: 4096,
    source: "image_generate",
    prompt: "animated webp without raster preview",
    created_at: "2027-01-02T14:00:00Z",
  };

  const { app, flush, stop, sentActions } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: true, provider: "openai", model: "gpt-image-1" },
      items: [itemA, itemB, itemPastBudget, itemUndecodable],
    },
    onAction: (action, args, prev) => {
      if (action === "preview") {
        const targetId = String(args.id || "");
        return {
          ...prev,
          preview_id: targetId,
          items: (prev.items ?? []).map((item) => {
            if (item.id === targetId && item.id !== "img_undecodable") {
              return {
                ...item,
                thumbnail_data_url: item.thumbnail_data_url || THUMB_DATA_URL,
                preview_data_url: PREVIEW_DATA_URL,
              };
            }
            // Like projectGalleryEntries on the backend, only the target item carries preview_data_url.
            return {
              ...item,
              preview_data_url: undefined,
            };
          }),
        };
      }
      return prev;
    },
  });

  // Initially itemA already has preview_data_url, so no preview request is sent.
  expect(sentActions).toEqual([]);

  // 1. Selecting an item whose thumbnail was omitted by the budget still requests its on-demand 1024px preview.
  await app.press("id:image-studio-item-img_past_budget");
  await flush();
  await app.waitFor("id:image-studio-preview-image");
  expect(sentActions).toEqual([{ action: "preview", args: { id: "img_past_budget" } }]);
  expect(findTreeNode(app.layoutTree(), "image-studio-preview-image")?.type).toBe("image");

  // 2. Switching A -> B -> A reloads each item's large preview whenever a later preview evicted it.
  await app.press("id:image-studio-item-img_a");
  await flush();
  expect(sentActions.at(-1)).toEqual({ action: "preview", args: { id: "img_a" } });

  await app.press("id:image-studio-item-img_b");
  await flush();
  expect(sentActions.at(-1)).toEqual({ action: "preview", args: { id: "img_b" } });

  await app.press("id:image-studio-item-img_a");
  await flush();
  expect(sentActions.at(-1)).toEqual({ action: "preview", args: { id: "img_a" } });
  expect(findTreeNode(app.layoutTree(), "image-studio-preview-image")?.type).toBe("image");

  // 3. Selecting an undecodable item tries preview once, renders fallback notice, and never loops.
  const countBeforeUndecodable = sentActions.length;
  await app.press("id:image-studio-item-img_undecodable");
  await flush();
  await app.waitFor("id:image-studio-preview-unavailable");
  await flush();
  expect(sentActions.slice(countBeforeUndecodable)).toEqual([
    { action: "preview", args: { id: "img_undecodable" } },
  ]);

  await stop();
});

test("first load auto-refreshes pre-upgrade gallery state without thumbnails and surfaces explicit profile resolution errors", async () => {
  // 1. Pre-existing state.json from before visual preview projection (status defined, items lack thumbnails/dimensions).
  const legacyItems: StudioGalleryItem[] = [
    {
      id: "img_legacy_1",
      path: "file_cache_dir/images/legacy1.png",
      mime_type: "image/png",
      bytes: 15000,
      source: "image_generate",
      prompt: "pre-upgrade botanical sketch",
      provider: "openai",
      model: "gpt-image-1",
      created_at: "2026-12-30T08:00:00Z",
    },
    {
      id: "img_legacy_2",
      path: "file_cache_dir/images/legacy2.png",
      mime_type: "image/png",
      bytes: 17000,
      source: "image_generate",
      prompt: "pre-upgrade harbor dusk",
      provider: "openai",
      model: "gpt-image-1",
      created_at: "2026-12-30T07:50:00Z",
    },
  ];

  const { app, flush, stop, sentActions } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: true, provider: "openai", model: "gpt-image-1" },
      items: legacyItems,
    },
    onAction: (action, _args, prev) => {
      if (action === "refresh") {
        return {
          ...prev,
          preview_id: "img_legacy_1",
          items: legacyItems.map((item, idx) => ({
            ...item,
            width: 512,
            height: 512,
            thumbnail_data_url: THUMB_DATA_URL,
            ...(idx === 0 ? { preview_data_url: PREVIEW_DATA_URL } : {}),
          })),
        };
      }
      return prev;
    },
  });

  await flush();
  await app.waitFor("id:image-studio-preview-image");
  expect(sentActions).toEqual([{ action: "refresh", args: {} }]);
  expect(findTreeNode(app.layoutTree(), "image-studio-thumb-img_legacy_1")?.type).toBe("image");
  expect(findTreeNode(app.layoutTree(), "image-studio-thumb-img_legacy_2")?.type).toBe("image");
  expect(findTreeNode(app.layoutTree(), "image-studio-preview-image")?.type).toBe("image");
  await stop();

  // 2. Explicit broken profile error from RouteStatus.error disables submit and surfaces the clear error message.
  const brokenMsg =
    'Image Studio profile "deleted_art" could not be resolved (missing profile "deleted_art") — update Profile in Image Studio settings or Settings › Models.';
  const { app: brokenApp, stop: brokenStop } = await openStudioPage({
    chat: false,
    initialState: {
      status: { configured: false, profile: "deleted_art", error: brokenMsg },
      items: [],
    },
  });

  expect(brokenApp.texts().filter((t) => t === brokenMsg).length).toBe(2);
  expect(brokenApp.shows("id:image-studio-unconfigured >> text:/deleted_art/")).toBe(true);
  await brokenApp.type("id:image-studio-prompt", "should stay disabled");
  expect(brokenApp.enabled("id:image-studio-submit")).toBe(false);
  await brokenStop();
});

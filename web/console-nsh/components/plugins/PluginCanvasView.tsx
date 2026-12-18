// A plugin's canvas, beside a chat or in a dialog of its own (no `topicId`): the page the plugin's
// manifest claims, in a sandboxed web view. The page is the plugin's own text, given to the web
// view as `html`: it has an origin of its own, no session, and a Content-Security-Policy (written
// in by the agent) that lets it load and call nothing. It reaches the plugin only through the
// actions the manifest declares, which lib/pluginCanvas.ts hears and a person confirms; one with
// a command runs at once, one without starts a task in the chat (`topicId`).
//
// A plugin whose manifest declares the "workspace" capability is also told the workspace of the
// chat the page is beside: the agent reads it (it alone knows the chat's workspace), this view
// says when to read it again (the chat changed, or `workspaceKey` did), and the session keeps what
// was read. No other plugin's page is told anything of it.
import type { WebViewRef } from "nsh";
import { cleanup, effect, signal, untracked, View, WebView, Text } from "nsh";
import { Button, confirm, currentOverlayLayer, hasOverlayAbove, Spinner, type ConfirmRow } from "../ui";
import { t } from "../knowledge/parts";
import { endpointApiFetch } from "../../lib/core/context.js";
import { activateWindow, externalCanvas, hasExternalCanvas, localStore } from "../../lib/platform";
import {
  CANVAS_CAPABILITY_WORKSPACE,
  CANVAS_HOST,
  canvasBase,
  canvasUIStateStore,
  normalizeCanvas,
  normalizeCanvasContext,
  normalizeCanvasState,
  openCanvasSession,
  readCanvasContext,
  type Canvas,
  type CanvasAction,
  type CanvasContext,
  type CanvasContextRead,
  type CanvasSession,
  type CanvasSessionHost,
  type CanvasVoiceHost,
} from "../../lib/pluginCanvas";

/** The most of one value the question shows; past it, the value is cut with "…". */
const ARGS_SHOWN_MAX = 600;

/** Monotonic id counter across all `PluginCanvasView` mounts so late events from a previous
 * instance's companion window never collide with a remounted panel's window id. */
let nextExternalWindowSeq = 0;

/** A value's text in the question: text as it is, a scalar as JSON writes it, a list of text or
 * numbers as its items, anything nested as JSON with two spaces of indent (`json`, its lines kept). */
function argValue(value: unknown): { value: string; json?: boolean } {
  if (typeof value === "string") return { value };
  if (Array.isArray(value) && value.length && value.every((item) => typeof item === "string" || typeof item === "number")) {
    return { value: value.map((item) => (typeof item === "string" ? item : JSON.stringify(item))).join(", ") };
  }
  if (value !== null && typeof value === "object") {
    const nested = JSON.stringify(value, null, 2);
    // An empty list or object is one short line.
    return nested.includes("\n") ? { value: nested, json: true } : { value: nested };
  }
  return { value: JSON.stringify(value) ?? String(value) };
}

function cut(text: string) {
  if (text.length <= ARGS_SHOWN_MAX) return text;
  // Not between the two halves of a character outside the BMP (an emoji).
  const code = text.charCodeAt(ARGS_SHOWN_MAX - 1);
  const end = code >= 0xd800 && code <= 0xdbff ? ARGS_SHOWN_MAX - 1 : ARGS_SHOWN_MAX;
  return `${text.slice(0, end)}…`;
}

/** The arguments as the confirm question shows them, one row each in the page's order: the page
 * wrote them, so they are only ever shown as text. */
export function canvasArgRows(args: Record<string, unknown>): ConfirmRow[] {
  return Object.entries(args).map(([name, raw]) => {
    const { value, json } = argValue(raw);
    return json ? { name, value: cut(value), json } : { name, value: cut(value) };
  });
}

export function PluginCanvasView(props: {
  endpointRef: string;
  /** The plugin's name. */
  plugin: string;
  topicId: string;
  /** True when mounted beside a chat conversation (even a new draft before its first message creates `topicId`). */
  inChat?: boolean;
  /**
   * The chat's workspace as the host knows it (any text that differs when it does). When it
   * changes, a plugin with the "workspace" capability has its context read again.
   */
  workspaceKey?: string;
  /**
   * The host is changing the chat's workspace. Nothing is read meanwhile; once it is done the
   * context is read again whatever `workspaceKey` says, since a change that failed on the way back
   * may still have been made.
   */
  workspaceSaving?: boolean;
  /** An action's task was started in the chat: the conversation has a new message (and possibly a newly created `topicId`) to show. */
  onTaskStarted?: (taskId: string, topicId?: string) => void;
  /** Optional host adapter for watching and opening opaque conversation sessions. */
  sessions?: CanvasSessionHost;
  /** Optional host adapter for proxying button-driven voice turns when `"voice"` is declared. */
  voice?: CanvasVoiceHost;
  class?: string;
  style?: { height?: number };
}) {
  const canvas = signal<Canvas | null>(null);
  const loading = signal(false);
  const err = signal("");
  // Active confirm() dialogs triggered by this canvas plus any app modal or full-screen overlay
  // sitting above this view's host layer: while occluded, native WKWebView / WebView2 child views
  // are hidden (`display: none`) so GPUI dialogs and overlays (e.g. VoiceMode) render unobstructed.
  const confirming = signal(0);
  const hostOverlay = currentOverlayLayer();
  const occluded = () => confirming() > 0 || hasOverlayAbove(hostOverlay);
  const externalMode = signal(false);
  const externalStatus = signal<"open" | "closed" | "missing_webkit" | "error">("open");
  const externalError = signal("");
  let session: CanvasSession | null = null;
  // The chat and the workspace the session was last told of.
  let sessionTopic = "";
  let sessionWorkspaceKey = "";
  let sessionSaving = false;
  // Incremented on every host topic/workspace change so load() notices A→B→A transitions while
  // reading the opening context, and sendAction() notices switches away and back to a new draft.
  let hostRev = 0;
  let hostTopicGen = 0;
  // The topic an action's task just made of the draft it was sent from: the chat going from the
  // draft to it is that action's doing, not a change under it.
  let promoted = "";
  let loadSeq = 0;
  let disposed = false;
  let activeWindowId = "";
  let unsubExternal: (() => void)[] = [];

  const path = (suffix: string, plugin: string) => `/settings/plugins/canvas${suffix}?name=${encodeURIComponent(plugin)}`;

  function closeExternalWindow() {
    for (const stop of unsubExternal) stop();
    unsubExternal = [];
    if (activeWindowId) {
      const id = activeWindowId;
      activeWindowId = "";
      externalCanvas.close(id);
    }
  }

  function end() {
    session?.close();
    session = null;
    closeExternalWindow();
  }

  async function ask(action: CanvasAction, args: Record<string, unknown>) {
    if (untracked(externalMode)) {
      activateWindow();
    }
    confirming.update((n) => n + 1);
    try {
      return await confirm({
        title: t("chat_canvas_confirm_title", { action: action.name }),
        text: t("chat_canvas_confirm_text"),
        rows: canvasArgRows(args),
        confirmLabel: t("chat_canvas_confirm_run"),
        cancelLabel: t("action_cancel"),
      });
    } finally {
      confirming.update((n) => Math.max(0, n - 1));
    }
  }

  const besideChat = () => props.inChat ?? Boolean(props.topicId);
  const topicNow = () => (untracked(besideChat) ? String(untracked(() => props.topicId) || "").trim() : "");

  /** Tells the session what changed beside it since it was last told. Returns true if it notified the session. */
  function syncHost(): boolean {
    if (!session) return false;
    const topic = topicNow();
    const saving = untracked(() => props.workspaceSaving) === true;
    const saved = sessionSaving && !saving;
    sessionSaving = saving;
    const key = saving ? sessionWorkspaceKey : String(untracked(() => props.workspaceKey) ?? "");
    if (topic !== sessionTopic) {
      const continues = !sessionTopic && topic === promoted;
      promoted = "";
      sessionTopic = topic;
      sessionWorkspaceKey = key;
      hostTopicGen += 1;
      session.chatChanged(topic, continues);
      return true;
    } else if (key !== sessionWorkspaceKey || saved) {
      sessionWorkspaceKey = key;
      session.workspaceChanged();
      return true;
    }
    return false;
  }

  /** The context of the chat `topic`: the agent's answer, or its refusal thrown. */
  async function fetchContext(endpointRef: string, plugin: string, topic: string): Promise<CanvasContext> {
    // A draft that has no topic yet has no workspace the agent knows of.
    if (!topic) return { workspace: null };
    const read = await endpointApiFetch(endpointRef, `${path("/context", plugin)}&topic_id=${encodeURIComponent(topic)}`);
    return normalizeCanvasContext(read?.context);
  }

  function startSession(endpointRef: string, plugin: string, next: Canvas, host: { topic: string; workspaceKey: string; saving: boolean; context?: CanvasContextRead }): CanvasSession {
    sessionTopic = host.topic;
    sessionWorkspaceKey = host.workspaceKey;
    sessionSaving = host.saving;
    promoted = "";
    return openCanvasSession({
      // The chat the context was read for: the session takes both as one.
      topic: host.topic,
      context: host.context,
      canvas: next,
      uiState: canvasUIStateStore(localStore, endpointRef, plugin),
      confirm: ask,
      chat: props.inChat ?? Boolean(untracked(() => props.topicId)),
      sessions: props.sessions,
      voice: props.voice,
      readState: async () => normalizeCanvasState(await endpointApiFetch(endpointRef, path("/state", plugin))),
      readContext: next.capabilities.includes(CANVAS_CAPABILITY_WORKSPACE) ? (topic) => fetchContext(endpointRef, plugin, topic) : undefined,
      sendAction: async (action, args, bound) => {
        // A "workspace" plugin's action names the chat it is bound to (`bound`); any other runs in
        // the chat the page is beside now. A task runs there.
        const topic_id = bound ?? untracked(() => props.topicId);
        const startedTopicGen = hostTopicGen;
        promoted = "";
        const started = await endpointApiFetch(endpointRef, "/settings/plugins/canvas/action", {
          method: "POST",
          body: { name: plugin, action, args, topic_id },
        });
        // A command ran at once and left this state; anything else started a task.
        if (started?.ran === true) return { taskId: "", state: normalizeCanvasState(started.canvas_state) };
        const taskId = String(started?.task_id || "");
        const startedTopic = String(started?.topic_id || topic_id || "");
        const sessionKey = startedTopic ? props.sessions?.sessionOf?.(startedTopic) || "" : "";
        // Only promote a draft or notify the chat view when this action still belongs to the chat
        // the page is beside (or for non-workspace plugins, which keep their existing behavior).
        if (bound === undefined || startedTopicGen === hostTopicGen) {
          if (bound === "" && !sessionTopic && startedTopic) promoted = startedTopic;
          props.onTaskStarted?.(taskId, startedTopic);
        }
        return { taskId, ...(sessionKey ? { session: sessionKey } : {}) };
      },
    });
  }

  function openExternalWindow(endpointRef: string, plugin: string, next: Canvas, beside: Parameters<typeof startSession>[3], besideRev: number) {
    if (disposed) return;
    end();
    const windowId = `canvas-${++nextExternalWindowSeq}`;
    activeWindowId = windowId;
    let retired = false;
    const isLiveWindow = (id: string) => !disposed && !retired && id === windowId && activeWindowId === windowId;
    externalStatus.set("open");
    externalError.set("");

    const live = startSession(endpointRef, plugin, next, beside);
    session = live;
    syncAfterLoad(next, besideRev);
    live.attach((message) => {
      if (isLiveWindow(windowId)) externalCanvas.post(windowId, message);
    });

    unsubExternal = [
      () => {
        retired = true;
      },
      externalCanvas.onMessage((event) => {
        if (isLiveWindow(event.id)) {
          live.receive(event.data);
        }
      }),
      externalCanvas.onClosed((id) => {
        if (!isLiveWindow(id)) return;
        retired = true;
        activeWindowId = "";
        live.close();
        if (session === live) session = null;
        const status = untracked(externalStatus);
        if (status !== "missing_webkit" && status !== "error") {
          externalStatus.set("closed");
        }
      }),
      externalCanvas.onError((event) => {
        if (!isLiveWindow(event.id)) return;
        if (event.code === "missing_webkit") {
          retired = true;
          activeWindowId = "";
          live.close();
          if (session === live) session = null;
          externalStatus.set("missing_webkit");
          externalError.set(event.message);
        } else if (event.code === "navigation_denied") {
          console.warn("external canvas navigation denied:", event.message);
        } else {
          live.close();
          if (session === live) session = null;
          externalStatus.set("error");
          externalError.set(event.message || t("chat_canvas_load_failed"));
        }
      }),
    ];

    void externalCanvas
      .open({
        id: windowId,
        title: next.name || plugin,
        html: next.html,
        baseUrl: canvasBase(endpointRef, plugin),
      })
      .catch((error) => {
        if (!isLiveWindow(windowId)) return;
        retired = true;
        activeWindowId = "";
        live.close();
        if (session === live) session = null;
        externalStatus.set("error");
        externalError.set((error as Error)?.message || t("chat_canvas_load_failed"));
      });
  }

  /** Syncs a freshly opened session if the host changed while load() was awaiting the opening context. */
  function syncAfterLoad(next: Canvas, besideRev: number) {
    const notified = syncHost();
    // Even if the host switched A→B→A (or completed a workspace save) and landed back on the same
    // topic/workspaceKey while the opening context was in flight, re-read before `init`.
    if (!notified && besideRev !== hostRev && next.capabilities.includes(CANVAS_CAPABILITY_WORKSPACE) && untracked(besideChat)) {
      session?.workspaceChanged();
    }
  }

  async function load(endpointRef: string, plugin: string) {
    if (disposed) return;
    const seq = ++loadSeq;
    end();
    canvas.set(null);
    err.set("");
    externalError.set("");
    loading.set(true);
    try {
      const [rawCanvas, webViewReady] = await Promise.all([
        endpointApiFetch(endpointRef, path("", plugin)),
        WebView.available().catch(() => false),
      ]);
      if (disposed || seq !== loadSeq) return;
      const next = normalizeCanvas(rawCanvas);
      if (!next.html) throw new Error(t("chat_canvas_load_failed"));
      // Only a plugin that declares the capability has the chat's context read, before its page
      // opens so `init` brings it. A read that fails does not keep the page from opening: it is
      // told why, and never that the chat has no workspace.
      const besideRev = hostRev;
      const beside: Parameters<typeof startSession>[3] = {
        topic: topicNow(),
        workspaceKey: String(untracked(() => props.workspaceKey) ?? ""),
        saving: untracked(() => props.workspaceSaving) === true,
      };
      if (next.capabilities.includes(CANVAS_CAPABILITY_WORKSPACE) && untracked(besideChat)) {
        beside.context = await readCanvasContext(() => fetchContext(endpointRef, plugin, beside.topic));
        if (disposed || seq !== loadSeq) return;
      }
      const useExternal = !webViewReady && hasExternalCanvas();
      externalMode.set(useExternal);
      if (useExternal) {
        canvas.set(next);
        openExternalWindow(endpointRef, plugin, next, beside, besideRev);
      } else {
        session = startSession(endpointRef, plugin, next, beside);
        // Sync before mounting WebView so `session` already knows the latest topic before `ready`.
        syncAfterLoad(next, besideRev);
        canvas.set(next);
      }
    } catch (error) {
      if (!disposed && seq === loadSeq) err.set((error as Error)?.message || t("chat_canvas_load_failed"));
    } finally {
      if (!disposed && seq === loadSeq) loading.set(false);
    }
  }

  effect(() => {
    const endpointRef = props.endpointRef;
    const plugin = props.plugin;
    untracked(() => {
      if (endpointRef && plugin) {
        void load(endpointRef, plugin);
        return;
      }
      loadSeq += 1;
      end();
      canvas.set(null);
      loading.set(false);
      err.set("");
      externalError.set("");
      externalMode.set(false);
    });
  });
  // The page stays as it is when the chat or its workspace changes: the session is told.
  effect(() => {
    void props.topicId;
    void props.inChat;
    void props.workspaceKey;
    void props.workspaceSaving;
    hostRev += 1;
    untracked(syncHost);
  });
  cleanup(() => {
    disposed = true;
    loadSeq += 1;
    end();
  });

  return (
    <View class={`relative ${props.class ?? ""}`} style={props.style} testID="plugin-canvas-frame">
      <If
        when={canvas()}
        else={
          <View class="absolute inset-0 items-center justify-center gap-3 p-4">
            <If when={loading()}>
              <Spinner size={20} />
            </If>
            <If when={err()}>
              <Text role="alert" class="text-center text-sm text-(--text-sm) text-danger" testID="plugin-canvas-error">
                {err()}
              </Text>
              <Button
                variant="outlined"
                size="sm"
                align="center"
                label={t("artifact_preview_action_retry")}
                onPress={() => void load(props.endpointRef, props.plugin)}
                testID="plugin-canvas-retry"
              />
            </If>
          </View>
        }
      >
        {(shown) => (
          <If
            when={externalMode()}
            else={
              <WebView
                ref={(node: WebViewRef) => session?.attach((message) => node.postMessage(message))}
                html={shown().html}
                baseUrl={canvasBase(props.endpointRef, props.plugin)}
                // The page's own address and nothing else: it cannot take the web view anywhere.
                allowNavigation={[`*.${CANVAS_HOST}`]}
                incognito
                onMessage={(event) => session?.receive(event.data)}
                onError={(event) => err.set(event.message || t("chat_canvas_load_failed"))}
                accessibilityLabel={shown().name}
                class={occluded() ? "hidden h-full w-full bg-card" : "h-full w-full bg-card"}
                testID="plugin-canvas-web"
              />
            }
          >
            <View class="absolute inset-0 items-center justify-center gap-3 bg-card p-6" testID="plugin-canvas-external">
              <Text class="text-center text-base text-(--text-base) font-medium text-foreground" testID="plugin-canvas-external-title">
                {shown().name}
              </Text>
              <If when={externalStatus() === "open"}>
                <Text class="text-center text-sm text-(--text-sm) text-muted-foreground" testID="plugin-canvas-external-status">
                  {t("chat_canvas_external_open")}
                </Text>
                <Button
                  variant="outlined"
                  size="sm"
                  align="center"
                  label={t("chat_canvas_external_focus")}
                  onPress={() => {
                    if (activeWindowId) externalCanvas.focus(activeWindowId);
                  }}
                  testID="plugin-canvas-external-focus"
                />
              </If>
              <If when={externalStatus() === "closed"}>
                <Text class="text-center text-sm text-(--text-sm) text-muted-foreground" testID="plugin-canvas-external-status">
                  {t("chat_canvas_external_closed")}
                </Text>
                <Button
                  variant="outlined"
                  size="sm"
                  align="center"
                  label={t("chat_canvas_external_reopen")}
                  onPress={() => void load(props.endpointRef, props.plugin)}
                  testID="plugin-canvas-external-reopen"
                />
              </If>
              <If when={externalStatus() === "missing_webkit"}>
                <Text role="alert" class="text-center text-sm text-(--text-sm) font-medium text-danger" testID="plugin-canvas-external-error">
                  {t("chat_canvas_external_missing_webkit_title")}
                </Text>
                <Text class="text-center text-xs text-(--text-xs) text-muted-foreground" testID="plugin-canvas-external-hint">
                  {t("chat_canvas_external_missing_webkit_hint")}
                </Text>
                <Button
                  variant="outlined"
                  size="sm"
                  align="center"
                  label={t("artifact_preview_action_retry")}
                  onPress={() => void load(props.endpointRef, props.plugin)}
                  testID="plugin-canvas-external-retry"
                />
              </If>
              <If when={externalStatus() === "error"}>
                <Text role="alert" class="text-center text-sm text-(--text-sm) text-danger" testID="plugin-canvas-external-error">
                  {externalError() || t("chat_canvas_load_failed")}
                </Text>
                <Button
                  variant="outlined"
                  size="sm"
                  align="center"
                  label={t("artifact_preview_action_retry")}
                  onPress={() => void load(props.endpointRef, props.plugin)}
                  testID="plugin-canvas-external-retry"
                />
              </If>
            </View>
          </If>
        )}
      </If>
    </View>
  );
}

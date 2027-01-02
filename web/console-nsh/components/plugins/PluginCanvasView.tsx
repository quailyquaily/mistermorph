// Native plugins use a separate runtime per page and the same Canvas session as HTML plugins.
// HTML runs in a sandboxed web view. The plugin's own text is given to the web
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
import { cleanup, effect, nativeComponent, platform, signal, untracked, View, WebView, Text } from "nsh";
import { Button, confirm, currentOverlayLayer, hasOverlayAbove, Spinner, type ConfirmRow } from "../ui";
import { t } from "../knowledge/parts";
import { endpointApiFetch } from "../../lib/core/context.js";
import { nshTheme, themeOf } from "../../lib/core/themes.js";
import { fontLevelScale } from "../../lib/core/typography.js";
import { fontSizeState, themeState } from "../../lib/stores/index.js";
import { hasFeature, isDesktop, localStore } from "../../lib/platform";
import {
  CANVAS_CAPABILITY_WORKSPACE,
  CANVAS_HOST,
  canvasViewportGuardScript,
  CANVAS_WEBVIEW_TERMINATED,
  canvasBase,
  canvasUIStateStore,
  isIgnoredCanvasWebError,
  normalizeCanvas,
  normalizeCanvasContext,
  normalizeCanvasState,
  openCanvasSession,
  readCanvasContext,
  type Canvas,
  type CanvasAppearance,
  type CanvasPlayer,
  type CanvasAction,
  type CanvasContext,
  type CanvasContextRead,
  type CanvasSession,
  type CanvasSessionHost,
  type CanvasVoiceHost,
  type CanvasWebError,
} from "../../lib/pluginCanvas";

const nativeRuntime = "0.10.1";
const NativeCanvas = nativeComponent<{ source: string }, { message: string }>("morph/Canvas", {
  props: ["source"],
  events: ["message"],
});

/** The most of one value the question shows; past it, the value is cut with "…". */
const ARGS_SHOWN_MAX = 600;
/** How long a recovered canvas page must stay up before its automatic crash-reload budget resets. */
const CRASH_RETRY_RESET_MS = 3000;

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
  /** Non-negative bottom clearance in px for floating host navigation (0 when none). */
  bottomInset?: number;
  /** Incrementing counter to force an in-place reload of the active canvas page. */
  reloadSeq?: number;
  class?: string;
  style?: { height?: number };
}) {
  const canvas = signal<(Canvas & { session: CanvasSession; native?: { source: string; session: CanvasSession } }) | null>(null);
  const loading = signal(false);
  const err = signal("");
  // Once the initial in-memory `load_html(..., baseUrl)` navigation starts, lock `allowNavigation`
  // to `[]` so WebKitGTK / WKWebView never attempts a network DNS lookup for `*.plugin-canvas.invalid`
  // on subsequent reloads (for example WebKitGTK's native context-menu Reload or `location.reload()`)
  // or relative navigations.
  const player = signal<CanvasPlayer | null>(null);
  const navigationLocked = signal(false);
  // Active confirm() dialogs triggered by this canvas plus any app modal or full-screen overlay
  // sitting above this view's host layer: while occluded, native WKWebView / WebView2 child views
  // are hidden (`display: none`) so GPUI dialogs and overlays (e.g. VoiceMode) render unobstructed.
  // Not on Linux: GTK draws dialogs over the page, and nsh hides a web view by making it 0x0, after
  // which WebKitGTK gives the page no more frames: it stays at its last picture for good.
  const confirming = signal(0);
  const hostOverlay = currentOverlayLayer();
  const occluded = () => platform.os !== "linux" && (confirming() > 0 || hasOverlayAbove(hostOverlay));
  // The Linux desktop app draws web views with WebKitGTK, which it loads when the first page is
  // shown: a machine without it has none, and the view says what to install.
  const missingWebKit = signal(false);
  const unsupported = signal(false);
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
  let crashRetries = 0;
  let crashResetTimer: ReturnType<typeof setTimeout> | null = null;
  let nativeStartup: ReturnType<typeof setTimeout> | null = null;
  let disposed = false;

  const path = (suffix: string, plugin: string) => `/settings/plugins/canvas${suffix}?name=${encodeURIComponent(plugin)}`;

  function currentAppearance(): CanvasAppearance {
    const theme = themeOf(themeState.theme);
    const level = fontSizeState.level;
    const rawInset = props.bottomInset;
    const bottomInset = typeof rawInset === "number" && Number.isFinite(rawInset) && rawInset > 0 ? rawInset : 0;
    const vars = nshTheme(theme, level, true)!.cssVars;
    return {
      id: theme.id,
      scheme: theme.scheme === "dark" ? "dark" : "light",
      fontLevel: level,
      fontScale: fontLevelScale(level),
      bottomInset,
      cssVars: {
        ...vars,
        theme: { ...vars.theme, "bottom-inset": `${bottomInset}px` },
      },
    };
  }

  // Both native runtimes and sandboxed HTML WebViews run isolated from the Console DOM. Push the
  // active palette, light/dark scheme, font scale and bottom inset on `init` and live changes without reloading.
  effect(() => {
    const active = canvas()?.session;
    const next = currentAppearance();
    if (active) active.setAppearance(next);
  });

  function clearCrashReset() {
    if (crashResetTimer) {
      clearTimeout(crashResetTimer);
      crashResetTimer = null;
    }
  }

  function scheduleCrashReset() {
    clearCrashReset();
    crashResetTimer = setTimeout(() => {
      crashResetTimer = null;
      crashRetries = 0;
    }, CRASH_RETRY_RESET_MS);
  }

  function end() {
    if (nativeStartup !== null) clearTimeout(nativeStartup);
    nativeStartup = null;
    clearCrashReset();
    navigationLocked.set(false);
    session?.close();
    session = null;
  }

  function retry() {
    crashRetries = 0;
    if (props.endpointRef && props.plugin) void load(props.endpointRef, props.plugin);
  }

  function handleWebError(event: CanvasWebError) {
    if (disposed) return;
    const endpointRef = untracked(() => props.endpointRef);
    const plugin = untracked(() => props.plugin);
    if (isIgnoredCanvasWebError(event, canvasBase(endpointRef, plugin), untracked(navigationLocked))) return;
    if (event?.code === CANVAS_WEBVIEW_TERMINATED && crashRetries < 1 && endpointRef && plugin) {
      crashRetries += 1;
      void load(endpointRef, plugin);
      return;
    }
    loadSeq += 1;
    end();
    canvas.set(null);
    loading.set(false);
    err.set(event?.message || t("chat_canvas_load_failed"));
  }

  async function ask(action: CanvasAction, args: Record<string, unknown>) {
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
      onMedia: (value) => player.set(value),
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
    missingWebKit.set(false);
    unsupported.set(false);
    loading.set(true);
    try {
      const runtime = hasFeature("nativeCanvas") ? nativeRuntime : "";
      const rawCanvas = await endpointApiFetch(endpointRef, path("", plugin) + (runtime ? `&native=${runtime}` : ""));
      if (disposed || seq !== loadSeq) return;
      const next = normalizeCanvas(rawCanvas);
      const source = next.type === "native" && next.id === plugin && runtime && rawCanvas.runtime === runtime
        && typeof rawCanvas.module === "string" && rawCanvas.module.length <= 4 * 1024 * 1024 ? rawCanvas.module : "";
      if (!source && next.type !== "html") {
        unsupported.set(true);
        return;
      }
      if (!source && !next.html) throw new Error(t("chat_canvas_load_failed"));
      if (!source && isDesktop() && platform.os === "linux") {
        const available = await WebView.available().catch(() => false);
        if (disposed || seq !== loadSeq) return;
        if (!available) {
          missingWebKit.set(true);
          return;
        }
      }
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
      const active = startSession(endpointRef, plugin, next, beside);
      active.setAppearance(untracked(currentAppearance));
      session = active;
      if (source) {
        // An invalid export or an exception before ready would leave an empty view.
        nativeStartup = setTimeout(() => {
          if (session !== active) return;
          end();
          canvas.set(null);
          err.set(t("chat_canvas_load_failed"));
        }, 10000);
      } else {
        const rawReceive = session.receive.bind(session);
        session.receive = (raw: string) => {
          navigationLocked.set(true);
          rawReceive(raw);
        };
        session.onWebError(handleWebError);
      }
      // Sync before mounting either page so `session` already knows the latest topic before `ready`.
      syncAfterLoad(next, besideRev);
      canvas.set({ ...next, session: active, native: source ? { source, session: active } : undefined });
    } catch (error) {
      if (!disposed && seq === loadSeq) err.set((error as Error)?.message || t("chat_canvas_load_failed"));
    } finally {
      if (!disposed && seq === loadSeq) loading.set(false);
    }
  }

  effect(() => {
    const endpointRef = props.endpointRef;
    const plugin = props.plugin;
    void props.reloadSeq;
    untracked(() => {
      crashRetries = 0;
      if (endpointRef && plugin) {
        void load(endpointRef, plugin);
        return;
      }
      loadSeq += 1;
      end();
      canvas.set(null);
      loading.set(false);
      err.set("");
      missingWebKit.set(false);
      unsupported.set(false);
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
            <If when={unsupported()}>
              <Text class="text-center text-sm text-(--text-sm) text-muted-foreground" testID="plugin-canvas-unsupported">
                {t("chat_canvas_unsupported")}
              </Text>
            </If>
            <If when={missingWebKit()}>
              <Text role="alert" class="text-center text-sm text-(--text-sm) font-medium text-danger" testID="plugin-canvas-missing-webkit">
                {t("chat_canvas_missing_webkit_title")}
              </Text>
              <Text class="text-center text-xs text-(--text-xs) text-muted-foreground" testID="plugin-canvas-missing-webkit-hint">
                {t("chat_canvas_missing_webkit_hint")}
              </Text>
              <Button
                variant="outlined"
                size="sm"
                pill
                align="center"
                label={t("artifact_preview_action_retry")}
                onPress={retry}
                testID="plugin-canvas-missing-webkit-retry"
              />
            </If>
            <If when={err()}>
              <Text role="alert" class="text-center text-sm text-(--text-sm) text-danger" testID="plugin-canvas-error">
                {err()}
              </Text>
              <Button
                variant="outlined"
                size="sm"
                pill
                align="center"
                label={t("artifact_preview_action_retry")}
                onPress={retry}
                testID="plugin-canvas-retry"
              />
            </If>
          </View>
        }
      >
        {(shown) => (
          <If
            when={shown().native}
            else={
              <WebView
                ref={(node: WebViewRef) => session?.attach((message) => node.postMessage(message))}
                html={shown().html}
                baseUrl={canvasBase(props.endpointRef, props.plugin)}
                // Allow `*.plugin-canvas.invalid` only for the initial in-memory `load_html` policy
                // check; lock to `[]` as soon as loading begins so reloads and relative navigations
                // are refused natively before any network/DNS request to `.invalid`.
                allowNavigation={navigationLocked() ? [] : [`*.${CANVAS_HOST}`]}
                // The room around the page is the container's: the page is not told of it again.
                injectedJavaScriptBeforeContentLoaded={canvasViewportGuardScript}
                incognito
                onLoadStart={() => navigationLocked.set(true)}
                onLoad={() => {
                  navigationLocked.set(true);
                  scheduleCrashReset();
                }}
                onMessage={(event) => {
                  navigationLocked.set(true);
                  scheduleCrashReset();
                  session?.receive(event.data);
                }}
                onError={(event) => handleWebError(event)}
                accessibilityLabel={shown().name}
                class={occluded() ? "hidden h-full w-full bg-card" : "h-full w-full bg-card"}
                testID="plugin-canvas-web"
              />
            }
          >
            {(native) => (
              <View class="h-full w-full">
                <NativeCanvas
                  ref={(node) => native().session.attach((raw) => {
                    if (nativeStartup !== null) clearTimeout(nativeStartup);
                    nativeStartup = null;
                    node.command("message", raw);
                  })}
                  source={native().source}
                  onMessage={(raw) => native().session.receive(raw)}
                  class="flex-1 w-full"
                  testID="plugin-canvas-native"
                />
                <If when={player()}>
                  {(current) => (
                    <View class={occluded() ? "hidden" : "w-full flex-row items-center bg-card"}>
                      <WebView
                        html={current().html}
                        baseUrl={canvasBase(props.endpointRef, props.plugin)}
                        allowNavigation={[`*.${CANVAS_HOST}`]}
                        incognito
                        accessibilityLabel={current().kind}
                        class={current().kind === "audio" ? "flex-1 h-[64px]" : "flex-1 h-[200px]"}
                        testID="plugin-canvas-media"
                      />
                      <Button size="sm" variant="outlined" label={t("settings_channel_close")} onPress={() => player.set(null)} />
                    </View>
                  )}
                </If>
              </View>
            )}
          </If>
        )}
      </If>
    </View>
  );
}

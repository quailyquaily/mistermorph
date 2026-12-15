// A plugin's canvas, beside a chat or in a dialog of its own (no `topicId`): the page the plugin's
// manifest claims, in a sandboxed web view. The page is the plugin's own text, given to the web
// view as `html`: it has an origin of its own, no session, and a Content-Security-Policy (written
// in by the agent) that lets it load and call nothing. It reaches the plugin only through the
// actions the manifest declares, which lib/pluginCanvas.ts hears and a person confirms; one with
// a command runs at once, one without starts a task in the chat (`topicId`).
import type { WebViewRef } from "nsh";
import { cleanup, effect, signal, untracked, View, WebView, Text } from "nsh";
import { Button, confirm, Spinner, type ConfirmRow } from "../ui";
import { t } from "../knowledge/parts";
import { endpointApiFetch } from "../../lib/core/context.js";
import { localStore } from "../../lib/platform";
import {
  CANVAS_HOST,
  canvasBase,
  canvasUIStateStore,
  normalizeCanvas,
  normalizeCanvasState,
  openCanvasSession,
  type Canvas,
  type CanvasAction,
  type CanvasSession,
  type CanvasSessionHost,
  type CanvasVoiceHost,
} from "../../lib/pluginCanvas";

/** The most of one value the question shows; past it, the value is cut with "…". */
const ARGS_SHOWN_MAX = 600;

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
  /** An action's task was started in the chat: the conversation has a new message to show. */
  onTaskStarted?: (taskId: string) => void;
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
  let session: CanvasSession | null = null;
  let loadSeq = 0;

  const path = (suffix: string, plugin: string) => `/settings/plugins/canvas${suffix}?name=${encodeURIComponent(plugin)}`;

  function end() {
    session?.close();
    session = null;
  }

  function ask(action: CanvasAction, args: Record<string, unknown>) {
    return confirm({
      title: t("chat_canvas_confirm_title", { action: action.name }),
      text: t("chat_canvas_confirm_text"),
      rows: canvasArgRows(args),
      confirmLabel: t("chat_canvas_confirm_run"),
      cancelLabel: t("action_cancel"),
    });
  }

  async function load(endpointRef: string, plugin: string) {
    const seq = ++loadSeq;
    end();
    canvas.set(null);
    err.set("");
    loading.set(true);
    try {
      const next = normalizeCanvas(await endpointApiFetch(endpointRef, path("", plugin)));
      if (seq !== loadSeq) return;
      if (!next.html) throw new Error(t("chat_canvas_load_failed"));
      session = openCanvasSession({
        canvas: next,
        uiState: canvasUIStateStore(localStore, endpointRef, plugin),
        confirm: ask,
        chat: Boolean(untracked(() => props.topicId)),
        sessions: props.sessions,
        voice: props.voice,
        readState: async () => normalizeCanvasState(await endpointApiFetch(endpointRef, path("/state", plugin))),
        sendAction: async (action, args) => {
          // The chat it is beside now: a task runs there.
          const topic_id = untracked(() => props.topicId);
          const started = await endpointApiFetch(endpointRef, "/settings/plugins/canvas/action", {
            method: "POST",
            body: { name: plugin, action, args, topic_id },
          });
          // A command ran at once and left this state; anything else started a task.
          if (started?.ran === true) return { taskId: "", state: normalizeCanvasState(started.canvas_state) };
          const taskId = String(started?.task_id || "");
          const startedTopic = String(started?.topic_id || topic_id || "");
          const sessionKey = startedTopic ? props.sessions?.sessionOf?.(startedTopic) || "" : "";
          props.onTaskStarted?.(taskId);
          return { taskId, ...(sessionKey ? { session: sessionKey } : {}) };
        },
      });
      canvas.set(next);
    } catch (error) {
      if (seq === loadSeq) err.set((error as Error)?.message || t("chat_canvas_load_failed"));
    } finally {
      if (seq === loadSeq) loading.set(false);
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
    });
  });
  cleanup(end);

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
            class="h-full w-full bg-card"
            testID="plugin-canvas-web"
          />
        )}
      </If>
    </View>
  );
}

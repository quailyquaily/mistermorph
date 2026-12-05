// A skill's canvas beside a chat: the page the skill's canvas declares, in a sandboxed web view.
// The page is the skill's own text, given to the web view as `html`: it has an origin of its own,
// no session, and a Content-Security-Policy (written in by the agent) that lets it load and call
// nothing. It reaches the agent only through the actions the canvas declares, which
// lib/skillCanvas.ts hears and a person confirms; each one starts a task in the chat (`topicId`).
import type { WebViewRef } from "nsh";
import { cleanup, effect, signal, untracked, View, WebView, Text } from "nsh";
import { Button, confirm, Spinner } from "../ui";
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
} from "../../lib/skillCanvas";

const ARGS_SHOWN_MAX = 600;

/** The arguments as the confirm question shows them: the page wrote them, so they are only quoted. */
export function canvasArgsText(args: Record<string, unknown>) {
  if (!Object.keys(args).length) return "";
  const raw = JSON.stringify(args, null, 2);
  return raw.length > ARGS_SHOWN_MAX ? `${raw.slice(0, ARGS_SHOWN_MAX)}…` : raw;
}

export function SkillCanvasView(props: {
  endpointRef: string;
  skillId: string;
  topicId: string;
  /** An action's task was started in the chat: the conversation has a new message to show. */
  onTaskStarted?: (taskId: string) => void;
  class?: string;
}) {
  const canvas = signal<Canvas | null>(null);
  const loading = signal(false);
  const err = signal("");
  let session: CanvasSession | null = null;
  let loadSeq = 0;

  const path = (suffix: string, id: string) => `/settings/agent/skills/canvas${suffix}?id=${encodeURIComponent(id)}`;

  function end() {
    session?.close();
    session = null;
  }

  function ask(action: CanvasAction, args: Record<string, unknown>) {
    const shown = canvasArgsText(args);
    const about = t("skills_canvas_confirm_text");
    return confirm({
      title: t("skills_canvas_confirm_title", { action: action.name }),
      text: shown ? `${about}\n\n${shown}` : about,
      confirmLabel: t("skills_canvas_confirm_run"),
      cancelLabel: t("action_cancel"),
    });
  }

  async function load(endpointRef: string, skillId: string) {
    const seq = ++loadSeq;
    end();
    canvas.set(null);
    err.set("");
    loading.set(true);
    try {
      const next = normalizeCanvas(await endpointApiFetch(endpointRef, path("", skillId)));
      if (seq !== loadSeq) return;
      if (!next.html) throw new Error(t("skills_canvas_load_failed"));
      session = openCanvasSession({
        canvas: next,
        uiState: canvasUIStateStore(localStore, endpointRef, skillId),
        confirm: ask,
        readState: async () => normalizeCanvasState(await endpointApiFetch(endpointRef, path("/state", skillId))),
        sendAction: async (action, args) => {
          const started = await endpointApiFetch(endpointRef, "/settings/agent/skills/canvas/action", {
            method: "POST",
            // The chat it is beside now: the task runs there.
            body: { id: skillId, action, args, topic_id: untracked(() => props.topicId) },
          });
          const taskId = String(started?.task_id || "");
          props.onTaskStarted?.(taskId);
          return { taskId };
        },
      });
      canvas.set(next);
    } catch (error) {
      if (seq === loadSeq) err.set((error as Error)?.message || t("skills_canvas_load_failed"));
    } finally {
      if (seq === loadSeq) loading.set(false);
    }
  }

  effect(() => {
    const endpointRef = props.endpointRef;
    const skillId = props.skillId;
    untracked(() => {
      if (endpointRef && skillId) {
        void load(endpointRef, skillId);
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
    <View class={`relative ${props.class ?? ""}`} testID="skill-canvas-frame">
      <If
        when={canvas()}
        else={
          <View class="absolute inset-0 items-center justify-center gap-3 p-4">
            <If when={loading()}>
              <Spinner size={20} />
            </If>
            <If when={err()}>
              <Text role="alert" class="text-center text-sm text-(--text-sm) text-danger" testID="skill-canvas-error">
                {err()}
              </Text>
              <Button
                variant="outlined"
                size="sm"
                align="center"
                label={t("artifact_preview_action_retry")}
                onPress={() => void load(props.endpointRef, props.skillId)}
                testID="skill-canvas-retry"
              />
            </If>
          </View>
        }
      >
        {(shown) => (
          <WebView
            ref={(node: WebViewRef) => session?.attach((message) => node.postMessage(message))}
            html={shown().html}
            baseUrl={canvasBase(props.endpointRef, props.skillId)}
            // The page's own address and nothing else: it cannot take the web view anywhere.
            allowNavigation={[`*.${CANVAS_HOST}`]}
            incognito
            onMessage={(event) => session?.receive(event.data)}
            onError={(event) => err.set(event.message || t("skills_canvas_load_failed"))}
            accessibilityLabel={shown().name}
            class="h-full w-full bg-card"
            testID="skill-canvas-web"
          />
        )}
      </If>
    </View>
  );
}

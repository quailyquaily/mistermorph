// Compact non-blocking Suggested Skill card shown below a completed turn when opt-in post-turn
// automatic skill extraction proposes creating or updating a reusable SKILL.md. State (expanded,
// editing, drafts, busy, error) lives in ChatRowContext's KeyedState so virtualized List row
// recycling preserves open previews and in-progress SKILL.md edits.
import { Scroll, Text, untracked, View } from "nsh";
import { Button as BaseButton, Input } from "nsh/base";
import { CARD_CORNERS, CONTROL_CORNERS } from "../corners";
import { SCROLLBAR } from "../motion";
import { AppMarkdownEditor } from "../shared/MarkdownEditor";
import { Button, Icon } from "../ui";
import { t } from "./i18n";
import type { KeyedState } from "./rowState";

export interface SkillSuggestionItem {
  id: string;
  topic_id: string;
  after_task_id: string;
  skill_id: string;
  name: string;
  description: string;
  content: string;
  action: "create" | "update";
  status: "pending" | "accepted" | "dismissed";
  created_at?: string;
}

export interface SkillSuggestionViewState {
  expanded: boolean;
  editing: boolean;
  draftContent: string;
  draftSkillID: string;
  busy: "" | "accept" | "dismiss";
  error: string;
}

export interface SkillSuggestionAcceptInput {
  suggestion: SkillSuggestionItem;
  skillID?: string;
  content?: string;
  done: (ok: boolean, message?: string) => void;
}

export interface SkillSuggestionDismissInput {
  suggestion: SkillSuggestionItem;
  done: (ok: boolean, message?: string) => void;
}

const EMPTY_STATE: SkillSuggestionViewState = {
  expanded: false,
  editing: false,
  draftContent: "",
  draftSkillID: "",
  busy: "",
  error: "",
};

export function normalizeSkillSuggestion(raw: any): SkillSuggestionItem | null {
  const id = String(raw?.id || "").trim();
  const skillID = String(raw?.skill_id || "").trim();
  if (!id || !skillID) return null;
  const action = String(raw?.action || "").trim().toLowerCase() === "update" ? "update" : "create";
  const rawStatus = String(raw?.status || "pending").trim().toLowerCase();
  const status = rawStatus === "accepted" || rawStatus === "dismissed" ? rawStatus : "pending";
  const name = String(raw?.name || skillID).trim() || skillID;
  return {
    id,
    topic_id: String(raw?.topic_id || "").trim(),
    after_task_id: String(raw?.after_task_id || "").trim(),
    skill_id: skillID,
    name,
    description: String(raw?.description || "").trim(),
    content: String(raw?.content || ""),
    action,
    status,
    created_at: String(raw?.created_at || "").trim() || undefined,
  };
}

export function ChatSkillSuggestionCard(props: {
  suggestion: SkillSuggestionItem;
  states: KeyedState<SkillSuggestionViewState>;
  onAccept: (input: SkillSuggestionAcceptInput) => void;
  onDismiss: (input: SkillSuggestionDismissInput) => void;
}) {
  const id = () => String(props.suggestion?.id ?? "");
  const state = () => props.states.get(id()) ?? EMPTY_STATE;
  const patch = (key: string, next: Partial<SkillSuggestionViewState>) =>
    props.states.update(key, (prev) => ({ ...(prev ?? EMPTY_STATE), ...next }));

  const status = () => props.suggestion?.status || "pending";
  const isUpdate = () => props.suggestion?.action === "update";
  const name = () => String(props.suggestion?.name || props.suggestion?.skill_id || "").trim();
  const skillID = () => String(props.suggestion?.skill_id || "").trim();
  const description = () => String(props.suggestion?.description || "").trim();
  const content = () => String(props.suggestion?.content || "");
  const title = () =>
    t(isUpdate() ? "chat_skill_suggestion_update" : "chat_skill_suggestion_create", { name: name() });
  const busy = () => state().busy !== "";

  function togglePreview() {
    const key = id();
    const cur = untracked(state);
    if (cur.expanded) {
      patch(key, { expanded: false, editing: false });
    } else {
      patch(key, { expanded: true });
    }
  }

  function startEditing() {
    const key = id();
    if (untracked(busy)) return;
    patch(key, {
      expanded: true,
      editing: true,
      draftContent: untracked(content),
      draftSkillID: untracked(skillID),
      error: "",
    });
  }

  function cancelEditing() {
    const key = id();
    if (untracked(busy)) return;
    patch(key, { editing: false, error: "" });
  }

  function accept() {
    const key = id();
    const sug = untracked(() => props.suggestion);
    const cur = untracked(state);
    if (!sug || sug.status !== "pending" || cur.busy !== "") return;
    patch(key, { busy: "accept", error: "" });
    const editedContent = cur.editing ? cur.draftContent : undefined;
    const editedSkillID = cur.editing ? cur.draftSkillID.trim() : undefined;
    props.onAccept({
      suggestion: sug,
      skillID: editedSkillID,
      content: editedContent,
      done(ok, message) {
        if (ok) {
          patch(key, { busy: "", editing: false, expanded: false, error: "" });
        } else {
          patch(key, { busy: "", error: message || t("msg_save_failed") });
        }
      },
    });
  }

  function dismiss() {
    const key = id();
    const sug = untracked(() => props.suggestion);
    const cur = untracked(state);
    if (!sug || sug.status !== "pending" || cur.busy !== "") return;
    patch(key, { busy: "dismiss", error: "" });
    props.onDismiss({
      suggestion: sug,
      done(ok, message) {
        if (ok) {
          patch(key, { busy: "", editing: false, expanded: false, error: "" });
        } else {
          patch(key, { busy: "", error: message || t("msg_save_failed") });
        }
      },
    });
  }

  return (
    <If when={status() !== "dismissed"}>
      <If
        when={status() === "pending"}
        else={
          <View
            class={`flex-row items-center gap-2 ${CARD_CORNERS} border border-line-faint bg-card px-3 py-2`}
            testID={`chat-skill-suggestion-accepted:${id()}`}
          >
            <Icon name="PhCheckCircle" size={15} color="blue" />
            <Text class="min-w-0 flex-1 text-xs text-(--text-xs) font-medium text-subtle">
              {t("chat_skill_suggestion_saved", { name: name() })}
            </Text>
            <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">{skillID()}</Text>
          </View>
        }
      >
        <View
          class={`gap-2 ${CARD_CORNERS} border border-line-soft bg-card px-3 py-2.5`}
          accessibilityLabel={title()}
          testID={`chat-skill-suggestion:${id()}`}
        >
          <View class="flex-row flex-wrap items-center gap-2">
            <View class="min-w-0 flex-1 flex-row items-center gap-2">
              <Icon name="PhMagicWand" size={15} color="blue" />
              <Text class="min-w-0 shrink text-sm text-(--text-sm) font-medium text-foreground">{title()}</Text>
            </View>
            <View class="flex-row items-center gap-1.5">
              <Button
                variant="plain"
                size="xs"
                label={t("chat_skill_suggestion_dismiss")}
                disabled={busy()}
                loading={state().busy === "dismiss"}
                onPress={dismiss}
                testID={`chat-skill-suggestion-dismiss:${id()}`}
              />
              <Button
                variant="primary"
                size="xs"
                label={t("chat_skill_suggestion_save_enable")}
                disabled={busy()}
                loading={state().busy === "accept"}
                onPress={accept}
                testID={`chat-skill-suggestion-accept:${id()}`}
              />
            </View>
          </View>

          <If when={description()}>
            <Text class="text-xs text-(--text-xs) text-subtle line-clamp-1">{description()}</Text>
          </If>

          <View class="flex-row flex-wrap items-center gap-2">
            <BaseButton
              onPress={togglePreview}
              accessibilityLabel={state().expanded ? t("chat_skill_suggestion_hide_preview") : t("chat_skill_suggestion_preview")}
              testID={`chat-skill-suggestion-toggle:${id()}`}
              class="flex-row items-center gap-1 rounded-(--radius) py-0.5 pr-1.5 hover:bg-hover"
            >
              <Icon name={state().expanded ? "PhCaretDown" : "PhCaretRight"} size={11} color="muted-foreground" />
              <Text class="text-xs text-(--text-xs) font-medium text-subtle">
                {state().expanded ? t("chat_skill_suggestion_hide_preview") : t("chat_skill_suggestion_preview")}
              </Text>
            </BaseButton>
            <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">{skillID()}</Text>
            <View class="flex-1" />
            <If when={state().expanded && !state().editing}>
              <Button
                variant="plain"
                size="xs"
                label={t("action_edit")}
                disabled={busy()}
                onPress={startEditing}
                testID={`chat-skill-suggestion-edit:${id()}`}
              />
            </If>
            <If when={state().expanded && state().editing}>
              <Button
                variant="plain"
                size="xs"
                label={t("action_cancel")}
                disabled={busy()}
                onPress={cancelEditing}
                testID={`chat-skill-suggestion-edit-cancel:${id()}`}
              />
            </If>
          </View>

          <If when={state().expanded}>
            <If
              when={state().editing}
              else={
                <Scroll
                  scrollbar={SCROLLBAR}
                  class={`grow-0 ${CONTROL_CORNERS} border border-line-faint bg-paper`}
                  style={{ maxHeight: 260, flexGrow: 0 }}
                  contentClass="px-3 py-2.5"
                >
                  <View selectable testID={`chat-skill-suggestion-preview:${id()}`}>
                    <Text class="font-mono text-xs text-(--text-xs) leading-(--leading-18-9) text-foreground">{content()}</Text>
                  </View>
                </Scroll>
              }
            >
              <View class="gap-2">
                <View class="flex-row items-center gap-2">
                  <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground">skill_id</Text>
                  <Input
                    value={state().draftSkillID}
                    onChange={({ value }) => patch(id(), { draftSkillID: value })}
                    autoComplete="off"
                    autoCapitalize="none"
                    autoCorrect={false}
                    readonly={busy()}
                    accessibilityLabel="skill_id"
                    testID={`chat-skill-suggestion-skill-id:${id()}`}
                    class={`flex-1 ${CONTROL_CORNERS} border border-input bg-field px-2.5 py-1 font-mono text-xs text-(--text-xs) text-foreground`}
                  />
                </View>
                <AppMarkdownEditor
                  value={state().draftContent}
                  onChange={(value) => patch(id(), { draftContent: value })}
                  documentKey={id()}
                  height="240px"
                  disabled={busy()}
                  accessibilityLabel="SKILL.md"
                  testID={`chat-skill-suggestion-editor:${id()}`}
                />
              </View>
            </If>
          </If>

          <If when={state().error}>
            <View role="alert" class="flex-row items-center gap-1.5" testID={`chat-skill-suggestion-error:${id()}`}>
              <Icon name="PhInfo" size={14} color="danger" />
              <Text class="min-w-0 flex-1 text-xs text-(--text-xs) text-danger">{state().error}</Text>
            </View>
          </If>
        </View>
      </If>
    </If>
  );
}

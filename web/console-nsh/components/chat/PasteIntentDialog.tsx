// The question a pasted path asks (FT223, filePaste.ts): the path is only text, so the user says
// whether the file is meant (or the directory, as the message's workspace) or its words. Two cards
// beside each other at every width, each a picture of the composer after it, as the theme picker's
// cards are pictures of the themes (components/settings/ThemePicker.tsx). Pressing a card is the whole
// answer; closing the dialog any other way is neither.
import type { JSX } from "nsh";
import { computed, effect, signal, Text, untracked, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { isMobile } from "../../lib/shell";
import { CARD_CORNERS, CONTROL_CORNERS } from "../corners";
import { Icon, Modal, type IconName } from "../ui";
import { createPartProbe, type PartLayoutListener } from "../shared/partProbe";
import type { PasteAnswer, PasteChoice } from "./filePaste";
import { t } from "./i18n";

/** The question on screen. */
export interface PasteQuestion {
  choice: PasteChoice;
  /** Why the directory cannot be the message's workspace now, or "". */
  unavailable: () => string;
}

type Take = "file" | "image" | "directory";
const TAKE_ICONS: Record<Take, IconName> = { file: "PhFile", image: "PhImage", directory: "PhCube" };

/** A picture's width over its height, the theme previews'. */
const PICTURE_RATIO = 220 / 124;

/** The composer after the answer: with what is taken pinned to it, or with the path written in it. */
function PastePicture(props: { take?: Take }) {
  const line = (width: `${number}%`, strong = false) => <View class={`h-1 rounded-full ${strong ? "bg-subtle" : "bg-line"}`} style={{ width }} />;
  return (
    <View
      class="relative justify-end overflow-hidden rounded-[4px] border border-line-faint bg-paper p-[6%]"
      style={{ aspectRatio: PICTURE_RATIO }}
      accessibilityElementsHidden
    >
      {/* The conversation over it, where there is room for one. */}
      <If when={!isMobile()}>
        <View class="absolute left-[6%] right-[40%] top-[10%] gap-1">
          {line("80%")}
          {line("55%")}
        </View>
      </If>
      <View class={`gap-1.5 ${CONTROL_CORNERS} border border-line bg-card p-1.5`}>
        <If
          when={props.take}
          else={
            <View class="h-5 flex-row items-center gap-1 px-0.5">
              <View class="min-w-0 flex-1 gap-1">
                {line("90%", true)}
                {line("60%", true)}
              </View>
              <View class="h-4 w-0.5 rounded-full bg-blue" />
            </View>
          }
        >
          <View class="h-5 flex-row items-center gap-1 self-start rounded-full bg-selection px-1.5">
            <Icon name={TAKE_ICONS[props.take ?? "file"]} size={12} color="blue" />
            <View class="h-1 w-6 rounded-full bg-blue" />
          </View>
        </If>
        <View class="flex-row items-center justify-between">
          {line("35%")}
          <View class="size-3 rounded-full bg-primary" />
        </View>
      </View>
    </View>
  );
}

export function PasteIntentDialog(props: {
  question: PasteQuestion | null;
  onAnswer: (answer: PasteAnswer) => void;
  /** The dialog has gone out. */
  onClosed?: () => void;
  /** For tests: where the cards lie on the page (`take`, `text`). */
  onPartLayout?: PartLayoutListener;
}) {
  // What is asked stays on the panel while it goes out.
  const last = signal<PasteQuestion | null>(null);
  const shown = computed(() => props.question ?? last());
  effect(() => {
    const question = props.question;
    if (question) untracked(() => last.set(question));
  });
  const take = (): Take => {
    const choice = shown()?.choice;
    if (choice?.kind === "directory") return "directory";
    return choice?.image ? "image" : "file";
  };
  const unavailable = () => (take() === "directory" ? (shown()?.unavailable() ?? "") : "");
  const takeLabel = () => t(take() === "directory" ? "chat_paste_add_workspace" : "chat_paste_upload_file");
  const takeNote = () => unavailable() || (shown()?.choice.name ?? "");
  const probe = createPartProbe(() => props.onPartLayout);
  const card = (part: "take" | "text", picture: () => JSX.Element, label: () => string, note: () => string, answer: PasteAnswer, disabled: () => boolean) => (
    <View class="min-w-0 flex-1" {...probe.probe(() => part)}>
      <BaseButton
        disabled={disabled()}
        onPress={() => props.onAnswer(answer)}
        accessibilityLabel={disabled() ? `${label()}. ${note()}` : label()}
        testID={`chat-paste-intent-${part}`}
        class={`flex-1 gap-2.5 ${CARD_CORNERS} border border-line-faint bg-card p-2.5 pb-3 hover:border-blue hover:bg-hover focus-visible:border-blue active:bg-selection disabled:border-line-faint disabled:bg-card`}
      >
        <View class={disabled() ? "opacity-50" : ""}>{picture()}</View>
        <View class="gap-0.5 px-0.5">
          <Text class={`text-sm text-(--text-sm) font-semibold ${disabled() ? "text-muted-foreground" : "text-foreground"}`}>{label()}</Text>
          <Text class={`text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground ${disabled() ? "" : "line-clamp-2"}`}>{note()}</Text>
        </View>
      </BaseButton>
    </View>
  );
  return (
    <Modal
      open={props.question !== null}
      onClose={() => props.onAnswer("cancel")}
      onClosed={props.onClosed}
      title={t("chat_paste_title")}
      closeLabel={t("action_close")}
      size="md"
      testID="chat-paste-intent"
    >
      <Text class="font-mono text-xs text-(--text-xs) text-muted-foreground line-clamp-2" testID="chat-paste-intent-path">
        {shown()?.choice.path ?? ""}
      </Text>
      <View class="flex-row items-stretch gap-3">
        {card("take", () => <PastePicture take={take()} />, takeLabel, takeNote, "take", () => unavailable() !== "")}
        {card("text", () => <PastePicture />, () => t("chat_paste_insert_text"), () => t("chat_paste_insert_text_note"), "text", () => false)}
      </View>
    </Modal>
  );
}

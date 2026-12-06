// A setting that is a longer text: a compact row (what it is at the left, an edit button at the
// right) and a dialog that edits the text in a plain field, as SettingJson does for raw JSON. The
// row never shows the value, unless asked to show how it begins (`preview`).
//
// The dialog works on a draft of its own, copied from the setting each time it opens. Cancel, the
// backdrop and Escape drop it; Apply hands it to `onChange`, which is the form's draft, not a save:
// the form's own Save persists it as before.
import { batch, signal, Text, untracked, View } from "nsh";
import { translate } from "../../lib/core/context.js";
import { Button, TextField } from "../ui";
import { SMALL_LABEL_CLASS } from "../settings-page/parts";
import { useRevealRow } from "../settings-page/reveal";
import { SettingDialog } from "./SettingDialog";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

export interface SettingTextProps {
  /** The setting's text (the form's draft). */
  value: string;
  /** Apply: the dialog's draft goes to the form's draft. */
  onChange?: (text: string) => void;
  /** The row's label, also the edit button's name and the dialog's title. */
  label: string;
  /** A description under the label. */
  note?: string;
  /** At the right of the row, before the edit button (how long the text is). */
  meta?: string;
  /** Under the row, the start of the text itself (a few lines), in the note's quiet type. */
  preview?: boolean;
  /** A field nested in an item of a list: the 12pt label, the pencil at the row's far edge. */
  small?: boolean;
  /** Read-only: the dialog cannot be opened, and one that is open cannot apply. */
  disabled?: boolean;
  placeholder?: string;
  /** Visible lines of the dialog's field (12 by default). */
  rows?: number;
  class?: string;
  testID?: string;
}

export function SettingText(props: SettingTextProps) {
  // The Settings page's search scrolls to a row by its label and marks it.
  const reveal = useRevealRow(() => props.label);
  const open = signal(false);
  const draft = signal("");
  // An input method's composition under way in the dialog's field.
  let composing = false;
  const id = (part: string) => (props.testID ? `${props.testID}-${part}` : undefined);

  const show = () => {
    if (props.disabled) return;
    // A new draft each time: what an earlier dialog left is gone.
    composing = false;
    batch(() => {
      draft.set(String(props.value ?? ""));
      open.set(true);
    });
  };

  // A setting that turns read-only under an open dialog (a save started) keeps the draft, but
  // cannot apply it.
  const apply = () => {
    if (props.disabled || !untracked(open)) return;
    const text = untracked(draft);
    open.set(false);
    if (text !== String(props.value ?? "")) props.onChange?.(text);
  };

  return (
    <View
      ref={reveal.ref}
      style={reveal.style()}
      testID={props.testID}
      class={`min-w-0 gap-1 rounded-(--radius) ${props.small ? "" : "py-1"} ${reveal.ringed() ? "ring-2 ring-blue" : ""} ${props.class ?? ""}`}
    >
     <View class={`min-w-0 flex-row items-center justify-between gap-4 ${props.small ? "h-4" : ""}`}>
      <View class="min-w-0 flex-1 gap-1">
        <Text class={`min-w-0 font-medium ${props.small ? SMALL_LABEL_CLASS : "text-sm text-(--text-sm) leading-(--leading-18-9) text-foreground"}`}>
          {props.label}
        </Text>
        <If when={props.note}>
          <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{props.note}</Text>
        </If>
      </View>
      <If when={props.meta}>
        <Text class="shrink-0 text-xs text-(--text-xs) leading-(--leading-17-4) text-muted-foreground" testID={id("meta")}>
          {props.meta}
        </Text>
      </If>
      <Button
        variant="plain"
        size="xs"
        iconOnly
        icon="PhPencilSimple"
        title={t("settings_json_edit", { name: props.label })}
        disabled={props.disabled}
        onPress={show}
        class={`shrink-0 ${props.small ? "-my-2 -mr-1.5" : ""}`}
        testID={id("edit")}
      />
     </View>
      <If when={props.preview && String(props.value ?? "").trim()}>
        <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground line-clamp-4" testID={id("preview")}>
          {String(props.value ?? "").trim()}
        </Text>
      </If>
      <SettingDialog
        open={open()}
        onOpenChange={(value) => open.set(value)}
        title={props.label}
        saveLabel={t("action_apply")}
        saveDisabled={props.disabled}
        onSave={apply}
        testID={id("dialog")}
      >
        <View class="gap-2">
          <If when={props.note}>
            <Text class="text-xs text-(--text-xs) leading-normal text-muted-foreground">{props.note}</Text>
          </If>
          <TextField
            value={draft()}
            multiline
            rows={props.rows ?? 12}
            autoFocus
            // A multiline field counts its text's height again as overflow: unclipped, a long text
            // would scroll the dialog on past the field (PORTING.md).
            inputClass="overflow-hidden"
            placeholder={props.placeholder}
            disabled={props.disabled}
            accessibilityLabel={props.label}
            onChange={(value) => draft.set(value)}
            // Escape in a focused field only leaves the field (nsh); here it drops the draft at
            // once, as it does anywhere else in the dialog. Not the Escape that cancels what an
            // input method is composing: that one is the input method's.
            onCompositionChange={(active) => {
              composing = active;
            }}
            onKeyPress={(key) => {
              if (key === "Escape" && !composing) open.set(false);
            }}
            testID={id("input")}
          />
        </View>
      </SettingDialog>
    </View>
  );
}

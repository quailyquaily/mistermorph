// The chat page's mode: Solo (one conversation that starts work threads) or Topics (the list of
// topics). One or the other, kept on this device (lib/stores/chatModeStore.js); the same choice is
// in Settings › General. Shown as a small caret beside the page's title, only where Solo exists.
import type { JSX } from "nsh";
import { DropdownMenu, MenuIconTrigger } from "../ui";
import { translate } from "../../lib/core/context.js";
import { chatModeState } from "../../lib/stores/index.js";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

/** `trigger`: what opens it in place of the caret (the phone bar's Solo island, a plain view: see `DropdownMenu`). */
export function ChatModeMenu(props: { testID?: string; trigger?: JSX.Element }) {
  return (
    <DropdownMenu
      label={t("chat_mode_label")}
      align="start"
      testID={props.testID ?? "chat-mode-menu"}
      trigger={props.trigger ?? <MenuIconTrigger icon="PhCaretDown" label={t("chat_mode_label")} testID={`${props.testID ?? "chat-mode-menu"}-trigger`} />}
      items={[
        { id: "solo", label: t("chat_topic_solo"), icon: "PhUserCircle", checked: chatModeState.mode === "solo", onSelect: () => chatModeState.setMode("solo") },
        { id: "topics", label: t("chat_topics_title"), icon: "PhChats", checked: chatModeState.mode !== "solo", onSelect: () => chatModeState.setMode("topics") },
      ]}
    />
  );
}

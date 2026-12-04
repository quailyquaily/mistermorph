// The chat's mode in Settings › General, as the Theme row beside it (ThemePicker.tsx): one quiet
// row (the Chat mode label, the current mode's name, its line and its drawing) that opens a dialog
// as a whole, and the dialog, with the mode menu's two cards (components/chat/ChatModeMenu.tsx).
// Choosing a mode shows it at once and keeps it on this device (lib/stores/chatModeStore.js).
import { signal, Text, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { translate } from "../../lib/core/context.js";
import { ChatModeArt, ChatModeCards, currentChatMode } from "../chat/ChatModeMenu";
import { Icon, Modal } from "../ui";
import { useRevealRow } from "../settings-page/reveal";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

export function ChatModeSetting() {
  const open = signal(false);
  const mode = () => currentChatMode();
  // Found by the settings search under "Chat mode", and ringed when it leads here.
  const reveal = useRevealRow(() => t("settings_chat_mode_title"));
  return (
    <View
      ref={reveal.ref}
      style={reveal.style()}
      class={`rounded-(--radius) border-t border-line-soft ${reveal.ringed() ? "ring-2 ring-blue" : ""}`}
      testID="settings-chat-mode"
    >
      <BaseButton
        onPress={() => open.set(true)}
        accessibilityLabel={`${t("settings_chat_mode_title")}, ${mode().label}`}
        testID="settings-chat-mode-row"
        class="-mx-2 flex-row items-center gap-4 rounded-(--radius) px-2 py-3 transition-colors duration-120 hover:bg-hover focus-visible:bg-hover active:bg-selection"
      >
        <View class="min-w-0 flex-1 gap-1">
          <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("settings_chat_mode_title")}</Text>
          <Text class="text-(--text-13) leading-(--leading-17) text-foreground" testID="settings-chat-mode-name">
            {mode().label}
          </Text>
          <Text class="text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground">{mode().note}</Text>
        </View>
        <View class="shrink-0 flex-row items-center gap-3">
          <Each of={[mode().id]} key={(id) => id}>
            {(id) => <ChatModeArt mode={id()} />}
          </Each>
          <Icon name="PhCaretRight" size={14} color="muted-foreground" />
        </View>
      </BaseButton>
      <Modal open={open()} onClose={() => open.set(false)} title={t("settings_chat_mode_title")} size="md" testID="settings-chat-modes">
        <ChatModeCards label={t("settings_chat_mode_title")} testID="settings-chat-mode" groupTestID="settings-chat-mode-cards" />
      </Modal>
    </View>
  );
}

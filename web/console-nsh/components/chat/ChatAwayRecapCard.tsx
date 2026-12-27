// An inline away recap card spliced after an anchor task row in the conversation timeline (FT369):
// calm, muted, full-width, rounded 1px muted border on a soft surface, with a history/clock icon +
// "Recap" header, optional muted "Original request: <ask>" line (hidden when empty), and the plain
// recap text. No modal or dialog.
import { Text, View } from "nsh";
import { CARD_CORNERS } from "../corners";
import { Icon } from "../ui";
import { t } from "./i18n";

export function ChatAwayRecapCard(props: { item: Record<string, any> }) {
  const ask = () => String(props.item?.ask ?? "").trim();
  const recap = () => String(props.item?.text ?? "").trim();
  return (
    <View
      class={`w-full gap-1.5 ${CARD_CORNERS} border border-line-soft bg-float px-3.5 py-3`}
      role="region"
      accessibilityLabel={t("chat_away_recap_title")}
      testID="chat-away-recap-card"
    >
      <View class="min-h-4 flex-row items-center gap-1.5" testID="chat-away-recap-header">
        <Icon name="PhClockCounterClockwise" size={14} color="muted-foreground" />
        <Text
          class="text-xs text-(--text-xs) font-medium leading-(--leading-16) text-muted-foreground"
          testID="chat-away-recap-title"
        >
          {t("chat_away_recap_title")}
        </Text>
      </View>
      <If when={Boolean(ask())}>
        <Text
          class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground"
          testID="chat-away-recap-ask"
        >
          {t("chat_away_recap_original_request", { ask: ask() })}
        </Text>
      </If>
      <Text
        class="text-sm text-(--text-sm) leading-(--leading-20) text-subtle"
        testID="chat-away-recap-text"
      >
        {recap()}
      </Text>
    </View>
  );
}

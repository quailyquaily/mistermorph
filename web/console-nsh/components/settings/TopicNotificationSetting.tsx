// The notifications row of Settings' System section (the Vue console's TopicNotificationSetting):
// what it does, and the button that asks for the permission and says its state (Enable
// notifications, Enabled, Blocked, Unavailable). The host answers both (lib/platform.ts).
import { cleanup, effect, signal, Text, untracked, View } from "nsh";
import { isDesktop, isMobile as isPhoneApp, onVisibilityChange, requestNotificationPermission, type NotificationPermission } from "../../lib/platform";
import { topicNotificationPermission } from "../../lib/core/topic-task-notifications.js";
import { isMobile } from "../../lib/shell";
import { Button } from "../ui";
import { t } from "./DialogShell";

// What a state that cannot be changed here says in place of the hint: how to change it, or why
// not. The phone app's permission lives in the system's settings, not a browser's; the desktop
// app's "unsupported" is a missing system notification service, not a browser context.
function noteKey(permission: NotificationPermission) {
  if (permission !== "denied" && permission !== "unsupported") return "topic_notifications_hint";
  if (isPhoneApp()) return `topic_notifications_${permission}_app`;
  if (isDesktop() && permission === "unsupported") return "topic_notifications_unsupported_desktop";
  return `topic_notifications_${permission}`;
}

/** The control's own words for the state: it is the one place the row says it. */
const STATE_LABELS: Record<NotificationPermission, string> = {
  default: "topic_notifications_enable",
  granted: "topic_notifications_on",
  denied: "topic_notifications_blocked",
  unsupported: "topic_notifications_unavailable",
};

export function TopicNotificationSetting() {
  const permission = signal<NotificationPermission>("default");
  const requesting = signal(false);
  let seq = 0;

  async function refresh() {
    const current = ++seq;
    try {
      const value = (await topicNotificationPermission()) as NotificationPermission;
      if (current === seq) permission.set(value);
    } catch (error) {
      console.warn("could not read the notification permission:", (error as Error)?.message || error);
    }
  }

  async function requestPermission() {
    if (untracked(requesting)) return;
    const current = (await topicNotificationPermission()) as NotificationPermission;
    if (current !== "default") {
      permission.set(current);
      return;
    }
    requesting.set(true);
    seq += 1;
    try {
      permission.set(await requestNotificationPermission());
    } catch (error) {
      console.warn("could not ask for notifications:", (error as Error)?.message || error);
      void refresh();
    } finally {
      requesting.set(false);
    }
  }

  effect(() => untracked(() => void refresh()));
  // The user may change it in the browser or the system while the console is in the background.
  cleanup(onVisibilityChange(() => void refresh()));

  return (
    <View class={`gap-4 py-3 ${isMobile() ? "" : "flex-row items-center"}`} testID="topic-notifications">
      <View class="min-w-0 flex-1 gap-1">
        <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("topic_notifications_title")}</Text>
        {/* One note: what the setting does, or, blocked or unavailable, what to do about it. The
            state itself is the button's: no line of its own. */}
        <Text class="text-xs text-(--text-xs) leading-(--leading-20-3) text-muted-foreground" testID={`topic-notifications-note.${permission()}`}>
          {t(noteKey(permission()))}
        </Text>
      </View>
      <Button
        variant="outlined"
        size="md"
        class={isMobile() ? "self-stretch" : "min-w-[180px]"}
        label={t(STATE_LABELS[permission()] ?? "topic_notifications_enable")}
        disabled={permission() !== "default"}
        loading={requesting()}
        onPress={() => void requestPermission()}
        testID="topic-notifications-enable"
      />
    </View>
  );
}

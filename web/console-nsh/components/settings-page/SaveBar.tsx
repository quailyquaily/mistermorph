// The Settings page's one save bar (the Vue page's `.settings-save-bar`): what has unsaved changes,
// or what a save could not save, with Discard and Save. A section and its side pane both save here.
import { cleanup, createMotion, effect, signal, Text, untracked, View, token, windowSize } from "nsh";
import { sidePaneRoom } from "../shared/sidePaneWidth";
import { sidePaneOver } from "../shared/sidePaneOver";
import { capsuleClass, capsuleStyle } from "../capsuleLook";
import { elev1 } from "../elevation";
import { Button, Icon } from "../ui";
import { MOTION_EASE, MOTION_NORMAL, motionMs } from "../motion";
import { t } from "../../pages/settings/i18n";
import { CARD_CORNERS } from "../corners";

/**
 * The bar floats at the bottom of the window (`position: fixed`), centred, over the section and
 * its side pane alike (while a pane is open the pane draws it, above its scrim:
 * shared/sidePaneOver.ts): a 7pt waiting mark, "Unsaved changes (n)" with what is unsaved in mono
 * after it, and Save. It slides up 12pt and fades in when there is something to save, and back
 * down when there is not (`.settings-save-bar-enter/leave`, 180ms); it stays mounted until the
 * exit has played.
 */
export function SettingsSaveBar(props: {
  visible: boolean;
  /** The labels of what is unsaved. */
  items: string[];
  /** What a save could not save ("" when the last save went through). */
  failed: string;
  saving: boolean;
  busy: boolean;
  onSave: () => void;
  /** The bar sits over an open side pane (a drawer), so what is edited there can be saved from it. */
  overSheet?: boolean;
}) {
  // Over an open pane the bar keeps to the page's side of the drawer where the window has the
  // room, so it covers neither the pane's action row nor a popup opened in the pane (the bar is
  // above both), at the width the drawer has (components/shared/sidePaneWidth.tsx). On
  // a window too narrow for that (a phone) the bar is across the drawer's foot, as before.
  const besidePane = () => {
    if (!props.overSheet) return 0;
    const width = windowSize().width;
    const pane = sidePaneRoom();
    return width - pane >= 360 ? pane : 0;
  };
  const motion = createMotion({ initial: { opacity: 0, translateY: 12 } });
  const mounted = signal(false);
  let seq = 0;
  effect(() => {
    const visible = props.visible;
    untracked(() => {
      const run = ++seq;
      const duration = motionMs(MOTION_NORMAL);
      const timing = { duration, easing: MOTION_EASE };
      // Each channel turns from where it is, so a bar that comes back mid-exit does not jump.
      if (visible) {
        mounted.set(true);
        void motion.opacity.timing(1, timing);
        void motion.translateY.timing(0, timing);
        return;
      }
      if (!mounted()) return;
      void motion.translateY.timing(12, timing);
      void motion.opacity.timing(0, timing).then(() => {
        if (run === seq) mounted.set(false);
      });
    });
  });
  const bar = () => (
      <View
        class={`${props.overSheet ? "absolute" : "fixed"} bottom-4 left-0 items-center px-4`}
        style={{ right: besidePane(), zIndex: 90, pointerEvents: "box-none" }}
      >
        <View
          role="region"
          accessibilityLabel={t("settings_save_bar_label")}
          testID="settings-save-bar"
          class={`max-w-160 flex-row items-center gap-3 ${capsuleClass(true)} py-[3px] pl-4 pr-[3px]`}
          style={{ ...motion.style, ...capsuleStyle(true), minHeight: 46 }}
        >
          <View class={`size-[7px] shrink-0 rounded-full ${props.failed ? "bg-danger" : "bg-status-pending"}`} accessibilityElementsHidden />
          <View class="min-w-0 shrink flex-row flex-wrap items-baseline gap-x-2.5 gap-y-0.5">
            <If
              when={props.failed}
              else={
                <>
                  <Text class="text-sm text-(--text-sm) font-semibold text-foreground" testID="settings-save-bar-count">
                    {t("settings_save_bar_count", { count: props.items.length })}
                  </Text>
                  <Text class="min-w-0 shrink font-mono text-xs text-(--text-xs) text-muted-foreground" style={{ numberOfLines: 1 }} testID="settings-save-bar-items">
                    {props.items.join(" · ")}
                  </Text>
                </>
              }
            >
              <Text class="text-sm text-(--text-sm) text-subtle" testID="settings-save-bar-failed">
                {t("settings_save_bar_failed", { items: props.failed })}
              </Text>
            </If>
          </View>
          <Button
            variant="primary"
            size="sm"
            pill
            label={t("action_save")}
            loading={props.saving}
            disabled={props.busy || props.items.length === 0}
            onPress={props.onSave}
            testID="settings-save-bar-save"
          />
        </View>
      </View>
  );
  // Over an open pane the pane draws the bar, in the sheet's own layer; otherwise the page does.
  const inPane = () => mounted() && !!props.overSheet;
  effect(() => {
    const on = inPane();
    untracked(() => {
      if (on) sidePaneOver.set(bar);
      else if (sidePaneOver() === bar) sidePaneOver.set(null);
    });
  });
  cleanup(() => {
    if (untracked(sidePaneOver) === bar) sidePaneOver.set(null);
  });
  return <If when={mounted() && !props.overSheet}>{bar()}</If>;
}

/** The banner of a saved change that needs a restart (`.settings-restart-banner`). */
export function SettingsRestartBanner(props: {
  pending: boolean;
  busy: boolean;
  restarting: boolean;
  tasksRunning: boolean;
  error: string;
  onRestart: (force: boolean) => void;
  onCancelForce: () => void;
  /** The room at the top of the panel's scroll that a bar covers (a phone's glass bar): the banner sticks below it. */
  topInset?: number;
}) {
  return (
    <If when={props.pending}>
      {/* Vue's .settings-restart-banner: sticky 8pt below the top of the panel's scroll, so a save
          made further down still shows it; an opaque tint (orange-light 10% into the paper) since
          the content scrolls under it. */}
      <View
        testID="settings-restart-banner"
        class={`${CARD_CORNERS} flex-row flex-wrap items-center gap-3 border border-warn/45 px-3.5 py-2.5`}
        style={{ boxShadow: elev1(), position: "sticky", top: 8 + (props.topInset ?? 0), zIndex: 5, backgroundColor: `color-mix(in srgb, ${token("warn")} 10%, ${token("paper")})` }}
      >
        <View class={props.restarting ? "animate-spin" : ""} style={{ animationDuration: 800 }}>
          <Icon name="PhArrowClockwise" size={18} color="warn" />
        </View>
        <View class="min-w-60 flex-1 gap-0.5">
          <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-foreground">
            {props.restarting
              ? t("settings_restart_restarting")
              : props.tasksRunning
                ? t("settings_restart_tasks_running")
                : t("settings_restart_pending")}
          </Text>
          <If when={props.error}>
            <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-danger">{props.error}</Text>
          </If>
        </View>
        <If when={!props.restarting}>
          <View class="flex-row items-center gap-2">
            <If
              when={props.tasksRunning}
              else={
                <Button
                  variant="primary"
                  size="xs"
                  pill
                  label={t("settings_restart_now")}
                  loading={props.busy}
                  onPress={() => props.onRestart(false)}
                  testID="settings-restart-now"
                />
              }
            >
              <Button variant="plain" size="xs" pill label={t("action_cancel")} disabled={props.busy} onPress={props.onCancelForce} />
              <Button
                variant="primary"
                size="xs"
                pill
                label={t("settings_restart_anyway")}
                loading={props.busy}
                onPress={() => props.onRestart(true)}
                testID="settings-restart-anyway"
              />
            </If>
          </View>
        </If>
      </View>
    </If>
  );
}

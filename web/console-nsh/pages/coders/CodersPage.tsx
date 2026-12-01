// Coding agents: the subscription quota of each local coding CLI the coder tool runs (Codex,
// Claude Code, the Antigravity CLI), from GET /stats/coder/quota (internal/coderusage).
//
// A panel per coder: its maker's mark, its name and its plan; a tank of water per window
// (5 hours, 7 days, a model's own week; the Antigravity CLI's per model group), the water the
// share of the window left (components/observe/QuotaTank.tsx). Under each tank that share, in
// amber or red near the limit, and when the window starts again.
//
// Opening the page shows the saved quotas at once and reads every installed coder's now (Codex's
// app server, Claude Code's and the Antigravity CLI's /usage: no quota used); the panels say
// "Reading…" meanwhile. "Read again" drains the tanks and pours them again from the new read. A
// coder run saves its coder's quota too.
//
// It opens from Usage (its bar's Coding agents button) and goes back there.
import { batch, effect, signal, Text, untracked, View } from "nsh";
import { endpointState, runtimeApiFetch } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { useScrollMemory } from "../../lib/scrollMemory";
import { onSystemBack, openParentPage } from "../../lib/systemBack";
import { BackButton, Button, Page, PageTitle, ProgressBar } from "../../components/ui";
import { InlineNotice } from "../../components/settings/DialogShell";
import { LogoMark } from "../../components/shared/LogoMark";
import { t } from "../../components/observe/parts";
import { CARD_CORNERS } from "../../components/corners";
import { QuotaTank } from "../../components/observe/QuotaTank";
import {
  CODERS,
  normalizeCoderQuota,
  runsOutAt,
  shownCoders,
  untilText,
  windowExpired,
  windowLabel,
  windowTone,
  type CoderQuotaPayload,
  type QuotaWindow,
} from "../../components/observe/coder-quota";
import claudeLogo from "../../assets/model-vendors/claude.svg";
import geminiLogo from "../../assets/model-vendors/gemini.png";
import openaiLogo from "../../assets/model-vendors/openai.svg";

const EMPTY: CoderQuotaPayload = { quotas: [], available: {}, errors: {} };

/** Each coder's maker's mark. */
const LOGOS: Record<string, any> = { codex: openaiLogo, claude: claudeLogo, agy: geminiLogo };

/** A tank's least width, its gap to the next, and a panel's padding and gap to the next (points). */
const TANK_MIN = 112;
const TANK_GAP = 12;
const PANEL_PAD = 16;
const PANEL_GAP = 14;

/** The width a panel of `tanks` tanks needs. */
const panelNeeds = (tanks: number) => Math.max(1, tanks) * TANK_MIN + Math.max(0, tanks - 1) * TANK_GAP + PANEL_PAD * 2 + 2;

export function CodersPage() {
  const payload = signal<CoderQuotaPayload>(EMPTY);
  const loaded = signal(false);
  const reading = signal(false);
  // "Read again" was pressed: the tanks stay empty until the read answers.
  const drained = signal(false);
  const err = signal("");

  const back = () => void openParentPage(endpointRoutePath(endpointState.selectedRef, "/stats"));
  onSystemBack(() => true, back);

  const installed = () => CODERS.some((coder) => payload().available[coder.backend] === true);

  /** The saved quotas (GET), or each installed coder's read now (POST …/refresh). */
  async function load(read: boolean) {
    batch(() => {
      if (read) reading.set(true);
      err.set("");
    });
    try {
      const data = read ? await runtimeApiFetch("/stats/coder/quota/refresh", { method: "POST" }) : await runtimeApiFetch("/stats/coder/quota");
      payload.set(normalizeCoderQuota(data));
    } catch (e: any) {
      err.set(e?.message || t("msg_load_failed"));
    } finally {
      batch(() => {
        if (read) reading.set(false);
        drained.set(false);
        loaded.set(true);
      });
    }
  }

  effect(() => {
    const ref = String(endpointState.selectedRef || "").trim();
    untracked(() => {
      if (!ref) return;
      payload.set(EMPTY);
      loaded.set(false);
      // The saved quotas at once, then the installed coders' read now.
      void load(false).then(() => {
        if (untracked(installed)) void load(true);
      });
    });
  });

  const readAgain = () => {
    if (untracked(reading)) return;
    drained.set(true);
    void load(true);
  };


  const memory = useScrollMemory({ column: 2, area: "body", ready: () => loaded() });
  return (
    <Page
      leading={
        <View class="flex-1 flex-row items-center gap-2">
          <BackButton title={t("nav_stats")} onPress={back} testID="coders-back" />
          <PageTitle text={t("stats_coders_title")} />
        </View>
      }
      actions={
        <If when={installed()}>
          <Button variant="outlined" icon="PhArrowClockwise" label={t("stats_coders_read_again")} loading={reading()} onPress={readAgain} testID="coders-read-again" />
        </If>
      }
      error={err()}
      memory={memory}
      testID="coders-page"
    >
      <If when={!loaded()}>
        <ProgressBar indeterminate label={t("runtime_loading")} />
      </If>
      <If when={loaded() && shownCoders(payload()).length === 0 && !err()}>
        <Text class="text-sm text-(--text-sm) text-subtle" testID="coders-none">
          {t("stats_coders_empty")}
        </Text>
      </If>
      <CodersBoard payload={payload()} reading={reading()} drained={drained()} />
    </Page>
  );
}

/**
 * The page's content: a panel per coder shown, a tank per window. It asks nothing of the console
 * (a fixture mounts it with quotas of its own).
 */
export function CodersBoard(props: { payload: CoderQuotaPayload; reading: boolean; drained: boolean }) {
  const width = signal(0);
  const coders = () => shownCoders(props.payload);
  // A phone's width (or a column as narrow): shorter tanks, smaller text, tighter gaps.
  const phone = () => !wide() && width() > 0 && width() < 560;
  // Side by side while every panel's tanks fit at their least width; stacked otherwise.
  const needs = (coder: ReturnType<typeof coders>[number]) => panelNeeds(coder.quota?.windows.length ?? 1);
  const wide = () => coders().length > 0 && width() >= coders().reduce((sum, coder) => sum + needs(coder), 0) + PANEL_GAP * (coders().length - 1);
  const look = (): Look => ({
    tankHeight: wide() ? 300 : phone() ? 112 : 160,
    tankGap: phone() ? 10 : TANK_GAP,
    small: phone(),
  });
  const pad = () => (phone() ? 12 : PANEL_PAD);
  return (
    <View
      class={wide() ? "flex-row items-stretch" : ""}
      style={{ gap: phone() ? 8 : PANEL_GAP }}
      onLayout={(event) => width.set(event.bounds.size.width)}
    >
      <Each of={coders()} key={(coder) => coder.backend}>
        {(coder, index) => (
          <View
            class={`${CARD_CORNERS} border border-line-soft bg-card`}
            style={{ padding: pad(), rowGap: pad() === 12 ? 12 : 16, ...(wide() ? { flexGrow: needs(coder()), flexShrink: 1, flexBasis: 0, minWidth: 0 } : {}) }}
            testID={`stats-coder-${coder().backend}`}
          >
            {/* Its maker's mark (on the plate every brand mark has: docs/console/logo-marks.md), its
                name, and its plan; while it is read, that it is. */}
            <View class="min-h-[22px] flex-row items-center gap-2">
              <LogoMark src={LOGOS[coder().backend]} shape="square" size={20} />
              <Text role="header" class="line-clamp-1 min-w-0 flex-1 text-(--text-15) font-medium text-foreground">
                {coder().title}
              </Text>
              <Text class="shrink-0 font-mono text-xs text-(--text-xs) text-muted-foreground">
                {props.reading && coder().available ? t("stats_coders_reading") : planName(coder().quota?.plan)}
              </Text>
            </View>
            <If
              when={(coder().quota?.windows.length ?? 0) > 0}
              else={
                // Nothing saved yet: a scanning line while it is read; after, why not.
                <If
                  when={props.reading && coder().available}
                  else={
                    <Text class="text-sm text-(--text-sm) text-muted-foreground" testID={`stats-coder-${coder().backend}-empty`}>
                      {t("stats_coders_empty")}
                    </Text>
                  }
                >
                  <View testID={`stats-coder-${coder().backend}-loading`}>
                    <ProgressBar indeterminate label={t("stats_coders_reading")} />
                  </View>
                </If>
              }
            >
              <View class="flex-row" style={{ gap: look().tankGap }}>
                <Each of={coder().quota?.windows ?? []} key={(w) => w.kind}>
                  {(w, tankIndex) => (
                    <WindowTank
                      window={w()}
                      look={look()}
                      drained={props.drained}
                      delay={index() * 180 + tankIndex() * 120}
                      testID={`stats-coder-${coder().backend}-${w().kind}`}
                    />
                  )}
                </Each>
              </View>
            </If>
            <If when={coder().error}>
              <InlineNotice type="error" text={coder().error} testID={`stats-coder-${coder().backend}-error`} />
            </If>
          </View>
        )}
      </Each>
    </View>
  );
}

/** How big the tanks and their text are: tall in a row, short when stacked, smaller on a phone. */
interface Look {
  tankHeight: number;
  tankGap: number;
  small: boolean;
}

/** A plan as the CLI names it, with a capital: "pro" → "Pro". */
const planName = (plan: string | undefined) => (plan ? plan.charAt(0).toUpperCase() + plan.slice(1) : "");

/**
 * One window: its name (and its model group) over its tank, and under it the share left, in amber
 * or red near the limit, and when it starts again. A window whose reset has passed started again:
 * what it said is no longer what is used, so its tank is empty and its share a dash.
 */
function WindowTank(props: { window: QuotaWindow; look: Look; drained: boolean; delay: number; testID: string }) {
  const used = () => props.window.used_percent;
  const expired = () => windowExpired(props.window);
  const known = () => !expired() && used() !== undefined;
  const left = () => (known() ? 100 - Math.round(used()!) : null);
  const tone = () => (known() ? windowTone(props.window) : undefined);
  const share = () => (left() === null ? "—" : `${left()}%`);
  // "2d 6h" held together: a narrow tank's caption breaks after "Resets in", not inside the time.
  const until = () => (expired() ? "" : untilText(props.window.resets_at).replace(/ /g, "\u00a0"));
  // Used faster than its time runs: when it runs out at that pace, which comes before its reset.
  const runsOut = () => (expired() ? "" : untilText(runsOutAt(props.window)).replace(/ /g, "\u00a0"));
  // A tap on "Runs out in" shows when it resets instead, and another one switches back.
  const resetShown = signal(false);
  const warning = () => !!runsOut() && !resetShown();
  const caption = () =>
    expired()
      ? t("stats_coders_reset_passed")
      : warning()
        ? t("stats_coders_runs_out", { time: runsOut() })
        : until()
          ? t("stats_coders_resets_in", { time: until() })
          : "";
  const usedUp = () => known() && (used() ?? 0) >= 100;
  const name = () => `${props.window.group ? `${props.window.group} ` : ""}${windowLabel(props.window)}`;
  const label = () => `${name()}: ${t("stats_coders_left", { share: share() })}${caption() ? `, ${caption()}` : ""}`;
  // The small text: 12pt, 11 on a phone, where a tank is some 100pt wide.
  const small = () => (props.look.small ? "text-(--text-11)" : "text-xs text-(--text-xs)");
  const shareClass = () => (tone() === "danger" ? "text-danger" : tone() === "warn" ? "text-warn-dark" : "text-foreground");
  return (
    <View class="min-w-0 flex-1 gap-2" testID={props.testID}>
      <View class="min-w-0 flex-row items-baseline gap-1.5">
        <Text class={`shrink-0 font-mono font-medium text-foreground ${small()}`}>{windowLabel(props.window)}</Text>
        <If when={props.window.group}>
          <Text class={`line-clamp-1 min-w-0 flex-1 font-mono text-muted-foreground ${small()}`}>
            {props.window.group ?? ""}
          </Text>
        </If>
      </View>
      <QuotaTank
        level={left() === null ? null : left()! / 100}
        drained={props.drained}
        napping={usedUp()}
        delay={props.delay}
        height={props.look.tankHeight}
        label={label()}
        testID={`${props.testID}-tank`}
      />
      <View class="mt-0.5 gap-1">
        <Text
          class={`font-mono font-medium leading-none tabular-nums ${props.look.small ? "text-(--text-22) tracking-[-1.1px]" : "text-(--text-32) tracking-[-1.6px]"} ${shareClass()}`}
          testID={`${props.testID}-left`}
        >
          {share()}
        </Text>
        <Text
          role={runsOut() ? "button" : undefined}
          onPress={() => runsOut() && resetShown.set(!untracked(resetShown))}
          class={`self-start font-mono leading-(--leading-16) tabular-nums ${small()} ${usedUp() ? "text-danger" : warning() ? "text-warn-dark" : "text-muted-foreground"} ${runsOut() ? "cursor-pointer select-none" : ""}`}
          testID={`${props.testID}-detail`}
        >
          {caption() || " "}
        </Text>
      </View>
    </View>
  );
}

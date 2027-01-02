// Coding agents: the subscription quota of each local coding CLI the coder tool runs (Codex,
// Claude Code, the Antigravity CLI, Grok Build, GitHub Copilot, Muse Code), from GET
// /stats/coder/quota (internal/coderusage).
//
// A panel per coder: its maker's mark, its name and its plan; a tank of water per window
// (5 hours, 7 days, a model's own week; the Antigravity CLI's per model group), the water the
// share of the window left (components/observe/QuotaTank.tsx). Under each tank that share, in
// amber or red near the limit, and when the window starts again.
//
// Opening the page shows any saved quotas and reads every installed coder's now (no quota used).
// For a verified shared Grok pool, the Console can show the last reading with its timestamp
// while it reads a new one. The panels say "Reading…" meanwhile (or show a spinner if too narrow),
// and the water moves to the new levels when the read answers. A coder
// run saves its coder's quota too. Only a coder whose CLI is installed here has a panel. One with
// nothing to read (Grok Build without a sign-in), or whose read failed (no sign-in, an API key in
// place of a subscription), says why in one line of grey text: no alarm, and all the panel says
// unless it has tanks from an earlier read, which stay over it.
//
// The panels are side by side, in the fixed order, while they fit at their least widths. When they
// do not (a phone), they go in rows: the panels with the most tanks first, each row holding as many
// as fit, sharing its width in proportion to their least widths (packCoderRows).
//
// It opens from Usage (its bar's Coding agents button) and goes back there.
import { batch, cleanup, effect, signal, Text, untracked, View } from "nsh";
import { endpointState, formatTime, runtimeApiFetchForEndpoint } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { useScrollMemory } from "../../lib/scrollMemory";
import { onSystemBack, openParentPage } from "../../lib/systemBack";
import { BackButton, Page, ProgressBar, Spinner } from "../../components/ui";
import { LogoMark } from "../../components/shared/LogoMark";
import { t } from "../../components/observe/parts";
import { CARD_CORNERS } from "../../components/corners";
import { QuotaTank } from "../../components/observe/QuotaTank";
import {
  CODERS,
  coderNeeds,
  codersFitOneRow,
  mergeCoderQuota,
  normalizeCoderQuota,
  packCoderRows,
  PANEL_GAP,
  PANEL_PAD,
  runsOutAt,
  shownCoders,
  TANK_GAP,
  untilText,
  windowExpired,
  windowLabel,
  windowTone,
  type CoderQuotaPayload,
  type QuotaWindow,
} from "../../components/observe/coder-quota";
import claudeLogo from "../../assets/model-vendors/claude.svg";
import copilotLogo from "../../assets/model-vendors/copilot.svg";
import geminiLogo from "../../assets/model-vendors/gemini.png";
import metaLogo from "../../assets/model-vendors/meta.svg";
import openaiLogo from "../../assets/model-vendors/openai.svg";
import xaiLogo from "../../assets/model-vendors/xai.svg";

const EMPTY: CoderQuotaPayload = { quotas: [], available: {}, errors: {}, notes: {} };

/** Each coder's maker's mark. */
const LOGOS: Record<string, any> = { codex: openaiLogo, claude: claudeLogo, agy: geminiLogo, grok: xaiLogo, copilot: copilotLogo, muse: metaLogo };

export function CodersPage() {
  const payload = signal<CoderQuotaPayload>(EMPTY);
  const loaded = signal(false);
  const reading = signal(false);
  const grokReading = signal<boolean | undefined>(undefined);
  const err = signal("");

  const back = () => void openParentPage(endpointRoutePath(endpointState.selectedRef, "/stats"));
  onSystemBack(() => true, back);

  let generation = 0;
  effect(() => {
    const ref = String(endpointState.selectedRef || "").trim();
    const request = ++generation;
    const active = () => request === generation && endpointState.selectedRef === ref;
    untracked(() => {
      batch(() => {
        payload.set(EMPTY);
        loaded.set(false);
        reading.set(false);
        grokReading.set(undefined);
        err.set("");
      });
      if (ref) void load();
    });

    async function load() {
      try {
        const saved = await runtimeApiFetchForEndpoint(ref, "/stats/coder/quota");
        if (!active()) return;
        const initial = normalizeCoderQuota(saved);
        const installed = CODERS.some((coder) => initial.available[coder.backend] === true);
        batch(() => {
          payload.set(initial);
          loaded.set(true);
          reading.set(installed);
        });
        if (!installed) return;
        const share = initial.available.grok && saved?.grok_share?.pool && saved?.grok_share?.instance_id;
        if (share && saved?.split_grok_refresh === true) {
          const otherInstalled = CODERS.some((coder) => coder.backend !== "grok" && initial.available[coder.backend] === true);
          batch(() => {
            grokReading.set(true);
            reading.set(otherInstalled);
          });
          await Promise.all([
            readPart("?share=grok&grok=only", true),
            otherInstalled ? readPart("?grok=skip", false) : undefined,
          ]);
          return;
        }
        const path = `/stats/coder/quota/refresh${share ? "?share=grok" : ""}`;
        const fresh = await runtimeApiFetchForEndpoint(ref, path, { method: "POST" });
        if (active()) payload.set(normalizeCoderQuota(fresh));
      } catch (e: any) {
        if (active()) err.set(e?.message || t("msg_load_failed"));
      } finally {
        if (active()) batch(() => {
          loaded.set(true);
          reading.set(false);
        });
      }
    }

    async function readPart(query: string, grok: boolean) {
      try {
        const fresh = await runtimeApiFetchForEndpoint(ref, `/stats/coder/quota/refresh${query}`, { method: "POST" });
        if (active()) payload.set(mergeCoderQuota(untracked(payload), normalizeCoderQuota(fresh), grok));
      } catch (e: any) {
        if (!active()) return;
        const message = e?.message || t("msg_load_failed");
        if (grok) {
          // Clear an unconfirmed number rather than let it look current after a failed read.
          payload.set(mergeCoderQuota(untracked(payload), { ...EMPTY, available: { grok: true }, errors: { grok: message } }, true));
        } else {
          err.set(message);
        }
      } finally {
        if (active()) {
          if (grok) grokReading.set(false);
          else reading.set(false);
        }
      }
    }
  });

  cleanup(() => { generation += 1; });

  const memory = useScrollMemory({ column: 2, area: "body", ready: () => loaded() });
  return (
    <Page
      title={t("stats_coders_title")}
      back={<BackButton title={t("nav_stats")} onPress={back} testID="coders-back" />}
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
      <CodersBoard payload={payload()} reading={reading()} grokReading={grokReading()} />
    </Page>
  );
}

/**
 * The page's content: a panel per coder shown, a tank per window. It asks nothing of the console
 * (a fixture mounts it with quotas of its own).
 */
export function CodersBoard(props: { payload: CoderQuotaPayload; reading: boolean; grokReading?: boolean }) {
  const width = signal(0);
  const coders = () => shownCoders(props.payload);
  const isReading = (backend: string) => backend === "grok" ? (props.grokReading ?? props.reading) : props.reading;
  // A phone's width (or a column as narrow): shorter tanks, smaller text, tighter gaps.
  const phone = () => !wide() && width() > 0 && width() < 560;
  // Side by side, in the fixed order, while every panel's tanks fit at their least width; in rows
  // otherwise, the panels with the most tanks first.
  const wide = () => codersFitOneRow(coders(), width());
  const rows = () => (wide() ? [coders()] : packCoderRows(coders(), width())).map((row) => ({ key: row.map((c) => c.backend).join("+"), coders: row }));
  const look = (): Look => ({
    tankHeight: wide() ? 300 : phone() ? 112 : 160,
    tankGap: phone() ? 10 : TANK_GAP,
    small: phone(),
  });
  const pad = () => (phone() ? 12 : PANEL_PAD);
  const gap = () => (phone() ? 8 : PANEL_GAP);
  // A panel too narrow for "Reading…" beside its coder's name (half a phone's row, a quarter of a
  // narrow window's): a spinner says it there.
  const tight = (row: { coders: ReturnType<typeof coders> }, coder: ReturnType<typeof coders>[number]) =>
    ((width() - gap() * (row.coders.length - 1)) * coderNeeds(coder)) / row.coders.reduce((sum, c) => sum + coderNeeds(c), 0) < 240;
  // Why a coder has nothing new to show: grey text, a size smaller on a phone. Not an alarm.
  const reasonClass = () => `text-muted-foreground ${phone() ? "text-xs text-(--text-xs)" : "text-sm text-(--text-sm)"}`;
  return (
    <View style={{ rowGap: gap() }} onLayout={(event) => width.set(event.bounds.size.width)}>
      <Each of={rows()} key={(row) => row.key}>
        {(row, rowIndex) => (
          // In a row the panels share the width in proportion to their least widths, equally tall.
          <View class="flex-row items-stretch" style={{ columnGap: gap() }} testID={`stats-coder-row-${rowIndex()}`}>
            <Each of={row().coders} key={(coder) => coder.backend}>
              {(coder, index) => (
                <View
                  class={`${CARD_CORNERS} border border-line-soft bg-card`}
                  style={{ padding: pad(), rowGap: pad() === 12 ? 12 : 16, flexGrow: coderNeeds(coder()), flexShrink: 1, flexBasis: 0, minWidth: 0 }}
                  testID={`stats-coder-${coder().backend}`}
                >
                  {/* Its maker's mark (on the plate every brand mark has: docs/console/logo-marks.md), its
                      name, and its plan; while it is read, that it is. */}
                  <View class="min-h-[22px] flex-row items-center gap-2">
                    <LogoMark src={LOGOS[coder().backend]} shape="square" size={20} />
                    <Text role="header" class="line-clamp-1 min-w-14 flex-1 text-(--text-15) font-medium text-foreground">
                      {coder().title}
                    </Text>
                    <If
                      when={isReading(coder().backend) && tight(row(), coder())}
                      else={
                        <Text class="line-clamp-1 max-w-[50%] min-w-0 shrink font-mono text-xs text-(--text-xs) text-muted-foreground">
                          {isReading(coder().backend) ? t("stats_coders_reading") : planName(coder().quota?.plan, coder().title)}
                        </Text>
                      }
                    >
                      <View class="shrink-0" accessibilityLabel={t("stats_coders_reading")} testID={`stats-coder-${coder().backend}-reading`}>
                        <Spinner size={24} />
                      </View>
                    </If>
                  </View>
                  <If
                    when={(coder().quota?.windows.length ?? 0) > 0}
                    else={
                      // Nothing saved yet: a scanning line while it is read; after, its reason
                      // (below) when it has one, and that nothing was reported when it has none.
                      <If
                        when={isReading(coder().backend)}
                        else={
                          <If when={!coder().note && !coder().error}>
                            <Text class="text-sm text-(--text-sm) text-muted-foreground" testID={`stats-coder-${coder().backend}-empty`}>
                              {t("stats_coders_empty")}
                            </Text>
                          </If>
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
                            delay={(rowIndex() + index()) * 180 + tankIndex() * 120}
                            testID={`stats-coder-${coder().backend}-${w().kind}`}
                          />
                        )}
                      </Each>
                    </View>
                  </If>
                  <If when={coder().shared}>
                    <Text class={reasonClass()} testID={`stats-coder-${coder().backend}-shared`}>
                      {t("stats_coders_shared_quota")}
                    </Text>
                  </If>
                  <If when={coder().shared && props.payload.grokPreview && coder().quota?.observed_at}>
                    <Text class={reasonClass()} testID="stats-coder-grok-last-checked">
                      {t("stats_coders_last_checked", { time: formatTime(coder().quota?.observed_at) })}
                    </Text>
                  </If>
                  <If when={coder().note && !isReading(coder().backend)}>
                    <Text class={reasonClass()} testID={`stats-coder-${coder().backend}-note`}>
                      {coder().note}
                    </Text>
                  </If>
                  <If when={coder().error}>
                    <Text class={reasonClass()} testID={`stats-coder-${coder().backend}-error`}>
                      {coder().error}
                    </Text>
                  </If>
                </View>
              )}
            </Each>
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

/**
 * A plan as the CLI names it, with a capital ("pro" → "Pro") and without repeating the coder's own
 * title in front ("Muse Code Everyday Usage" → "Everyday Usage").
 */
export function planName(plan: string | undefined, coderTitle?: string): string {
  const trimmed = (plan ?? "").trim();
  if (!trimmed) return "";
  const title = (coderTitle ?? "").trim();
  let rest = trimmed;
  if (title && trimmed.toLowerCase().startsWith(`${title.toLowerCase()} `)) {
    const stripped = trimmed.slice(title.length).trimStart();
    if (stripped) rest = stripped;
  }
  return rest.charAt(0).toUpperCase() + rest.slice(1);
}

/**
 * One window: its name (and its model group) over its tank, and under it the share left, in amber
 * or red near the limit, and when it starts again. A window whose reset has passed started again:
 * what it said is no longer what is used, so its tank is empty and its share a dash.
 */
function WindowTank(props: { window: QuotaWindow; look: Look; delay: number; testID: string }) {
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

// Models: what the models cost. Every model the pricing catalog prices (GET /models/library), as a
// map (input price across, output price up, both per 1M tokens, on logarithmic scales) and as a list by
// what one request costs on each. The request is the reader's: its input and output tokens and the
// share of the input read from cache, from a few workloads or the three faders. A model whose
// price grows with a request's input is billed, and drawn, at the tier this request falls in.
//
// It opens from Usage (its bar's Models button) and goes back there. docs/console/models.md
// describes it; the arithmetic is lib/core/models-library.js.
import { batch, computed, effect, signal, Text, token, untracked, View, windowSize } from "nsh";
import { Slider } from "nsh/base";
import { endpointState, runtimeApiFetch } from "../../lib/core/context.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import {
  buildLibrary,
  DEFAULT_REQUEST,
  formatCost,
  formatRate,
  formatTimes,
  formatTokens,
  groupCounts,
  INPUT_SCALE,
  logPosition,
  mapScales,
  normalizeModels,
  OTHER_GROUP,
  OUTPUT_SCALE,
  PROVIDER_GROUPS,
  providerName,
  REQUEST_PRESETS,
  sliderToTokens,
  tokensToSlider,
} from "../../lib/core/models-library.js";
import { useScrollMemory } from "../../lib/scrollMemory";
import { isMobile } from "../../lib/shell";
import { onSystemBack, openParentPage } from "../../lib/systemBack";
import { motionMs } from "../../components/motion/tokens";
import { EdgeScroll } from "../../components/motion/ScrollEdges";
import { hint, ObserveSection, t, wholeNumber } from "../../components/observe/parts";
import { Fader } from "../../components/shared/Fader";
import { RollingNumber } from "../../components/shared/RollingNumber";
import { BackButton, EmptyState, Page, PageTitle, ProgressBar, SelectField, Tabs, TextField, Tip, TipButton } from "../../components/ui";
import { CONTROL_CORNERS } from "../../components/corners";
import { pageGap } from "../../components/frame/metrics";

type TokenName = Parameters<typeof token>[0];
type Sort = "cost" | "input" | "output" | "context";
/** A set of prices, in USD per 1M tokens (0 where the catalog gives none). */
interface Rates {
  input: number;
  output: number;
  cached: number;
  write: number;
}
/** A priced model (lib/core/models-library.js `normalizeModels`). */
export interface Model extends Rates {
  id: string;
  name: string;
  provider: string;
  group: string;
  /** Its tiers when the price depends on a request's input tokens: `max` input tokens each (0: and above). */
  tiers: (Rates & { max: number })[];
  context: number;
  latest: boolean;
}
/** A model with what the request costs on it, and the rates it was billed at (`priceRequest`). */
interface Priced extends Model {
  rates: Rates & { long: boolean };
  long: boolean;
  parts: { input: number; cached: number; output: number };
  cost: number;
}
interface Library {
  all: Priced[];
  scope: Priced[];
  rows: Priced[];
  ranks: Map<string, number>;
  cheapest: number;
  dearest: number;
}

/** Each provider group's colour on the map and in the list: the theme's own, by token. */
const GROUP_COLORS: Record<string, TokenName> = {
  openai: "foreground",
  anthropic: "chart-2",
  zai: "chart-4",
  gemini: "chart-1",
  moonshot: "chart-3",
  minimax: "danger",
  xai: "status-pending",
  [OTHER_GROUP]: "placeholder",
};
const groupColor = (group: string) => String(token(GROUP_COLORS[group] ?? "placeholder"));

/** The page's mono caps label (the Usage page's). */
const LABEL = "font-mono text-(--text-11) uppercase leading-normal tracking-[0.6px] text-muted-foreground";
const MONO = "font-mono tabular-nums";
/** The map's glide, and the bars': an instrument settling. */
const GLIDE = { transitionDuration: motionMs(450), transitionTimingFunction: "cubic-bezier(0.2, 0.7, 0.2, 1)" } as const;
/** The workload's and the generations' dropdowns in a wide window: one width, so what is beside them lines up. */
const CONTROL_COLUMN = "w-55 shrink-0";
/** The three faders in one row (200 each, 20 apart): with less beside the workload they go under it. */
const FADERS_WIDTH = 640;
/** A dot's press target, and its drawn sizes. */
const DOT_BOX = 20;
const DOT = 9;
const DOT_SELECTED = 14;
/** How many rows the list shows before it scrolls. */
const LIST_ROWS = 10;
const ROW_HEIGHT = 44;
/** A narrow window's rows hold two lines. */
const ROW_HEIGHT_NARROW = 52;

/** A fader over a logarithmic or plain scale: its label and readout above the bar. */
function RequestFader(props: { label: string; readout: string; position: number; step?: number; onChange: (position: number) => void; testID: string }) {
  return (
    <View class="min-w-0 flex-1 gap-1.5" style={{ flexBasis: 200 }}>
      <View class="flex-row items-baseline justify-between gap-2">
        <Text class="text-xs text-(--text-xs) text-muted-foreground">{props.label}</Text>
        <Text class={`${MONO} text-(--text-13) font-medium text-foreground`} testID={`${props.testID}-value`}>{props.readout}</Text>
      </View>
      <Fader fraction={props.position / 100}>
        <Slider
          value={props.position}
          min={0}
          max={100}
          step={props.step ?? 1}
          accessibilityLabel={props.label}
          testID={props.testID}
          onChange={({ value }) => props.onChange(Array.isArray(value) ? value[0] : value)}
          trackClass="h-[38px] justify-center"
          indicatorClass="h-[38px] bg-transparent"
          rangeClass="bg-transparent"
          thumbClass={`h-[38px] w-6 ${CONTROL_CORNERS} bg-transparent focus-visible:bg-foreground/10`}
        />
      </Fader>
    </View>
  );
}

/** A cost split into its three parts, as one bar: fresh input, input from cache, output (the
 * theme's blue ramp, darkest first: whole tokens, not shares of one, which keep to the tint steps). */
function CostBar(props: { model: Priced; width: number; class?: string }) {
  const part = (value: number) => (props.model.cost > 0 ? value / props.model.cost : 0);
  return (
    <View accessibilityElementsHidden class={`h-2.5 flex-row overflow-hidden rounded-full bg-foreground/8 ${props.class ?? ""}`}>
      <View class="flex-row" style={{ width: `${Math.round(props.width * 1000) / 10}%`, transitionProperty: "width", ...GLIDE }}>
        <View class="bg-primary" style={{ flexGrow: part(props.model.parts.input), flexBasis: 0 }} />
        <View class="bg-blue-light" style={{ flexGrow: part(props.model.parts.cached), flexBasis: 0 }} />
        <View class="bg-blue-lighter" style={{ flexGrow: part(props.model.parts.output), flexBasis: 0 }} />
      </View>
    </View>
  );
}

export function ModelsPage() {
  const loading = signal(false);
  const err = signal("");
  const models = signal<Model[]>([]);

  const back = () => void openParentPage(endpointRoutePath(endpointState.selectedRef, "/stats"));
  onSystemBack(() => true, back);

  async function load() {
    batch(() => {
      loading.set(true);
      err.set("");
    });
    try {
      const data = await runtimeApiFetch("/models/library");
      models.set(normalizeModels(data) as Model[]);
    } catch (error) {
      err.set((error as Error)?.message || t("msg_load_failed"));
    } finally {
      loading.set(false);
    }
  }
  effect(() => {
    endpointState.selectedRef;
    untracked(() => void load());
  });

  const memory = useScrollMemory({ column: 2, area: "body", ready: () => !loading() });
  return (
    <Page
      leading={
        <View class="flex-1 flex-row items-center gap-2">
          <BackButton title={t("nav_stats")} onPress={back} testID="models-back" />
          <PageTitle text={t("models_title")} />
        </View>
      }
      error={err()}
      memory={memory}
      testID="models-page"
    >
      <If when={loading()}>
        <ProgressBar indeterminate label={t("runtime_loading")} />
      </If>
      <If when={models().length > 0} else={!loading() && !err() ? <EmptyState icon="PhCube" title={t("models_empty_title")} text={t("models_empty_text")} /> : undefined}>
        <ModelsBoard models={models()} />
      </If>
    </Page>
  );
}

/**
 * The page's content for `models`: the request to price, which models to show, the model looked
 * at beside the price map, and the list. It asks nothing of the console (a fixture mounts it with
 * models of its own: tests/fixtures/models-board-app.tsx).
 */
export function ModelsBoard(props: { models: Model[]; gap?: number }) {
  const models = () => props.models;
  // The request to price, the models to show, and the one looked at.
  const request = signal({ ...DEFAULT_REQUEST });
  const scope = signal<"latest" | "all">("latest");
  const group = signal("all");
  const query = signal("");
  const sort = signal<Sort>("cost");
  const picked = signal("");

  const filter = () => ({ scope: scope(), group: group(), query: query() });
  const library = computed(() => buildLibrary(models(), request(), filter(), sort()) as unknown as Library);
  const counts = computed(() => groupCounts(models(), scope()) as Record<string, number>);
  const total = () => library().scope.length;
  // The model looked at: the one pressed, else the scope's dearest (the top of the list).
  const selected = computed<Priced | undefined>(() => library().all.find((model) => model.id === picked()) ?? library().scope[0]);
  const inRows = (id: string) => library().rows.some((model) => model.id === id);
  const wide = () => windowSize().width > 900;
  // A dropdown's and the search's height: the faders' beside them, or a finger's on a phone.
  const controlSize = () => (isMobile() ? "md" : "sm");

  // The workload the request is, if it is one of them.
  const preset = () => REQUEST_PRESETS.find((item) => item.input === request().input && item.output === request().output && item.cache === request().cache)?.id ?? "";
  const setRequest = (patch: Partial<typeof DEFAULT_REQUEST>) => request.set({ ...untracked(request), ...patch });

  // A cost bar's length: where the cost lies between the scope's cheapest and dearest, on a
  // logarithmic scale (the cheapest are hundreds of times under the dearest, and would not show).
  const barWidth = (model: Priced) => Math.max(0.015, logPosition(model.cost, library().cheapest / 3, library().dearest));

  /* ---------- the map ---------- */

  const plot = signal({ w: 0, h: 0 });
  const scales = computed(() => mapScales(library().all));
  const dotX = (model: Priced) => logPosition(model.rates.input, scales().input.low, scales().input.high) * plot().w;
  // Up the plot: the dearest output at the top.
  const dotY = (model: Priced) => (1 - logPosition(model.rates.output, scales().output.low, scales().output.high)) * plot().h;
  const shown = (model: Priced) => model.id === selected()?.id || inRows(model.id);
  const dotTip = (model: Priced) =>
    `${model.name} · ${t("models_input")} ${formatRate(model.rates.input)} · ${t("models_output")} ${formatRate(model.rates.output)}${model.long ? ` · ${t("models_long_rates")}` : ""}`;

  const map = () => (
    <View class="min-w-0 flex-1 gap-2">
      <View class="flex-row items-center gap-3 pl-11">
        <Text class={`${LABEL} min-w-0 flex-1`}>{t("models_map_title")}</Text>
      </View>
      <View class="flex-row gap-1.5">
        {/* The output axis: its prices at their heights. */}
        <View class="relative w-10" style={{ height: wide() ? 340 : 260 }} accessibilityElementsHidden>
          <Each of={scales().output.ticks} key={(tick) => String(tick)}>
            {(tick) => (
              <Text
                class={`${MONO} absolute right-0 text-(--text-11) text-muted-foreground`}
                style={{ top: (1 - logPosition(tick(), scales().output.low, scales().output.high)) * plot().h - 7 }}
              >
                {`$${tick()}`}
              </Text>
            )}
          </Each>
        </View>
        <View
          class="relative min-w-0 flex-1 border-b border-l border-line"
          style={{ height: wide() ? 340 : 260 }}
          onLayout={({ bounds }) => {
            const next = { w: Math.round(bounds.size.width), h: Math.round(bounds.size.height) };
            if (next.w !== plot().w || next.h !== plot().h) plot.set(next);
          }}
          testID="models-map"
        >
          <If when={plot().w > 0}>
            {/* The grid: a faint line at each price named on the axes. */}
            <Each of={scales().output.ticks} key={(tick) => `y${tick}`}>
              {(tick) => (
                <View
                  accessibilityElementsHidden
                  class="absolute left-0 right-0 h-px bg-line-faint"
                  style={{ top: (1 - logPosition(tick(), scales().output.low, scales().output.high)) * plot().h }}
                />
              )}
            </Each>
            <Each of={scales().input.ticks} key={(tick) => `x${tick}`}>
              {(tick) => (
                <View
                  accessibilityElementsHidden
                  class="absolute bottom-0 top-0 w-px bg-line-faint"
                  style={{ left: logPosition(tick(), scales().input.low, scales().input.high) * plot().w }}
                />
              )}
            </Each>
            {/* The model looked at: lines from its dot to both axes, its two prices where they meet them. */}
            <If when={selected()}>
              <View
                accessibilityElementsHidden
                class="absolute left-0 border-t border-dashed border-primary"
                style={{ top: 0, width: dotX(selected()!), transform: [{ translateY: dotY(selected()!) }], transitionProperty: "transform, width", ...GLIDE }}
              />
              <View
                accessibilityElementsHidden
                class="absolute bottom-0 border-l border-dashed border-primary"
                style={{ left: 0, height: plot().h - dotY(selected()!), transform: [{ translateX: dotX(selected()!) }], transitionProperty: "transform, height", ...GLIDE }}
              />
            </If>
            {/* Where a model stood before this request went past its first tier: a hollow ring. */}
            <Each of={library().all.filter((model) => model.long && shown(model))} key={(model) => `ghost:${model.id}`}>
              {(model) => (
                <View
                  accessibilityElementsHidden
                  class="absolute left-0 top-0 rounded-full border border-dashed"
                  style={{
                    width: DOT + 3,
                    height: DOT + 3,
                    borderColor: groupColor(model().group),
                    transform: [
                      { translateX: logPosition(model().input, scales().input.low, scales().input.high) * plot().w - (DOT + 3) / 2 },
                      { translateY: (1 - logPosition(model().output, scales().output.low, scales().output.high)) * plot().h - (DOT + 3) / 2 },
                    ],
                  }}
                  testID={`models-ghost-${model().id}`}
                />
              )}
            </Each>
            <Each of={library().all} key={(model) => model.id}>
              {(model) => {
                const on = () => model().id === selected()?.id;
                return (
                  <View
                    class="absolute left-0 top-0"
                    style={{
                      width: DOT_BOX,
                      height: DOT_BOX,
                      opacity: shown(model()) ? 1 : 0.12,
                      zIndex: on() ? 3 : shown(model()) ? 1 : 0,
                      transform: [{ translateX: dotX(model()) - DOT_BOX / 2 }, { translateY: dotY(model()) - DOT_BOX / 2 }],
                      transitionProperty: "transform, opacity",
                      ...GLIDE,
                    }}
                  >
                    <TipButton
                      selected={on()}
                      onPress={() => picked.set(model().id)}
                      accessibilityLabel={dotTip(model())}
                      tooltip={<Tip text={dotTip(model())} />}
                      testID={`models-dot-${model().id}`}
                      class="size-5 items-center justify-center rounded-full"
                    >
                      <View
                        class={`rounded-full ${on() ? "border-2 border-card" : ""}`}
                        style={{
                          width: on() ? DOT_SELECTED : DOT,
                          height: on() ? DOT_SELECTED : DOT,
                          backgroundColor: groupColor(model().group),
                          boxShadow: on() ? `0 0 0 2px ${String(token("primary"))}` : undefined,
                        }}
                      />
                    </TipButton>
                  </View>
                );
              }}
            </Each>
            <If when={selected()}>
              {/* Its two prices on the axes, and its name beside the dot. */}
              <View
                accessibilityElementsHidden
                class="absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5"
                style={{ transform: [{ translateX: -44 }, { translateY: dotY(selected()!) - 10 }], transitionProperty: "transform", ...GLIDE, zIndex: 4 }}
              >
                <Text class={`${MONO} text-(--text-11) font-medium text-primary-foreground`} testID="models-cross-output">{formatRate(selected()!.rates.output)}</Text>
              </View>
              <View
                accessibilityElementsHidden
                class="absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5"
                style={{ transform: [{ translateX: dotX(selected()!) - 20 }, { translateY: plot().h + 4 }], transitionProperty: "transform", ...GLIDE, zIndex: 4 }}
              >
                <Text class={`${MONO} text-(--text-11) font-medium text-primary-foreground`} testID="models-cross-input">{formatRate(selected()!.rates.input)}</Text>
              </View>
              <View
                accessibilityElementsHidden
                class="absolute left-0 top-0 rounded bg-card/90 px-1"
                style={{
                  // Beside the dot; to its left where it would run out of the plot.
                  transform: [{ translateX: dotX(selected()!) > plot().w * 0.7 ? dotX(selected()!) - 150 : dotX(selected()!) + 12 }, { translateY: dotY(selected()!) - 24 }],
                  transitionProperty: "transform",
                  ...GLIDE,
                  zIndex: 4,
                  pointerEvents: "none",
                }}
              >
                <Text class={`${MONO} text-xs text-(--text-xs) font-medium text-foreground`} style={{ numberOfLines: 1 }}>{selected()!.name}</Text>
              </View>
            </If>
          </If>
        </View>
      </View>
      {/* The input axis: its prices under their places. */}
      <View class="relative ml-[46px] h-5" accessibilityElementsHidden>
        <Each of={scales().input.ticks} key={(tick) => String(tick)}>
          {(tick) => (
            <Text
              class={`${MONO} absolute top-0 text-(--text-11) text-muted-foreground`}
              style={{ left: logPosition(tick(), scales().input.low, scales().input.high) * plot().w - 10 }}
            >
              {`$${tick()}`}
            </Text>
          )}
        </Each>
      </View>
    </View>
  );

  /* ---------- the model looked at ---------- */

  const readout = () => (
    <View class="gap-4" style={wide() ? { width: 320 } : undefined} testID="models-selected">
      <View class="gap-1">
        <View class="flex-row items-center gap-1.5">
          <View accessibilityElementsHidden class="size-2 rounded-full" style={{ backgroundColor: groupColor(selected()!.group) }} />
          <Text class="text-xs text-(--text-xs) text-subtle">{providerName(selected()!.provider)}</Text>
        </View>
        <Text class={`${MONO} text-xl text-(--text-xl) font-medium tracking-[-0.4px] text-foreground`} role="header" testID="models-selected-name">{selected()!.name}</Text>
      </View>
      <View class="gap-1.5">
        <View class="self-start" tooltip={hint(t("models_request_cost"))}>
          <RollingNumber
            value={formatCost(selected()!.cost)}
            class="font-semibold tracking-[-0.055em] text-foreground"
            style={{ fontSize: wide() ? 64 : 52, lineHeight: wide() ? 58 : 48 }}
            testID="models-selected-cost"
          />
        </View>
        <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground" testID="models-selected-note">
          {selected()!.long
            ? t("models_note_long", { tokens: formatTokens(selected()!.tiers[0]?.max), rate: formatRate(selected()!.rates.input), base: formatRate(selected()!.input) })
            : selected()!.tiers.length > 0
              ? t("models_note_tiered", { tokens: formatTokens(selected()!.tiers[0]?.max), rate: formatRate(selected()!.tiers[1]?.input), base: formatRate(selected()!.input) })
              : t("models_note_flat")}
        </Text>
      </View>
      <CostBar model={selected()!} width={1} />
      <View class="gap-2">
        <Each
          of={[
            { key: "input", label: t("models_input"), rate: selected()!.rates.input, cost: selected()!.parts.input },
            { key: "cached", label: t("models_cached"), rate: selected()!.rates.cached || selected()!.rates.input, cost: selected()!.parts.cached },
            { key: "output", label: t("models_output"), rate: selected()!.rates.output, cost: selected()!.parts.output },
          ]}
          key={(item) => item.key}
        >
          {(item) => (
            <View class="flex-row items-baseline gap-3">
              <Text class="min-w-0 flex-1 text-sm text-(--text-sm) text-subtle">{item().label}</Text>
              <Text class={`${MONO} text-xs text-(--text-xs) text-muted-foreground`}>{t("models_per_million", { rate: formatRate(item().rate) })}</Text>
              <Text class={`${MONO} w-18 text-right text-sm text-(--text-sm) text-foreground`} testID={`models-selected-${item().key}`}>{formatCost(item().cost)}</Text>
            </View>
          )}
        </Each>
      </View>
      <View class="flex-row gap-4 border-t border-line-soft pt-3.5">
        <View class="flex-1 gap-1">
          <Text class={LABEL}>{t("models_context")}</Text>
          <Text class="text-base text-(--text-base) font-semibold text-foreground">{formatTokens(selected()!.context)}</Text>
        </View>
        <View class="flex-1 gap-1">
          <Text class={LABEL}>{t("models_rank")}</Text>
          <Text class="text-base text-(--text-base) font-semibold text-foreground" testID="models-selected-rank">
            {library().ranks.has(selected()!.id) ? t("models_rank_of", { rank: library().ranks.get(selected()!.id), total: total() }) : t("models_rank_older")}
          </Text>
        </View>
      </View>
    </View>
  );

  /* ---------- the list ---------- */

  const sortItems = () => [
    { id: "input", label: t("models_input") },
    { id: "output", label: t("models_output") },
    ...(wide() ? [{ id: "context", label: t("models_context") }] : []),
    { id: "cost", label: t("models_request_cost") },
  ];

  const row = (model: () => Priced, pinned = false) => {
    const on = () => model().id === selected()?.id;
    return (
      <TipButton
        selected={on()}
        onPress={() => picked.set(model().id)}
        accessibilityLabel={`${model().name}, ${formatCost(model().cost)}`}
        testID={`${pinned ? "models-pinned" : "models-row"}-${model().id}`}
        class="flex-row items-center gap-3 rounded-(--radius) px-3 hover:bg-hover-soft selected:bg-selection"
        style={{ minHeight: wide() ? ROW_HEIGHT : ROW_HEIGHT_NARROW }}
      >
        <Text class={`${MONO} w-6 text-(--text-11) text-muted-foreground`}>
          {library().ranks.has(model().id) ? String(library().ranks.get(model().id)).padStart(2, "0") : "··"}
        </Text>
        <View class="min-w-0 flex-row items-center gap-2" style={{ flexGrow: 1.3, flexBasis: 0 }}>
          <View accessibilityElementsHidden class="size-2 shrink-0 rounded-full" style={{ backgroundColor: groupColor(model().group) }} />
          {/* A narrow window has no room for the price columns: the two prices go under the name. */}
          <View class="min-w-0 shrink gap-0.5">
            <Text class={`${MONO} text-sm text-(--text-sm) text-foreground`} style={{ numberOfLines: 1 }}>{model().name}</Text>
            <If when={!wide()}>
              <Text class={`${MONO} text-(--text-11) text-muted-foreground`} style={{ numberOfLines: 1 }}>
                {`${formatRate(model().rates.input)} · ${formatRate(model().rates.output)}`}
              </Text>
            </If>
          </View>
        </View>
        <If when={wide()}>
          <View class="min-w-0" style={{ flexGrow: 2, flexBasis: 0 }}>
            <CostBar model={model()} width={barWidth(model())} />
          </View>
          <Text class={`${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`}>{formatTimes(model().cost, library().cheapest)}</Text>
        </If>
        <If when={wide()}>
          <Text class={`${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`}>{formatRate(model().rates.input)}</Text>
          <Text class={`${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`}>{formatRate(model().rates.output)}</Text>
          <Text class={`${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`}>{formatTokens(model().context)}</Text>
        </If>
        <Text class={`${MONO} w-20 text-right text-sm text-(--text-sm) font-medium text-foreground`}>{formatCost(model().cost)}</Text>
      </TipButton>
    );
  };

  // The model looked at stays in sight over the list: when it is further down than the list shows
  // before it scrolls, and when the filter leaves it out. Among the first rows it is in sight already.
  const pinnedShown = () => {
    const at = selected() ? library().rows.findIndex((model) => model.id === selected()!.id) : 0;
    return !!selected() && (at < 0 || at >= LIST_ROWS);
  };

  return (
    <View style={{ rowGap: props.gap ?? pageGap() }}>
      {/* The request to price: a workload beside the three faders, over them in a narrow window. A request
          the faders made that is no workload's is a custom one. */}
      <View class="flex-row flex-wrap items-end gap-x-6 gap-y-3" testID="models-request">
        {/* Its label on the line of the faders' labels beside it. */}
        <View class={`gap-2 ${wide() ? CONTROL_COLUMN : "w-full"}`}>
          <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("models_request")}</Text>
          <SelectField
            accessibilityLabel={t("models_request")}
            placeholder={t("models_preset_custom")}
            items={REQUEST_PRESETS.map((item) => ({ value: item.id, label: t(`models_preset_${item.id}`) }))}
            value={preset() || null}
            onChange={(id) => {
              const next = REQUEST_PRESETS.find((item) => item.id === id);
              if (next) request.set({ input: next.input, output: next.output, cache: next.cache });
            }}
            size={controlSize()}
            testID="models-presets"
          />
        </View>
        <View class="min-w-0 flex-1 flex-row flex-wrap gap-x-5 gap-y-3" style={{ flexBasis: FADERS_WIDTH }}>
          <RequestFader
            label={t("models_input_tokens")}
            readout={wholeNumber(request().input)}
            position={tokensToSlider(request().input, INPUT_SCALE)}
            onChange={(position) => setRequest({ input: sliderToTokens(position, INPUT_SCALE) })}
            testID="models-input-tokens"
          />
          <RequestFader
            label={t("models_output_tokens")}
            readout={wholeNumber(request().output)}
            position={tokensToSlider(request().output, OUTPUT_SCALE)}
            onChange={(position) => setRequest({ output: sliderToTokens(position, OUTPUT_SCALE) })}
            testID="models-output-tokens"
          />
          <RequestFader
            label={t("models_cache_share")}
            readout={`${request().cache}%`}
            position={request().cache}
            step={5}
            onChange={(position) => setRequest({ cache: Math.round(position) })}
            testID="models-cache-share"
          />
        </View>
      </View>

      {/* Which models: the latest generation or every one beside a search, and under them, on a row of
          its own at every width, the providers (the map's legend). */}
      <View class="gap-3" testID="models-filter">
        <View class="flex-row flex-wrap items-center gap-x-6 gap-y-3">
          <SelectField
            placeholder={t("models_scope")}
            items={[
              { value: "latest", label: `${t("models_scope_latest")} · ${models().filter((model) => model.latest).length}` },
              { value: "all", label: `${t("models_scope_all")} · ${models().length}` },
            ]}
            value={scope()}
            onChange={(id) => scope.set(id as "latest" | "all")}
            size={controlSize()}
            class={wide() ? CONTROL_COLUMN : "min-w-0 grow shrink basis-[200px]"}
            testID="models-scope"
          />
          <TextField
            size={controlSize()}
            class="min-w-0 grow shrink basis-[200px]"
            value={query()}
            onChange={(value) => query.set(value)}
            leadingIcon="PhMagnifyingGlass"
            placeholder={t("models_search")}
            accessibilityLabel={t("models_search")}
            clearable
            clearLabel={t("action_clear")}
            testID="models-search"
          />
        </View>
        <View class="w-full flex-row flex-wrap gap-1.5" role="tablist" accessibilityLabel={t("models_provider")} testID="models-provider">
          <Each of={["all", ...PROVIDER_GROUPS, OTHER_GROUP].filter((id) => id === "all" || counts()[id] > 0)} key={(id) => id}>
            {(id) => (
              <TipButton
                role="tab"
                selected={group() === id()}
                onPress={() => group.set(id())}
                accessibilityLabel={id() === "all" ? t("models_provider_all") : id() === OTHER_GROUP ? t("models_provider_other") : providerName(id())}
                testID={`models-group-${id()}`}
                class="h-8 flex-row items-center gap-1.5 rounded-full border border-line-soft px-3 transition-colors duration-180 hover:bg-hover selected:border-line selected:bg-selection"
              >
                <If when={id() !== "all"}>
                  <View accessibilityElementsHidden class="size-2 rounded-full" style={{ backgroundColor: groupColor(id()) }} />
                </If>
                <Text class="text-xs text-(--text-xs) text-foreground">
                  {id() === "all" ? t("models_provider_all") : id() === OTHER_GROUP ? t("models_provider_other") : providerName(id())}
                </Text>
                <Text class={`${MONO} text-xs text-(--text-xs) text-muted-foreground`}>{String(counts()[id()] ?? 0)}</Text>
              </TipButton>
            )}
          </Each>
        </View>
      </View>

      <If when={selected()}>
        <ObserveSection variant="boxed" padding={wide() ? 22 : 16} testID="models-hero">
          <View class={wide() ? "flex-row" : ""} style={wide() ? { columnGap: 26 } : { rowGap: 22 }}>
            {readout()}
            {map()}
          </View>
        </ObserveSection>

        <ObserveSection variant="boxed" flush testID="models-list">
          <View class="flex-row items-center gap-3 border-b border-line-soft px-5 py-1">
            <Text class={`${LABEL} min-w-0 flex-1`} testID="models-shown">
              {library().rows.length === total() ? t("models_count", { count: total() }) : t("models_count_of", { count: library().rows.length, total: total() })}
            </Text>
            <Tabs
              narrow
              accessibilityLabel={t("models_sort")}
              items={sortItems()}
              value={sort()}
              onChange={(id) => sort.set(id as Sort)}
              testID="models-sort"
            />
          </View>
          <If when={pinnedShown()}>
            <View class="border-b border-line-soft px-2 py-1">{row(() => selected()!, true)}</View>
          </If>
          <If when={library().rows.length > 0} else={<View class="px-5 py-8"><Text class="text-center text-sm text-(--text-sm) text-muted-foreground" testID="models-none">{t("models_none")}</Text></View>}>
            <EdgeScroll class="px-2" style={{ maxHeight: LIST_ROWS * (wide() ? ROW_HEIGHT : ROW_HEIGHT_NARROW) + 8 }} contentClass="py-1" testID="models-rows">
              <Each of={library().rows} key={(model) => model.id}>
                {(model) => row(model)}
              </Each>
            </EdgeScroll>
          </If>
          <View class="flex-row flex-wrap items-center gap-x-4 gap-y-1 border-t border-line-soft px-5 py-2.5" accessibilityElementsHidden>
            <Each
              of={[
                { key: "input", label: t("models_input"), fill: "bg-primary" },
                { key: "cached", label: t("models_cached"), fill: "bg-blue-light" },
                { key: "output", label: t("models_output"), fill: "bg-blue-lighter" },
              ]}
              key={(item) => item.key}
            >
              {(item) => (
                <View class="flex-row items-center gap-1.5">
                  <View class={`h-1.5 w-3.5 rounded-full ${item().fill}`} />
                  <Text class="text-xs text-(--text-xs) text-muted-foreground">{item().label}</Text>
                </View>
              )}
            </Each>
          </View>
        </ObserveSection>
      </If>
    </View>
  );
}

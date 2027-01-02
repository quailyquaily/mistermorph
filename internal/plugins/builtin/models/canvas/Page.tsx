import type { JSX } from "nsh";
import { batch, computed, host, locale, mount, reduceMotion, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button as Pressable, Input as BaseInput, Menu, MenuItem, Slider, Tooltip } from "nsh/base";
import { Empty, theme, token } from "morph/ui";

type Sort = "cost" | "input" | "output" | "context";

interface RawTier {
  max_input_tokens?: number;
  input?: number;
  output?: number;
  cached_input?: number;
  cache_write?: number;
}

interface RawModel extends RawTier {
  provider?: string;
  model?: string;
  tiers?: RawTier[];
  context_window_tokens?: number;
  max_output_tokens?: number;
  latest?: boolean;
}

interface CanvasPayload {
  models?: RawModel[];
  latest_checked_at?: string;
  refreshed_at?: string;
}

interface Rates {
  input: number;
  output: number;
  cached: number;
  write: number;
}

export interface Model extends Rates {
  id: string;
  name: string;
  provider: string;
  group: string;
  tiers: (Rates & { max: number })[];
  context: number;
  latest: boolean;
}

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

/* ---------- i18n (exact Console Models strings) ---------- */

const lang = (() => {
  const l = locale().toLowerCase();
  if (l.startsWith("zh")) return "zh";
  if (l.startsWith("ja")) return "ja";
  return "en";
})();

const STRINGS: Record<"en" | "zh" | "ja", Record<string, string>> = {
  en: {
    title: "Models",
    refresh: "Refresh",
    refreshing: "Refreshing…",
    request: "Request",
    preset_chat: "A chat turn",
    preset_agent: "An agent run",
    preset_document: "A long document",
    preset_custom: "Custom",
    input_tokens: "Input tokens",
    output_tokens: "Output tokens",
    cache_share: "Read from cache",
    scope: "Generations",
    scope_latest: "Latest",
    scope_all: "Every generation",
    search: "Find a model",
    clear: "Clear",
    provider: "Provider",
    provider_all: "All",
    provider_other: "Others",
    map_title: "Price per 1M tokens, as this request is billed",
    input: "Input",
    output: "Output",
    cached: "From cache",
    long_rates: "long-context rates",
    request_cost: "This request",
    note_long: "Billed at the long-context rates: over {tokens} input tokens, input costs {rate} in place of {base}.",
    note_tiered: "At the standard rates. Over {tokens} input tokens, input costs {rate} in place of {base}.",
    note_flat: "One rate at every request size.",
    per_million: "{rate} / 1M",
    context: "Context",
    rank: "By cost",
    rank_of: "#{rank} of {total}",
    rank_older: "Older generation",
    sort: "Sort by",
    count: "{count} models",
    count_of: "{count} of {total}",
    none: "No model matches. Clear the search or choose All.",
    empty_loading: "Loading…",
    empty_title: "No prices",
    empty_text: "The pricing catalog lists no chat model.",
  },
  zh: {
    title: "模型",
    refresh: "刷新",
    refreshing: "刷新中…",
    request: "请求",
    preset_chat: "一轮对话",
    preset_agent: "一次 Agent 运行",
    preset_document: "一份长文档",
    preset_custom: "自定义",
    input_tokens: "输入 token",
    output_tokens: "输出 token",
    cache_share: "缓存读取",
    scope: "代际",
    scope_latest: "最新",
    scope_all: "所有代际",
    search: "查找模型",
    clear: "清除",
    provider: "服务商",
    provider_all: "全部",
    provider_other: "其他",
    map_title: "每 100 万 token 的价格，按本次请求的计费档",
    input: "输入",
    output: "输出",
    cached: "缓存读取",
    long_rates: "长上下文价格",
    request_cost: "本次请求",
    note_long: "按长上下文价格计费：输入超过 {tokens} token 时，输入价格为 {rate}，而非 {base}。",
    note_tiered: "按标准价格计费。输入超过 {tokens} token 时，输入价格为 {rate}，而非 {base}。",
    note_flat: "任何请求大小都是同一价格。",
    per_million: "{rate} / 100 万",
    context: "上下文",
    rank: "按费用",
    rank_of: "第 {rank} / {total}",
    rank_older: "较旧代际",
    sort: "排序",
    count: "{count} 个模型",
    count_of: "{total} 个中的 {count} 个",
    none: "没有匹配的模型。请清除搜索或选择“全部”。",
    empty_loading: "加载中…",
    empty_title: "没有价格",
    empty_text: "价格目录中没有聊天模型。",
  },
  ja: {
    title: "モデル",
    refresh: "更新",
    refreshing: "更新中…",
    request: "リクエスト",
    preset_chat: "チャット 1 往復",
    preset_agent: "Agent の実行 1 回",
    preset_document: "長い文書 1 件",
    preset_custom: "カスタム",
    input_tokens: "入力トークン",
    output_tokens: "出力トークン",
    cache_share: "キャッシュ読み取り",
    scope: "世代",
    scope_latest: "最新",
    scope_all: "すべての世代",
    search: "モデルを探す",
    clear: "クリア",
    provider: "プロバイダー",
    provider_all: "すべて",
    provider_other: "その他",
    map_title: "100 万トークンあたりの価格（このリクエストの課金区分）",
    input: "入力",
    output: "出力",
    cached: "キャッシュから",
    long_rates: "長文コンテキスト料金",
    request_cost: "このリクエスト",
    note_long: "長文コンテキスト料金で計算：{tokens} 入力トークンを超えると、入力は {base} ではなく {rate} です。",
    note_tiered: "標準料金です。{tokens} 入力トークンを超えると、入力は {base} ではなく {rate} です。",
    note_flat: "どのリクエストサイズでも同一料金です。",
    per_million: "{rate} / 100 万",
    context: "コンテキスト",
    rank: "コスト順",
    rank_of: "{total} 件中 #{rank}",
    rank_older: "旧世代",
    sort: "並び替え",
    count: "{count} モデル",
    count_of: "{total} 件中 {count} 件",
    none: "一致するモデルがありません。検索をクリアするか「すべて」を選択してください。",
    empty_loading: "読み込み中…",
    empty_title: "価格データなし",
    empty_text: "価格カタログにチャットモデルがありません。",
  },
};

function t(key: string, vars?: Record<string, string | number>): string {
  let out = STRINGS[lang][key] ?? STRINGS.en[key] ?? key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.split(`{${k}}`).join(String(v));
    }
  }
  return out;
}

/* ---------- Frame & design tokens ---------- */

const MOBILE_BREAKPOINT = 980;
const CHROME_BAR_HEIGHT = 57;
const clamp = (min: number, value: number, max: number) => Math.min(max, Math.max(min, value));
const gutterX = () => {
  const width = windowSize().width;
  if (width <= 620) return 12;
  if (width <= MOBILE_BREAKPOINT) return 14;
  return Math.round(clamp(16, width * 0.02, 28) * 10) / 10;
};
const gutterY = () => {
  const width = windowSize().width;
  if (width <= 620) return 10;
  if (width <= MOBILE_BREAKPOINT) return 12;
  return Math.round(clamp(12, width * 0.014, 20) * 10) / 10;
};
const pageGap = () => Math.round(clamp(14, windowSize().width * 0.016, 24) * 10) / 10;
const pageTop = () => Math.round(clamp(14, windowSize().width * 0.014, 20) * 10) / 10;

const PROVIDER_GROUPS = ["openai", "anthropic", "zai", "gemini", "moonshot", "minimax", "xai"];
const OTHER_GROUP = "other";

const PROVIDER_NAMES: Record<string, string> = {
  openai: "OpenAI",
  anthropic: "Anthropic",
  zai: "Z.ai",
  gemini: "Gemini",
  moonshot: "Moonshot",
  minimax: "MiniMax",
  xai: "xAI",
  deepseek: "DeepSeek",
  mistral: "Mistral",
  cohere: "Cohere",
  sakana: "Sakana",
  groq: "Groq",
  meta: "Meta",
  qwen: "Qwen",
};

const GROUP_COLORS: Record<string, string> = {
  openai: "foreground",
  anthropic: "chart-2",
  zai: "chart-4",
  gemini: "chart-1",
  moonshot: "chart-3",
  minimax: "danger",
  xai: "status-pending",
  [OTHER_GROUP]: "placeholder",
};

const groupColor = (group: string) => String(token(GROUP_COLORS[group] ?? "placeholder") ?? "#888888");

const REQUEST_PRESETS = [
  { id: "chat", input: 12000, output: 1000, cache: 50 },
  { id: "agent", input: 400000, output: 20000, cache: 85 },
  { id: "document", input: 800000, output: 4000, cache: 0 },
];

const DEFAULT_REQUEST = { input: 400000, output: 20000, cache: 85 };
const INPUT_SCALE = { min: 1000, decades: 3 };
const OUTPUT_SCALE = { min: 100, decades: 3 };

const LABEL = "font-mono text-(--text-11) uppercase leading-normal tracking-[0.6px] text-muted-foreground";
const MONO = "font-mono tabular-nums";
const glideStyle = () => ({
  transitionDuration: reduceMotion() ? 0 : 450,
  transitionTimingFunction: "cubic-bezier(0.2, 0.7, 0.2, 1)",
});
const CONTROL_COLUMN = "w-55 shrink-0";
const FADERS_WIDTH = 640;
const FADER_MIN_FILL = 22;
const DOT_BOX = 20;
const DOT = 9;
const DOT_SELECTED = 14;
const ROW_HEIGHT = 44;
const ROW_HEIGHT_NARROW = 52;

/* ---------- Arithmetic ---------- */

const posNum = (value: unknown): number => {
  const n = Number(value);
  return Number.isFinite(n) && n > 0 ? n : 0;
};

const parseRates = (raw: RawTier | undefined): Rates => ({
  input: posNum(raw?.input),
  output: posNum(raw?.output),
  cached: posNum(raw?.cached_input),
  write: posNum(raw?.cache_write),
});

export function normalizeModels(payload: CanvasPayload | null | undefined): Model[] {
  const list = Array.isArray(payload?.models) ? payload!.models! : [];
  const models: Model[] = [];
  for (const raw of list) {
    const name = String(raw?.model || "").trim();
    const provider = String(raw?.provider || "").trim().toLowerCase();
    const base = parseRates(raw);
    if (!name || !base.input || !base.output) continue;
    const tiers = (Array.isArray(raw?.tiers) ? raw.tiers : [])
      .map((tier) => ({ ...parseRates(tier), max: posNum(tier?.max_input_tokens) }))
      .filter((tier) => tier.input > 0 && tier.output > 0);
    models.push({
      id: `${provider}/${name}`,
      name,
      provider,
      group: PROVIDER_GROUPS.includes(provider) ? provider : OTHER_GROUP,
      ...base,
      tiers: tiers.length > 1 ? tiers : [],
      context: posNum(raw?.context_window_tokens),
      latest: raw?.latest === true,
    });
  }
  return models;
}

export function providerName(provider: string): string {
  return PROVIDER_NAMES[provider] || provider || "";
}

export function ratesFor(model: Model, inputTokens: number): Rates & { long: boolean } {
  const tiers = model.tiers || [];
  for (let i = 0; i < tiers.length; i++) {
    if (!tiers[i].max || inputTokens <= tiers[i].max) return { ...tiers[i], long: i > 0 };
  }
  if (tiers.length > 0) return { ...tiers[tiers.length - 1], long: true };
  return { input: model.input, output: model.output, cached: model.cached, write: model.write, long: false };
}

export function priceRequest(model: Model, req: { input: number; output: number; cache: number }): Priced {
  const now = ratesFor(model, req.input);
  const share = Math.min(100, Math.max(0, posNum(req.cache))) / 100;
  const cachedRate = now.cached || now.input;
  const parts = {
    input: (req.input * (1 - share) * now.input) / 1e6,
    cached: (req.input * share * cachedRate) / 1e6,
    output: (req.output * now.output) / 1e6,
  };
  return { ...model, rates: now, long: now.long, parts, cost: parts.input + parts.cached + parts.output };
}

export function matchesFilter(model: Priced, filter: { scope: string; group: string; query: string }): boolean {
  if (filter.scope !== "all" && !model.latest) return false;
  if (filter.group && filter.group !== "all" && model.group !== filter.group) return false;
  const q = String(filter.query || "").trim().toLowerCase();
  if (!q) return true;
  return (
    model.name.toLowerCase().includes(q) ||
    model.provider.includes(q) ||
    providerName(model.provider).toLowerCase().includes(q)
  );
}

const SORT_KEYS: Record<Sort, (m: Priced) => number> = {
  cost: (m) => m.cost,
  input: (m) => m.rates.input,
  output: (m) => m.rates.output,
  context: (m) => m.context,
};

export function buildLibrary(
  models: Model[],
  req: { input: number; output: number; cache: number },
  filter: { scope: string; group: string; query: string },
  sort: Sort = "cost",
): Library {
  const all = models.map((model) => priceRequest(model, req));
  const inScope = all.filter((model) => filter.scope === "all" || model.latest);
  const scope = [...inScope].sort((a, b) => b.cost - a.cost);
  const ranks = new Map(scope.map((model, index) => [model.id, index + 1]));
  const key = SORT_KEYS[sort] || SORT_KEYS.cost;
  const rows = all.filter((model) => matchesFilter(model, filter)).sort((a, b) => key(b) - key(a) || b.cost - a.cost);
  return {
    all,
    scope,
    rows,
    ranks,
    cheapest: scope.length ? scope[scope.length - 1].cost : 0,
    dearest: scope.length ? scope[0].cost : 0,
  };
}

export function groupCounts(models: Model[], scope: string): Record<string, number> {
  const counts: Record<string, number> = { all: 0, [OTHER_GROUP]: 0 };
  for (const g of PROVIDER_GROUPS) counts[g] = 0;
  for (const model of models) {
    if (scope !== "all" && !model.latest) continue;
    counts.all += 1;
    counts[model.group] = (counts[model.group] || 0) + 1;
  }
  return counts;
}

export function logPosition(value: number, low: number, high: number): number {
  if (!(value > 0) || !(low > 0) || !(high > low)) return 0;
  return Math.min(1, Math.max(0, (Math.log10(value) - Math.log10(low)) / (Math.log10(high) - Math.log10(low))));
}

export function mapScales(models: Priced[]) {
  const axis = (pick: (m: Priced) => number) => {
    const values = models.map(pick).filter((value) => value > 0);
    if (values.length === 0) return { low: 0.1, high: 100, ticks: [1, 10] };
    const low = Math.min(...values) / 1.6;
    const high = Math.max(...values) * 1.6;
    const ticks = [0.1, 1, 5, 20, 100].filter((tick) => tick > low * 1.15 && tick < high / 1.15);
    return { low, high, ticks };
  };
  return { input: axis((m) => m.rates.input), output: axis((m) => m.rates.output) };
}

export function tokensToSlider(tokens: number, scale: { min: number; decades: number }): number {
  return Math.round(logPosition(tokens, scale.min, scale.min * 10 ** scale.decades) * 100);
}

export function sliderToTokens(position: number, scale: { min: number; decades: number }): number {
  const raw = scale.min * 10 ** ((Math.min(100, Math.max(0, Number(position) || 0)) / 100) * scale.decades);
  const unit = 10 ** Math.max(0, Math.floor(Math.log10(raw)) - 1);
  return Math.round(raw / unit) * unit;
}

export function formatCost(value: number): string {
  const n = Number(value) || 0;
  if (n >= 100) return `$${n.toFixed(0)}`;
  if (n >= 1) return `$${n.toFixed(2)}`;
  if (n >= 0.01) return `$${n.toFixed(3)}`;
  if (n > 0) return `$${n.toFixed(4)}`;
  return "$0";
}

export function formatRate(value: number): string {
  const n = Number(value) || 0;
  if (!n) return "—";
  if (n >= 1) return `$${n.toFixed(2)}`;
  return `$${String(Number(n.toPrecision(3)))}`;
}

export function formatTokens(value: number | undefined): string {
  const n = Number(value) || 0;
  if (!n) return "—";
  if (n >= 1e6) return `${Number((n / 1e6).toFixed(2))}M`;
  if (n >= 1000) return `${Math.round(n / 1000)}k`;
  return String(n);
}

export function formatWhole(value: number): string {
  const n = Math.trunc(Number(value) || 0);
  if (!Number.isFinite(n)) return "0";
  return new Intl.NumberFormat(locale() || "en-US").format(n);
}

export function formatTimes(cost: number, cheapest: number): string {
  if (!(cheapest > 0) || !(cost > 0)) return "";
  const times = cost / cheapest;
  if (times < 1.05) return "";
  return `×${times >= 10 ? Math.round(times) : times.toFixed(1)}`;
}

/* ---------- Console-aligned controls ---------- */

function Tip(props: { text: string }) {
  return (
    <Tooltip
      delay={420}
      placement="top"
      class="max-w-75 rounded-(--radius-control) border border-line-soft bg-card px-2 pb-1.25 pt-1 shadow-xs transition duration-180"
      startingClass="opacity-0 translate-y-0.75"
      endingClass="opacity-0"
    >
      <Text class="text-xs text-(--text-xs) leading-(--leading-17-4) text-foreground">{props.text}</Text>
    </Tooltip>
  );
}

/** Console's `Fader` (`components/shared/Fader.tsx`) + `RequestFader`. */
function RequestFader(props: {
  label: string;
  readout: string;
  position: number;
  step?: number;
  onChange: (position: number) => void;
  testID: string;
}) {
  const percent = () => Math.min(100, Math.max(0, props.position));
  return (
    <View class="min-w-0 flex-1 gap-1.5" style={{ flexBasis: 200 }}>
      <View class="flex-row items-baseline justify-between gap-2">
        <Text class="text-xs text-(--text-xs) text-muted-foreground">{props.label}</Text>
        <Text class={`${MONO} text-(--text-13) font-medium text-foreground`} testID={`${props.testID}-value`}>
          {props.readout}
        </Text>
      </View>
      <View class="relative w-full overflow-hidden rounded-(--radius-control) border border-input bg-muted transition-colors duration-120 hover:border-ink/32">
        <View
          class="absolute inset-0"
          style={{ pointerEvents: "none" }}
          accessibilityElementsHidden
          importantForAccessibility="no-hide-descendants"
        >
          <View
            class="absolute inset-y-0 left-0 rounded-(--radius-control) bg-foreground/12"
            style={{ width: `${percent()}%`, minWidth: FADER_MIN_FILL }}
          >
            <View class="absolute inset-y-0 right-2 justify-center">
              <View class="h-4 w-1.5 rounded-full bg-foreground/40" />
            </View>
          </View>
        </View>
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
          thumbClass="h-[38px] w-6 rounded-(--radius-control) bg-transparent focus-visible:bg-foreground/10"
        />
      </View>
    </View>
  );
}

/** Console's `SelectField` (`components/ui.tsx`), backed by `nsh/base` `Menu` + `MenuItem`. */
function SelectField(props: {
  items: { value: string; label: string }[];
  value: string | null;
  placeholder?: string;
  accessibilityLabel?: string;
  size?: "md" | "sm";
  class?: string;
  onChange: (value: string) => void;
  testID: string;
}) {
  const open = signal(false);
  const triggerWidth = signal(0);
  const current = () => props.items.find((item) => item.value === props.value);
  const height = () => (props.size === "md" ? "h-11" : "h-9.5");
  return (
    <View class={props.class ?? ""}>
      <Menu
        placement="bottom"
        align="end"
        offset={8}
        onOpenChange={({ open: next }) => open.set(next)}
        popupClass="max-h-80 min-w-55 rounded-(--radius-card) border border-line-faint bg-dialog py-2 shadow-md transition duration-120"
        popupStyle={{ minWidth: Math.max(220, triggerWidth()) }}
        popupStartingClass="opacity-0 -translate-y-1"
        popupEndingClass="opacity-0"
        trigger={
          <View
            testID={props.testID}
            accessibilityLabel={props.accessibilityLabel || props.placeholder}
            accessibilityValue={{ text: current()?.label ?? "" }}
            onLayout={(event) => triggerWidth.set(event.bounds.size.width)}
            class={`${height()} group flex-row items-center justify-between gap-2 rounded-(--radius-control) border bg-field pl-[12.8px] pr-2 transition-colors duration-180 ${
              open() ? "border-ring" : "border-input"
            }`}
          >
            <Text
              class={`flex-1 line-clamp-1 text-sm text-(--text-sm) ${
                current() ? "text-foreground" : "text-placeholder"
              }`}
            >
              {current()?.label ?? props.placeholder ?? ""}
            </Text>
            <Text
              accessibilityElementsHidden
              class={`text-(--text-xs) text-muted-foreground opacity-55 transition duration-180 group-hover:opacity-100 ${
                open() ? "rotate-180" : ""
              }`}
            >
              ▾
            </Text>
          </View>
        }
      >
        <Scroll class="shrink">
          <Each of={props.items} key={(item) => item.value}>
            {(item) => (
              <MenuItem
                checked={item().value === props.value}
                indicator={<View />}
                indicatorClass="hidden"
                onSelect={() => props.onChange(item().value)}
                testID={`${props.testID}-item-${item().value}`}
                class="mx-2 rounded-(--radius-control) px-2 py-2.5 hover:bg-hover focus:bg-hover"
              >
                <Text class="text-sm text-(--text-sm) leading-(--leading-20) text-foreground">{item().label}</Text>
              </MenuItem>
            )}
          </Each>
        </Scroll>
      </Menu>
    </View>
  );
}

/** Console's `TextField` (`components/ui.tsx`), matching `SelectField` height (`h-9.5` / `h-11`). */
function SearchField(props: {
  value: string;
  placeholder: string;
  clearLabel: string;
  size?: "md" | "sm";
  class?: string;
  onChange: (value: string) => void;
  testID: string;
}) {
  const focused = signal(false);
  const height = () => (props.size === "md" ? "h-11" : "h-9.5");
  return (
    <View
      class={`${height()} flex-row items-center gap-2 rounded-(--radius-control) border bg-field pl-3 pr-2 transition-colors duration-180 ${
        focused() ? "border-ring" : "border-input"
      } ${props.class ?? ""}`}
    >
      <Text accessibilityElementsHidden class="text-(--text-sm) text-muted-foreground">
        ⌕
      </Text>
      <BaseInput
        class="min-w-0 flex-1 self-stretch text-sm text-(--text-sm) text-foreground placeholder:text-placeholder caret-blue"
        value={props.value}
        placeholder={props.placeholder}
        accessibilityLabel={props.placeholder}
        testID={props.testID}
        onFocus={() => focused.set(true)}
        onBlur={() => focused.set(false)}
        onChange={({ value }) => props.onChange(value)}
      />
      <If when={props.value.length > 0}>
        <Pressable
          accessibilityLabel={props.clearLabel}
          testID={`${props.testID}-clear`}
          onPress={() => props.onChange("")}
          class="size-6 items-center justify-center rounded-full hover:bg-hover"
        >
          <Text class="text-(--text-xs) text-muted-foreground">✕</Text>
        </Pressable>
      </If>
    </View>
  );
}

/** Console's `Tabs narrow` strip for the list header (`components/ui.tsx`). */
function SortTabs(props: {
  items: { id: Sort; label: string }[];
  value: Sort;
  accessibilityLabel: string;
  onChange: (id: Sort) => void;
  testID: string;
}) {
  return (
    <View
      role="tablist"
      accessibilityLabel={props.accessibilityLabel}
      testID={props.testID}
      class="flex-row items-center"
    >
      <Each of={props.items} key={(item) => item.id}>
        {(item) => {
          const active = () => props.value === item().id;
          return (
            <Pressable
              role="tab"
              selected={active()}
              accessibilityLabel={item().label}
              testID={`${props.testID}-${item().id}`}
              onPress={() => props.onChange(item().id)}
              class="group relative h-9 shrink-0 flex-row items-center justify-center rounded-(--radius-control) px-2.5 focus-visible:bg-hover"
            >
              <Text
                class={`text-xs text-(--text-xs) font-medium transition-colors duration-120 ${
                  active() ? "text-ink" : "text-muted-foreground group-hover:text-foreground"
                }`}
                style={{ numberOfLines: 1 }}
              >
                {item().label}
              </Text>
              <If when={active()}>
                <View class="absolute bottom-0 left-2 right-2 h-0.5 rounded-full bg-foreground/65" />
              </If>
            </Pressable>
          );
        }}
      </Each>
    </View>
  );
}

/** Console's `ObserveSection variant="boxed"` (`components/observe/parts.tsx`). */
function BoxedSection(props: {
  padding?: number;
  flush?: boolean;
  testID?: string;
  children?: JSX.Element;
}) {
  const pad = () => (props.flush ? 0 : (props.padding ?? 16));
  return (
    <View
      class="rounded-(--radius-card) border border-line-soft bg-paper/70"
      style={{ padding: pad() }}
      testID={props.testID}
    >
      {props.children}
    </View>
  );
}

function CostBar(props: { model: Priced; width: number; class?: string }) {
  const part = (value: number) => (props.model.cost > 0 ? value / props.model.cost : 0);
  return (
    <View
      accessibilityElementsHidden
      class={`h-2.5 flex-row overflow-hidden rounded-full bg-foreground/8 ${props.class ?? ""}`}
    >
      <View
        class="flex-row transition-all"
        style={{ width: `${Math.round(props.width * 1000) / 10}%`, ...glideStyle() }}
      >
        <View class="bg-primary" style={{ flexGrow: part(props.model.parts.input), flexBasis: 0 }} />
        <View class="bg-blue-light" style={{ flexGrow: part(props.model.parts.cached), flexBasis: 0 }} />
        <View class="bg-blue-lighter" style={{ flexGrow: part(props.model.parts.output), flexBasis: 0 }} />
      </View>
    </View>
  );
}

/* ---------- Page ---------- */

function ModelsCanvas() {
  const payload = signal<CanvasPayload>({});
  const refreshing = signal(false);
  const error = signal("");
  const autoLoaded = signal(false);

  const request = signal({ ...DEFAULT_REQUEST });
  const scope = signal<"latest" | "all">("latest");
  const group = signal("all");
  const query = signal("");
  const sort = signal<Sort>("cost");
  const picked = signal("");
  const plot = signal({ w: 0, h: 0 });

  const post = (message: Record<string, unknown>) => host.post("canvas.message", JSON.stringify(message));

  function triggerRefresh() {
    if (refreshing()) return;
    batch(() => {
      refreshing.set(true);
      error.set("");
    });
    post({ action: "refresh", args: {} });
  }

  host.on("canvas.message", (raw) => {
    if (typeof raw !== "string") return;
    let msg: any;
    try {
      msg = JSON.parse(raw);
    } catch {
      return;
    }
    if (msg.type === "init" || msg.type === "state") {
      const next = (msg.state && typeof msg.state === "object" ? msg.state : {}) as CanvasPayload;
      payload.set(next);
      if (msg.type === "init" && msg.ui_state && typeof msg.ui_state === "object") {
        if (msg.ui_state.scope === "all" || msg.ui_state.scope === "latest") {
          scope.set(msg.ui_state.scope);
        }
      }
      if (!untracked(autoLoaded) && (!Array.isArray(next.models) || next.models.length === 0)) {
        autoLoaded.set(true);
        triggerRefresh();
      }
    } else if (msg.type === "action") {
      refreshing.set(false);
      if (!msg.ok && msg.error) {
        error.set(String(msg.error));
      }
    }
  });
  post({ type: "ready" });

  const models = computed(() => normalizeModels(payload()));
  const wide = () => windowSize().width > 900;
  const mobile = () => windowSize().width <= MOBILE_BREAKPOINT;
  const controlSize = () => (mobile() ? "md" : "sm") as "md" | "sm";

  const filter = () => ({ scope: scope(), group: group(), query: query() });
  const library = computed(() => buildLibrary(models(), request(), filter(), sort()));
  const counts = computed(() => groupCounts(models(), scope()));
  const total = () => library().scope.length;
  const selected = computed<Priced | undefined>(
    () => library().all.find((model) => model.id === picked()) ?? library().scope[0],
  );
  const inRows = (id: string) => library().rows.some((model) => model.id === id);

  const preset = () =>
    REQUEST_PRESETS.find(
      (item) => item.input === request().input && item.output === request().output && item.cache === request().cache,
    )?.id ?? "";

  const setRequest = (patch: Partial<typeof DEFAULT_REQUEST>) =>
    request.set({ ...untracked(request), ...patch });

  const barWidth = (model: Priced) =>
    Math.max(0.015, logPosition(model.cost, library().cheapest / 3, library().dearest));

  /* ---------- the map ---------- */

  const scales = computed(() => mapScales(library().all));
  const dotX = (model: Priced) => logPosition(model.rates.input, scales().input.low, scales().input.high) * plot().w;
  const dotY = (model: Priced) =>
    (1 - logPosition(model.rates.output, scales().output.low, scales().output.high)) * plot().h;
  const shown = (model: Priced) => model.id === selected()?.id || inRows(model.id);
  const dotTip = (model: Priced) =>
    `${model.name} · ${t("input")} ${formatRate(model.rates.input)} · ${t("output")} ${formatRate(model.rates.output)}${
      model.long ? ` · ${t("long_rates")}` : ""
    }`;

  const renderMap = () => (
    <View class="min-w-0 flex-1 gap-2">
      <View class="flex-row items-center gap-3 pl-11">
        <Text class={`${LABEL} min-w-0 flex-1`}>{t("map_title")}</Text>
      </View>
      <View class="flex-row gap-1.5">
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

            {/* Crosshairs from selected dot to both axes */}
            <If when={!!selected()}>
              <View
                accessibilityElementsHidden
                class="absolute left-0 border-t border-dashed border-primary transition-all"
                style={{
                  top: 0,
                  width: dotX(selected()!),
                  transform: [{ translateY: dotY(selected()!) }],
                  ...glideStyle(),
                }}
              />
              <View
                accessibilityElementsHidden
                class="absolute bottom-0 border-l border-dashed border-primary transition-all"
                style={{
                  left: 0,
                  height: plot().h - dotY(selected()!),
                  transform: [{ translateX: dotX(selected()!) }],
                  ...glideStyle(),
                }}
              />
            </If>

            {/* Where a model stood before crossing into long-context tier: hollow dashed ring */}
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
                      {
                        translateX:
                          logPosition(model().input, scales().input.low, scales().input.high) * plot().w -
                          (DOT + 3) / 2,
                      },
                      {
                        translateY:
                          (1 - logPosition(model().output, scales().output.low, scales().output.high)) * plot().h -
                          (DOT + 3) / 2,
                      },
                    ],
                  }}
                  testID={`models-ghost-${model().id}`}
                />
              )}
            </Each>

            {/* Model dots */}
            <Each of={library().all} key={(model) => model.id}>
              {(model) => {
                const on = () => model().id === selected()?.id;
                return (
                  <View
                    class="absolute left-0 top-0 transition"
                    style={{
                      width: DOT_BOX,
                      height: DOT_BOX,
                      opacity: shown(model()) ? 1 : 0.12,
                      zIndex: on() ? 3 : shown(model()) ? 1 : 0,
                      transform: [
                        { translateX: dotX(model()) - DOT_BOX / 2 },
                        { translateY: dotY(model()) - DOT_BOX / 2 },
                      ],
                      ...glideStyle(),
                    }}
                  >
                    <Pressable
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
                          boxShadow: on() ? `0 0 0 2px ${String(token("primary") ?? "#2563eb")}` : undefined,
                        }}
                      />
                    </Pressable>
                  </View>
                );
              }}
            </Each>

            {/* Axis callout pills & floating selected model label */}
            <If when={!!selected()}>
              <View
                accessibilityElementsHidden
                class="absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5 transition-transform"
                style={{
                  transform: [{ translateX: -44 }, { translateY: dotY(selected()!) - 10 }],
                  ...glideStyle(),
                  zIndex: 4,
                }}
              >
                <Text class={`${MONO} text-(--text-11) font-medium text-primary-foreground`} testID="models-cross-output">
                  {formatRate(selected()!.rates.output)}
                </Text>
              </View>
              <View
                accessibilityElementsHidden
                class="absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5 transition-transform"
                style={{
                  transform: [{ translateX: dotX(selected()!) - 20 }, { translateY: plot().h + 4 }],
                  ...glideStyle(),
                  zIndex: 4,
                }}
              >
                <Text class={`${MONO} text-(--text-11) font-medium text-primary-foreground`} testID="models-cross-input">
                  {formatRate(selected()!.rates.input)}
                </Text>
              </View>
              <View
                accessibilityElementsHidden
                class="absolute left-0 top-0 rounded bg-card/90 px-1 transition-transform"
                style={{
                  transform: [
                    { translateX: dotX(selected()!) > plot().w * 0.7 ? dotX(selected()!) - 150 : dotX(selected()!) + 12 },
                    { translateY: dotY(selected()!) - 24 },
                  ],
                  ...glideStyle(),
                  zIndex: 4,
                  pointerEvents: "none",
                }}
              >
                <Text class={`${MONO} text-xs text-(--text-xs) font-medium text-foreground`} style={{ numberOfLines: 1 }}>
                  {selected()!.name}
                </Text>
              </View>
            </If>
          </If>
        </View>
      </View>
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

  const renderReadout = () => (
    <View class="gap-4" style={wide() ? { width: 320 } : undefined} testID="models-selected">
      <View class="gap-1">
        <View class="flex-row items-center gap-1.5">
          <View
            accessibilityElementsHidden
            class="size-2 rounded-full"
            style={{ backgroundColor: groupColor(selected()!.group) }}
          />
          <Text class="text-xs text-(--text-xs) text-subtle">{providerName(selected()!.provider)}</Text>
        </View>
        <Text
          class={`${MONO} text-xl text-(--text-xl) font-medium tracking-[-0.4px] text-foreground`}
          role="header"
          style={{ numberOfLines: 1 }}
          testID="models-selected-name"
        >
          {selected()!.name}
        </Text>
      </View>
      <View class="gap-1.5">
        <View class="self-start" tooltip={<Tip text={t("request_cost")} />}>
          <Text
            class={`${MONO} font-semibold tracking-[-0.055em] text-foreground`}
            style={{ fontSize: wide() ? 64 : 52, lineHeight: wide() ? 58 : 48 }}
            testID="models-selected-cost"
          >
            {formatCost(selected()!.cost)}
          </Text>
        </View>
        <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground" testID="models-selected-note">
          {selected()!.long
            ? t("note_long", {
                tokens: formatTokens(selected()!.tiers[0]?.max),
                rate: formatRate(selected()!.rates.input),
                base: formatRate(selected()!.input),
              })
            : selected()!.tiers.length > 0
              ? t("note_tiered", {
                  tokens: formatTokens(selected()!.tiers[0]?.max),
                  rate: formatRate(selected()!.tiers[1]?.input),
                  base: formatRate(selected()!.input),
                })
              : t("note_flat")}
        </Text>
      </View>
      <CostBar model={selected()!} width={1} />
      <View class="gap-2">
        <Each
          of={[
            { key: "input", label: t("input"), rate: selected()!.rates.input, cost: selected()!.parts.input },
            {
              key: "cached",
              label: t("cached"),
              rate: selected()!.rates.cached || selected()!.rates.input,
              cost: selected()!.parts.cached,
            },
            { key: "output", label: t("output"), rate: selected()!.rates.output, cost: selected()!.parts.output },
          ]}
          key={(item) => item.key}
        >
          {(item) => (
            <View class="flex-row items-baseline gap-3">
              <Text class="min-w-0 flex-1 text-sm text-(--text-sm) text-subtle">{item().label}</Text>
              <Text class={`${MONO} text-xs text-(--text-xs) text-muted-foreground`}>
                {t("per_million", { rate: formatRate(item().rate) })}
              </Text>
              <Text
                class={`${MONO} w-18 text-right text-sm text-(--text-sm) text-foreground`}
                testID={`models-selected-${item().key}`}
              >
                {formatCost(item().cost)}
              </Text>
            </View>
          )}
        </Each>
      </View>
      <View class="flex-row gap-4 border-t border-line-soft pt-3.5">
        <View class="flex-1 gap-1">
          <Text class={LABEL}>{t("context")}</Text>
          <Text class="text-base text-(--text-base) font-semibold text-foreground">
            {formatTokens(selected()!.context)}
          </Text>
        </View>
        <View class="flex-1 gap-1">
          <Text class={LABEL}>{t("rank")}</Text>
          <Text class="text-base text-(--text-base) font-semibold text-foreground" testID="models-selected-rank">
            {library().ranks.has(selected()!.id)
              ? t("rank_of", { rank: library().ranks.get(selected()!.id)!, total: total() })
              : t("rank_older")}
          </Text>
        </View>
      </View>
    </View>
  );

  /* ---------- the list ---------- */

  const sortItems = (): { id: Sort; label: string }[] => [
    { id: "input", label: t("input") },
    { id: "output", label: t("output") },
    ...(wide() ? [{ id: "context" as Sort, label: t("context") }] : []),
    { id: "cost", label: t("request_cost") },
  ];

  const renderRow = (model: () => Priced, pinned = false) => {
    const on = () => model().id === selected()?.id;
    return (
      <Pressable
        selected={on()}
        onPress={() => picked.set(model().id)}
        accessibilityLabel={`${model().name}, ${formatCost(model().cost)}`}
        testID={`${pinned ? "models-pinned" : "models-row"}-${model().id}`}
        class="flex-row items-center gap-3 rounded-(--radius-control) px-3 hover:bg-hover-soft selected:bg-selection"
        style={{ minHeight: wide() ? ROW_HEIGHT : ROW_HEIGHT_NARROW }}
      >
        <Text class={`${MONO} w-6 text-(--text-11) text-muted-foreground`}>
          {library().ranks.has(model().id) ? String(library().ranks.get(model().id)).padStart(2, "0") : "··"}
        </Text>
        <View class="min-w-0 flex-row items-center gap-2" style={{ flexGrow: 1.3, flexBasis: 0 }}>
          <View
            accessibilityElementsHidden
            class="size-2 shrink-0 rounded-full"
            style={{ backgroundColor: groupColor(model().group) }}
          />
          <View class="min-w-0 shrink gap-0.5">
            <Text class={`${MONO} text-sm text-(--text-sm) text-foreground`} style={{ numberOfLines: 1 }}>
              {model().name}
            </Text>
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
          <Text class={`${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`}>
            {formatTimes(model().cost, library().cheapest)}
          </Text>
          <Text class={`${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`}>
            {formatRate(model().rates.input)}
          </Text>
          <Text class={`${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`}>
            {formatRate(model().rates.output)}
          </Text>
          <Text class={`${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`}>
            {formatTokens(model().context)}
          </Text>
        </If>
        <Text class={`${MONO} w-20 text-right text-sm text-(--text-sm) font-medium text-foreground`}>
          {formatCost(model().cost)}
        </Text>
      </Pressable>
    );
  };

  const pinnedShown = () => !!selected() && !inRows(selected()!.id);

  return (
    <View class="flex-1 bg-card" testID="models-page">
      {/* Console PageBar (57pt, hairline bottom, aligned with sidebar switcher) */}
      <View
        class="flex-row items-center justify-between gap-2 border-b border-line-soft py-2"
        style={{ height: CHROME_BAR_HEIGHT, paddingHorizontal: gutterX() }}
      >
        <Text
          role="header"
          class="min-w-0 flex-1 pb-[2.4px] pt-[0.4px] text-xl text-(--text-xl) font-normal leading-(--leading-22-8) tracking-[-0.6px] text-foreground"
        >
          {t("title")}
        </Text>
        <Pressable
          disabled={refreshing()}
          onPress={triggerRefresh}
          accessibilityLabel={refreshing() ? t("refreshing") : t("refresh")}
          testID="models-refresh"
          class="h-8 flex-row items-center justify-center rounded-(--radius-control) px-2.5 hover:bg-hover active:bg-press disabled:opacity-50"
        >
          <Text class="text-xs text-(--text-xs) font-medium text-subtle">
            {refreshing() ? t("refreshing") : t("refresh")}
          </Text>
        </Pressable>
      </View>

      <Scroll class="flex-1">
        <View
          style={{
            rowGap: pageGap(),
            paddingTop: pageTop(),
            paddingHorizontal: gutterX(),
            paddingBottom: gutterY() + (theme()?.bottomInset ?? 0),
          }}
        >
          <If when={!!error()}>
            <View class="rounded-(--radius-card) border border-danger/40 bg-close px-4 py-3">
              <Text class="text-xs text-(--text-xs) text-danger" testID="models-error">
                {error()}
              </Text>
            </View>
          </If>

          <If
            when={models().length > 0}
            else={
              <BoxedSection padding={32}>
                <Empty
                  title={refreshing() ? t("empty_loading") : `${t("empty_title")} — ${t("empty_text")}`}
                  testID="models-empty"
                />
              </BoxedSection>
            }
          >
            {/* Workload dropdown beside the three faders */}
            <View class="flex-row flex-wrap items-end gap-x-6 gap-y-3" testID="models-request">
              <View class={`gap-2 ${wide() ? CONTROL_COLUMN : "w-full"}`}>
                <Text class="text-xs text-(--text-xs) text-muted-foreground">{t("request")}</Text>
                <SelectField
                  accessibilityLabel={t("request")}
                  placeholder={t("preset_custom")}
                  items={REQUEST_PRESETS.map((item) => ({ value: item.id, label: t(`preset_${item.id}`) }))}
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
                  label={t("input_tokens")}
                  readout={formatWhole(request().input)}
                  position={tokensToSlider(request().input, INPUT_SCALE)}
                  onChange={(position) => setRequest({ input: sliderToTokens(position, INPUT_SCALE) })}
                  testID="models-input-tokens"
                />
                <RequestFader
                  label={t("output_tokens")}
                  readout={formatWhole(request().output)}
                  position={tokensToSlider(request().output, OUTPUT_SCALE)}
                  onChange={(position) => setRequest({ output: sliderToTokens(position, OUTPUT_SCALE) })}
                  testID="models-output-tokens"
                />
                <RequestFader
                  label={t("cache_share")}
                  readout={`${request().cache}%`}
                  position={request().cache}
                  step={5}
                  onChange={(position) => setRequest({ cache: Math.round(position) })}
                  testID="models-cache-share"
                />
              </View>
            </View>

            {/* Generations dropdown + Search + Provider legend pills */}
            <View class="gap-3" testID="models-filter">
              <View class="flex-row flex-wrap items-center gap-x-6 gap-y-3">
                <SelectField
                  placeholder={t("scope")}
                  accessibilityLabel={t("scope")}
                  items={[
                    {
                      value: "latest",
                      label: `${t("scope_latest")} · ${models().filter((model) => model.latest).length}`,
                    },
                    { value: "all", label: `${t("scope_all")} · ${models().length}` },
                  ]}
                  value={scope()}
                  onChange={(id) => {
                    const next = id === "all" ? "all" : "latest";
                    scope.set(next);
                    post({ type: "ui_state", value: { scope: next } });
                  }}
                  size={controlSize()}
                  class={wide() ? CONTROL_COLUMN : "min-w-0 grow shrink basis-[200px]"}
                  testID="models-scope"
                />
                <SearchField
                  size={controlSize()}
                  class="min-w-0 grow shrink basis-[200px]"
                  value={query()}
                  onChange={(value) => query.set(value)}
                  placeholder={t("search")}
                  clearLabel={t("clear")}
                  testID="models-search"
                />
              </View>

              <View
                class="w-full flex-row flex-wrap gap-1.5"
                role="tablist"
                accessibilityLabel={t("provider")}
                testID="models-provider"
              >
                <Each
                  of={["all", ...PROVIDER_GROUPS, OTHER_GROUP].filter((id) => id === "all" || counts()[id] > 0)}
                  key={(id) => id}
                >
                  {(id) => (
                    <Pressable
                      role="tab"
                      selected={group() === id()}
                      onPress={() => group.set(id())}
                      accessibilityLabel={
                        id() === "all"
                          ? t("provider_all")
                          : id() === OTHER_GROUP
                            ? t("provider_other")
                            : providerName(id())
                      }
                      testID={`models-group-${id()}`}
                      class="h-8 flex-row items-center gap-1.5 rounded-full border border-line-soft px-3 transition-colors duration-180 hover:bg-hover selected:border-line selected:bg-selection"
                    >
                      <If when={id() !== "all"}>
                        <View
                          accessibilityElementsHidden
                          class="size-2 rounded-full"
                          style={{ backgroundColor: groupColor(id()) }}
                        />
                      </If>
                      <Text class="text-xs text-(--text-xs) text-foreground">
                        {id() === "all"
                          ? t("provider_all")
                          : id() === OTHER_GROUP
                            ? t("provider_other")
                            : providerName(id())}
                      </Text>
                      <Text class={`${MONO} text-xs text-(--text-xs) text-muted-foreground`}>
                        {String(counts()[id()] ?? 0)}
                      </Text>
                    </Pressable>
                  )}
                </Each>
              </View>
            </View>

            {/* Hero & Ranked List */}
            <If when={!!selected()}>
              <BoxedSection padding={wide() ? 22 : 16} testID="models-hero">
                <View class={wide() ? "flex-row" : ""} style={wide() ? { columnGap: 26 } : { rowGap: 22 }}>
                  {renderReadout()}
                  {renderMap()}
                </View>
              </BoxedSection>

              <BoxedSection flush testID="models-list">
                <View class="flex-row items-center gap-3 border-b border-line-soft px-5 py-1">
                  <Text class={`${LABEL} min-w-0 flex-1`} testID="models-shown">
                    {library().rows.length === total()
                      ? t("count", { count: total() })
                      : t("count_of", { count: library().rows.length, total: total() })}
                  </Text>
                  <SortTabs
                    accessibilityLabel={t("sort")}
                    items={sortItems()}
                    value={sort()}
                    onChange={(id) => sort.set(id)}
                    testID="models-sort"
                  />
                </View>

                <If when={pinnedShown()}>
                  <View class="border-b border-line-soft px-2 py-1">{renderRow(() => selected()!, true)}</View>
                </If>

                <If
                  when={library().rows.length > 0}
                  else={
                    <View class="px-5 py-8">
                      <Text class="text-center text-sm text-(--text-sm) text-muted-foreground" testID="models-none">
                        {t("none")}
                      </Text>
                    </View>
                  }
                >
                  <View class="px-2 py-1" testID="models-rows">
                    <Each of={library().rows} key={(model) => model.id}>
                      {(model) => renderRow(model)}
                    </Each>
                  </View>
                </If>

                {/* 3-segment cost bar legend */}
                <View
                  class="flex-row flex-wrap items-center gap-x-4 gap-y-1 border-t border-line-soft px-5 py-2.5"
                  accessibilityElementsHidden
                >
                  <Each
                    of={[
                      { key: "input", label: t("input"), fill: "bg-primary" },
                      { key: "cached", label: t("cached"), fill: "bg-blue-light" },
                      { key: "output", label: t("output"), fill: "bg-blue-lighter" },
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
              </BoxedSection>
            </If>
          </If>
        </View>
      </Scroll>
    </View>
  );
}

mount(ModelsCanvas);

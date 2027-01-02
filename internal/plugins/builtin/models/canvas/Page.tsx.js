// precompiled:0.10.1:b353f635fbc9a3b2d3cbb2e2a2a82a0cd0cc646f25a7065313c2b353aa3cd886
import { element as _$element, text as _$text, append as _$append, insert as _$insert, prop as _$prop, bindProp as _$bindProp, component as _$component, cond as _$cond, each as _$each, template as _$template, clone as _$clone } from "nsh:rt";
const __nsh_ht0 = _$template([
	"text",
	{ class: "text-(--text-xs) text-primary-foreground" },
	"✓"
]);
const __nsh_ht1 = _$template([
	"view",
	{ class: "absolute inset-y-0 right-2 justify-center" },
	["view", { class: "h-4 w-1.5 rounded-full bg-foreground/40" }]
]);
const __nsh_ht2 = _$template([
	"text",
	{
		accessibilityElementsHidden: true,
		class: "text-(--text-sm) text-muted-foreground"
	},
	"⌕"
]);
const __nsh_ht3 = _$template([
	"text",
	{ class: "text-(--text-xs) text-muted-foreground" },
	"✕"
]);
const __nsh_ht4 = _$template(["view", { class: "absolute bottom-0 left-2 right-2 h-0.5 rounded-full bg-foreground/65" }]);
// Linked into the page by the compiler. No Console stores, credentials or
// additional host methods are available in this module.
import { host as __morphHost, signal as __morphSignal, setTheme as __morphSetTheme, setColorScheme as __morphSetScheme } from "nsh";
import { Button as __MorphPress } from "nsh/base";
const __morphUI = (() => {
	const appearance = __morphSignal(null);
	__morphHost.on("canvas.message", (raw) => {
		const message = JSON.parse(raw);
		if (message.type !== "init" && message.type !== "appearance") return;
		const next = message.appearance;
		if (!next) return;
		const bottomInset = typeof next.bottomInset === "number" && Number.isFinite(next.bottomInset) && next.bottomInset > 0 ? next.bottomInset : 0;
		const insetPx = `${bottomInset}px`;
		const vars = next.cssVars ?? {};
		const cssVars = {
			...vars,
			theme: {
				...vars.theme,
				"bottom-inset": insetPx,
				"morph-bottom-inset": insetPx
			}
		};
		__morphSetTheme({ cssVars });
		__morphSetScheme(next.scheme);
		appearance.set({
			...next,
			bottomInset,
			cssVars
		});
	});
	function token(name) {
		const current = appearance();
		return current?.cssVars?.[current.scheme]?.[name] ?? current?.cssVars?.theme?.[name];
	}
	const buttons = {
		primary: ["bg-primary hover:bg-primary-hover active:bg-primary-press", "text-primary-foreground"],
		outlined: ["bg-outline-bg border border-line hover:bg-outline-bg-hover", "text-foreground"],
		plain: ["hover:bg-hover active:bg-press", "text-subtle"],
		danger: ["bg-danger hover:bg-danger-hover active:bg-danger-press", "text-on-accent"]
	};
	function Button(props) {
		const look = () => buttons[props.variant] ?? buttons.primary;
		return _$component(__MorphPress, {
			get class() {
				return `min-h-11 px-4 py-2 rounded-(--radius-control) items-center justify-center disabled:opacity-50 ${look()[0]} ${props.class ?? ""}`;
			},
			get disabled() {
				return props.disabled;
			},
			get onPress() {
				return props.onPress;
			},
			get testID() {
				return props.testID;
			},
			get accessibilityLabel() {
				return props.label;
			},
			get children() {
				return (() => {
					const __nsh_hv0 = _$element("text");
					_$bindProp(__nsh_hv0, "class", () => `text-(--text-sm) font-medium ${look()[1]}`);
					_$insert(__nsh_hv0, () => props.label);
					return __nsh_hv0;
				})();
			}
		});
	}
	function Card(props) {
		return (() => {
			const __nsh_hv1 = _$element("view");
			_$bindProp(__nsh_hv1, "class", () => `rounded-(--radius-card) border border-line-faint bg-card ${props.class ?? ""}`);
			_$bindProp(__nsh_hv1, "testID", () => props.testID);
			_$insert(__nsh_hv1, () => props.children);
			return __nsh_hv1;
		})();
	}
	function Input(props) {
		return (() => {
			const __nsh_hv2 = _$element("view");
			_$bindProp(__nsh_hv2, "class", () => `flex-row items-center min-h-11 rounded-(--radius-control) border border-input bg-field ${props.class ?? ""}`);
			const __nsh_hv3 = _$element("input");
			_$prop(__nsh_hv3, "class", "min-w-0 flex-1 self-stretch px-3 py-2 text-(--text-sm) text-foreground placeholder:text-placeholder caret-blue");
			_$bindProp(__nsh_hv3, "value", () => props.value);
			_$bindProp(__nsh_hv3, "placeholder", () => props.placeholder);
			_$bindProp(__nsh_hv3, "readonly", () => props.readonly);
			_$bindProp(__nsh_hv3, "maxLength", () => props.maxLength);
			_$bindProp(__nsh_hv3, "accessibilityLabel", () => props.accessibilityLabel ?? props.placeholder);
			_$bindProp(__nsh_hv3, "testID", () => props.testID);
			_$bindProp(__nsh_hv3, "onChange", () => props.onChange);
			_$bindProp(__nsh_hv3, "onSubmit", () => props.onSubmit);
			_$bindProp(__nsh_hv3, "submitBehavior", () => props.submitBehavior);
			_$append(__nsh_hv2, __nsh_hv3);
			return __nsh_hv2;
		})();
	}
	function Tabs(props) {
		return (() => {
			const __nsh_hv4 = _$element("view");
			_$bindProp(__nsh_hv4, "class", () => `flex-row items-center rounded-(--radius-control) bg-muted p-1 ${props.class ?? ""}`);
			_$bindProp(__nsh_hv4, "testID", () => props.testID);
			_$insert(__nsh_hv4, _$each(() => props.items, (item) => _$component(__MorphPress, {
				get selected() {
					return props.value === item().id;
				},
				get accessibilityLabel() {
					return item().label;
				},
				class: "flex-1 min-h-9 items-center justify-center rounded-(--radius-control) selected:bg-card",
				onPress: () => props.onChange(item().id),
				get children() {
					return (() => {
						const __nsh_hv5 = _$element("text");
						_$bindProp(__nsh_hv5, "class", () => `text-(--text-sm) font-medium ${props.value === item().id ? "text-foreground" : "text-muted-foreground"}`);
						_$insert(__nsh_hv5, () => item().label);
						return __nsh_hv5;
					})();
				}
			}), (item) => item.id));
			return __nsh_hv4;
		})();
	}
	function Checkbox(props) {
		return _$component(__MorphPress, {
			get class() {
				return `flex-row items-center gap-3 min-h-11 hover:bg-hover ${props.class ?? ""}`;
			},
			get accessibilityLabel() {
				return props.label;
			},
			role: "checkbox",
			get accessibilityState() {
				return { checked: props.checked };
			},
			get disabled() {
				return props.disabled;
			},
			get testID() {
				return props.testID;
			},
			onPress: () => props.onChange(!props.checked),
			get children() {
				return [(() => {
					const __nsh_hv6 = _$element("view");
					_$bindProp(__nsh_hv6, "class", () => `size-5 rounded-full border items-center justify-center ${props.checked ? "bg-primary border-primary" : "border-line"}`);
					_$insert(__nsh_hv6, _$cond(() => props.checked, () => _$clone(__nsh_ht0)));
					return __nsh_hv6;
				})(), (() => {
					const __nsh_hv7 = _$element("text");
					_$bindProp(__nsh_hv7, "class", () => `flex-1 text-(--text-sm) ${props.checked ? "text-muted-foreground" : "text-foreground"}`);
					_$insert(__nsh_hv7, () => props.label);
					return __nsh_hv7;
				})()];
			}
		});
	}
	function Progress(props) {
		return (() => {
			const __nsh_hv8 = _$element("view");
			_$bindProp(__nsh_hv8, "class", () => `h-1 rounded-full overflow-hidden bg-muted ${props.class ?? ""}`);
			_$bindProp(__nsh_hv8, "testID", () => props.testID);
			const __nsh_hv9 = _$element("view");
			_$prop(__nsh_hv9, "class", "h-full rounded-full bg-primary");
			_$bindProp(__nsh_hv9, "style", () => ({ width: `${100 * Math.min(1, Math.max(0, props.value || 0))}%` }));
			_$append(__nsh_hv8, __nsh_hv9);
			return __nsh_hv8;
		})();
	}
	function Empty(props) {
		return (() => {
			const __nsh_hv10 = _$element("text");
			_$bindProp(__nsh_hv10, "class", () => `text-center p-6 text-(--text-sm) text-muted-foreground ${props.class ?? ""}`);
			_$bindProp(__nsh_hv10, "testID", () => props.testID);
			_$insert(__nsh_hv10, () => props.title);
			return __nsh_hv10;
		})();
	}
	async function playMedia(kind, source) {
		if (typeof source === "string" && source.startsWith("blob:")) {
			source = await (await fetch(source)).blob();
		}
		// A bridge message is limited to 64 KiB. Split embedded media on base64 boundaries.
		const limit = 8 * 1024 * 1024;
		let src = source;
		if (typeof source !== "string") {
			if (source.size > limit * .75) throw new Error("Embedded media exceeds 6 MiB");
			const bytes = new Uint8Array(await source.arrayBuffer());
			const parts = [];
			for (let i = 0; i < bytes.length; i += 12288) {
				parts.push(btoa(String.fromCharCode(...bytes.subarray(i, i + 12288))));
			}
			src = `data:${source.type};base64,${parts.join("")}`;
		}
		if (src.startsWith("data:") && src.length > 6e4) {
			if (src.length > limit + 128) throw new Error("Embedded media exceeds 6 MiB");
			for (let i = 0; i < src.length; i += 6e4) {
				__morphHost.post("canvas.message", JSON.stringify({
					type: "media_play",
					kind,
					src: src.slice(i, i + 6e4),
					offset: i,
					more: i + 6e4 < src.length
				}));
			}
			return;
		}
		const message = JSON.stringify({
			type: "media_play",
			kind,
			src
		});
		if (message.length > 65536) throw new Error("Media exceeds the Canvas message limit");
		__morphHost.post("canvas.message", message);
	}
	function stopMedia() {
		__morphHost.post("canvas.message", "{\"type\":\"media_stop\"}");
	}
	return {
		playMedia,
		stopMedia,
		Button,
		Card,
		Input,
		Tabs,
		Checkbox,
		Progress,
		Empty,
		theme: () => appearance(),
		token
	};
})();
const Empty = __morphUI.Empty;
const theme = __morphUI.theme;
const token = __morphUI.token;
import { batch, computed, host, locale, mount, reduceMotion, signal, untracked, windowSize } from "nsh";
import { Button as Pressable, Menu, MenuItem, Slider, Tooltip } from "nsh/base";
;
/* ---------- i18n (exact Console Models strings) ---------- */
const lang = (() => {
	const l = locale().toLowerCase();
	if (l.startsWith("zh")) return "zh";
	if (l.startsWith("ja")) return "ja";
	return "en";
})();
const STRINGS = {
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
		empty_text: "The pricing catalog lists no chat model."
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
		empty_text: "价格目录中没有聊天模型。"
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
		empty_text: "価格カタログにチャットモデルがありません。"
	}
};
function t(key, vars) {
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
const clamp = (min, value, max) => Math.min(max, Math.max(min, value));
const gutterX = () => {
	const width = windowSize().width;
	if (width <= 620) return 12;
	if (width <= MOBILE_BREAKPOINT) return 14;
	return Math.round(clamp(16, width * .02, 28) * 10) / 10;
};
const gutterY = () => {
	const width = windowSize().width;
	if (width <= 620) return 10;
	if (width <= MOBILE_BREAKPOINT) return 12;
	return Math.round(clamp(12, width * .014, 20) * 10) / 10;
};
const pageGap = () => Math.round(clamp(14, windowSize().width * .016, 24) * 10) / 10;
const pageTop = () => Math.round(clamp(14, windowSize().width * .014, 20) * 10) / 10;
const PROVIDER_GROUPS = [
	"openai",
	"anthropic",
	"zai",
	"gemini",
	"moonshot",
	"minimax",
	"xai"
];
const OTHER_GROUP = "other";
const PROVIDER_NAMES = {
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
	qwen: "Qwen"
};
const GROUP_COLORS = {
	openai: "foreground",
	anthropic: "chart-2",
	zai: "chart-4",
	gemini: "chart-1",
	moonshot: "chart-3",
	minimax: "danger",
	xai: "status-pending",
	[OTHER_GROUP]: "placeholder"
};
const groupColor = (group) => String(token(GROUP_COLORS[group] ?? "placeholder") ?? "#888888");
const REQUEST_PRESETS = [
	{
		id: "chat",
		input: 12e3,
		output: 1e3,
		cache: 50
	},
	{
		id: "agent",
		input: 4e5,
		output: 2e4,
		cache: 85
	},
	{
		id: "document",
		input: 8e5,
		output: 4e3,
		cache: 0
	}
];
const DEFAULT_REQUEST = {
	input: 4e5,
	output: 2e4,
	cache: 85
};
const INPUT_SCALE = {
	min: 1e3,
	decades: 3
};
const OUTPUT_SCALE = {
	min: 100,
	decades: 3
};
const LABEL = "font-mono text-(--text-11) uppercase leading-normal tracking-[0.6px] text-muted-foreground";
const MONO = "font-mono tabular-nums";
const glideStyle = () => ({
	transitionDuration: reduceMotion() ? 0 : 450,
	transitionTimingFunction: "cubic-bezier(0.2, 0.7, 0.2, 1)"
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
const posNum = (value) => {
	const n = Number(value);
	return Number.isFinite(n) && n > 0 ? n : 0;
};
const parseRates = (raw) => ({
	input: posNum(raw?.input),
	output: posNum(raw?.output),
	cached: posNum(raw?.cached_input),
	write: posNum(raw?.cache_write)
});
export function normalizeModels(payload) {
	const list = Array.isArray(payload?.models) ? payload.models : [];
	const models = [];
	for (const raw of list) {
		const name = String(raw?.model || "").trim();
		const provider = String(raw?.provider || "").trim().toLowerCase();
		const base = parseRates(raw);
		if (!name || !base.input || !base.output) continue;
		const tiers = (Array.isArray(raw?.tiers) ? raw.tiers : []).map((tier) => ({
			...parseRates(tier),
			max: posNum(tier?.max_input_tokens)
		})).filter((tier) => tier.input > 0 && tier.output > 0);
		models.push({
			id: `${provider}/${name}`,
			name,
			provider,
			group: PROVIDER_GROUPS.includes(provider) ? provider : OTHER_GROUP,
			...base,
			tiers: tiers.length > 1 ? tiers : [],
			context: posNum(raw?.context_window_tokens),
			latest: raw?.latest === true
		});
	}
	return models;
}
export function providerName(provider) {
	return PROVIDER_NAMES[provider] || provider || "";
}
export function ratesFor(model, inputTokens) {
	const tiers = model.tiers || [];
	for (let i = 0; i < tiers.length; i++) {
		if (!tiers[i].max || inputTokens <= tiers[i].max) return {
			...tiers[i],
			long: i > 0
		};
	}
	if (tiers.length > 0) return {
		...tiers[tiers.length - 1],
		long: true
	};
	return {
		input: model.input,
		output: model.output,
		cached: model.cached,
		write: model.write,
		long: false
	};
}
export function priceRequest(model, req) {
	const now = ratesFor(model, req.input);
	const share = Math.min(100, Math.max(0, posNum(req.cache))) / 100;
	const cachedRate = now.cached || now.input;
	const parts = {
		input: req.input * (1 - share) * now.input / 1e6,
		cached: req.input * share * cachedRate / 1e6,
		output: req.output * now.output / 1e6
	};
	return {
		...model,
		rates: now,
		long: now.long,
		parts,
		cost: parts.input + parts.cached + parts.output
	};
}
export function matchesFilter(model, filter) {
	if (filter.scope !== "all" && !model.latest) return false;
	if (filter.group && filter.group !== "all" && model.group !== filter.group) return false;
	const q = String(filter.query || "").trim().toLowerCase();
	if (!q) return true;
	return model.name.toLowerCase().includes(q) || model.provider.includes(q) || providerName(model.provider).toLowerCase().includes(q);
}
const SORT_KEYS = {
	cost: (m) => m.cost,
	input: (m) => m.rates.input,
	output: (m) => m.rates.output,
	context: (m) => m.context
};
export function buildLibrary(models, req, filter, sort = "cost") {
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
		dearest: scope.length ? scope[0].cost : 0
	};
}
export function groupCounts(models, scope) {
	const counts = {
		all: 0,
		[OTHER_GROUP]: 0
	};
	for (const g of PROVIDER_GROUPS) counts[g] = 0;
	for (const model of models) {
		if (scope !== "all" && !model.latest) continue;
		counts.all += 1;
		counts[model.group] = (counts[model.group] || 0) + 1;
	}
	return counts;
}
export function logPosition(value, low, high) {
	if (!(value > 0) || !(low > 0) || !(high > low)) return 0;
	return Math.min(1, Math.max(0, (Math.log10(value) - Math.log10(low)) / (Math.log10(high) - Math.log10(low))));
}
export function mapScales(models) {
	const axis = (pick) => {
		const values = models.map(pick).filter((value) => value > 0);
		if (values.length === 0) return {
			low: .1,
			high: 100,
			ticks: [1, 10]
		};
		const low = Math.min(...values) / 1.6;
		const high = Math.max(...values) * 1.6;
		const ticks = [
			.1,
			1,
			5,
			20,
			100
		].filter((tick) => tick > low * 1.15 && tick < high / 1.15);
		return {
			low,
			high,
			ticks
		};
	};
	return {
		input: axis((m) => m.rates.input),
		output: axis((m) => m.rates.output)
	};
}
export function tokensToSlider(tokens, scale) {
	return Math.round(logPosition(tokens, scale.min, scale.min * 10 ** scale.decades) * 100);
}
export function sliderToTokens(position, scale) {
	const raw = scale.min * 10 ** (Math.min(100, Math.max(0, Number(position) || 0)) / 100 * scale.decades);
	const unit = 10 ** Math.max(0, Math.floor(Math.log10(raw)) - 1);
	return Math.round(raw / unit) * unit;
}
export function formatCost(value) {
	const n = Number(value) || 0;
	if (n >= 100) return `$${n.toFixed(0)}`;
	if (n >= 1) return `$${n.toFixed(2)}`;
	if (n >= .01) return `$${n.toFixed(3)}`;
	if (n > 0) return `$${n.toFixed(4)}`;
	return "$0";
}
export function formatRate(value) {
	const n = Number(value) || 0;
	if (!n) return "—";
	if (n >= 1) return `$${n.toFixed(2)}`;
	return `$${String(Number(n.toPrecision(3)))}`;
}
export function formatTokens(value) {
	const n = Number(value) || 0;
	if (!n) return "—";
	if (n >= 1e6) return `${Number((n / 1e6).toFixed(2))}M`;
	if (n >= 1e3) return `${Math.round(n / 1e3)}k`;
	return String(n);
}
export function formatWhole(value) {
	const n = Math.trunc(Number(value) || 0);
	if (!Number.isFinite(n)) return "0";
	return new Intl.NumberFormat(locale() || "en-US").format(n);
}
export function formatTimes(cost, cheapest) {
	if (!(cheapest > 0) || !(cost > 0)) return "";
	const times = cost / cheapest;
	if (times < 1.05) return "";
	return `×${times >= 10 ? Math.round(times) : times.toFixed(1)}`;
}
/* ---------- Console-aligned controls ---------- */
function Tip(props) {
	return _$component(Tooltip, {
		delay: 420,
		placement: "top",
		class: "max-w-75 rounded-(--radius-control) border border-line-soft bg-card px-2 pb-1.25 pt-1 shadow-xs transition duration-180",
		startingClass: "opacity-0 translate-y-0.75",
		endingClass: "opacity-0",
		get children() {
			return (() => {
				const __nsh_hv11 = _$element("text");
				_$prop(__nsh_hv11, "class", "text-xs text-(--text-xs) leading-(--leading-17-4) text-foreground");
				_$insert(__nsh_hv11, () => props.text);
				return __nsh_hv11;
			})();
		}
	});
}
/** Console's `Fader` (`components/shared/Fader.tsx`) + `RequestFader`. */
function RequestFader(props) {
	const percent = () => Math.min(100, Math.max(0, props.position));
	return (() => {
		const __nsh_hv12 = _$element("view");
		_$prop(__nsh_hv12, "class", "min-w-0 flex-1 gap-1.5");
		_$prop(__nsh_hv12, "style", { flexBasis: 200 });
		const __nsh_hv13 = _$element("view");
		_$prop(__nsh_hv13, "class", "flex-row items-baseline justify-between gap-2");
		const __nsh_hv14 = _$element("text");
		_$prop(__nsh_hv14, "class", "text-xs text-(--text-xs) text-muted-foreground");
		_$insert(__nsh_hv14, () => props.label);
		const __nsh_hv15 = _$element("text");
		_$prop(__nsh_hv15, "class", `${MONO} text-(--text-13) font-medium text-foreground`);
		_$bindProp(__nsh_hv15, "testID", () => `${props.testID}-value`);
		_$insert(__nsh_hv15, () => props.readout);
		_$append(__nsh_hv13, __nsh_hv14);
		_$append(__nsh_hv13, __nsh_hv15);
		const __nsh_hv16 = _$element("view");
		_$prop(__nsh_hv16, "class", "relative w-full overflow-hidden rounded-(--radius-control) border border-input bg-muted transition-colors duration-120 hover:border-ink/32");
		const __nsh_hv17 = _$element("view");
		_$prop(__nsh_hv17, "class", "absolute inset-0");
		_$prop(__nsh_hv17, "style", { pointerEvents: "none" });
		_$prop(__nsh_hv17, "accessibilityElementsHidden", true);
		_$prop(__nsh_hv17, "importantForAccessibility", "no-hide-descendants");
		const __nsh_hv18 = _$element("view");
		_$prop(__nsh_hv18, "class", "absolute inset-y-0 left-0 rounded-(--radius-control) bg-foreground/12");
		_$bindProp(__nsh_hv18, "style", () => ({
			width: `${percent()}%`,
			minWidth: FADER_MIN_FILL
		}));
		const __nsh_hv19 = _$clone(__nsh_ht1);
		_$append(__nsh_hv18, __nsh_hv19);
		_$append(__nsh_hv17, __nsh_hv18);
		_$append(__nsh_hv16, __nsh_hv17);
		_$insert(__nsh_hv16, _$component(Slider, {
			get value() {
				return props.position;
			},
			min: 0,
			max: 100,
			get step() {
				return props.step ?? 1;
			},
			get accessibilityLabel() {
				return props.label;
			},
			get testID() {
				return props.testID;
			},
			onChange: ({ value }) => props.onChange(Array.isArray(value) ? value[0] : value),
			trackClass: "h-[38px] justify-center",
			indicatorClass: "h-[38px] bg-transparent",
			rangeClass: "bg-transparent",
			thumbClass: "h-[38px] w-6 rounded-(--radius-control) bg-transparent focus-visible:bg-foreground/10"
		}));
		_$append(__nsh_hv12, __nsh_hv13);
		_$append(__nsh_hv12, __nsh_hv16);
		return __nsh_hv12;
	})();
}
/** Console's `SelectField` (`components/ui.tsx`), backed by `nsh/base` `Menu` + `MenuItem`. */
function SelectField(props) {
	const open = signal(false);
	const triggerWidth = signal(0);
	const current = () => props.items.find((item) => item.value === props.value);
	const height = () => props.size === "md" ? "h-11" : "h-9.5";
	return (() => {
		const __nsh_hv20 = _$element("view");
		_$bindProp(__nsh_hv20, "class", () => props.class ?? "");
		_$insert(__nsh_hv20, _$component(Menu, {
			placement: "bottom",
			align: "end",
			offset: 8,
			onOpenChange: ({ open: next }) => open.set(next),
			popupClass: "max-h-80 min-w-55 rounded-(--radius-card) border border-line-faint bg-dialog py-2 shadow-md transition duration-120",
			get popupStyle() {
				return { minWidth: Math.max(220, triggerWidth()) };
			},
			popupStartingClass: "opacity-0 -translate-y-1",
			popupEndingClass: "opacity-0",
			get trigger() {
				return (() => {
					const __nsh_hv21 = _$element("view");
					_$bindProp(__nsh_hv21, "testID", () => props.testID);
					_$bindProp(__nsh_hv21, "accessibilityLabel", () => props.accessibilityLabel || props.placeholder);
					_$bindProp(__nsh_hv21, "accessibilityValue", () => ({ text: current()?.label ?? "" }));
					_$prop(__nsh_hv21, "onLayout", (event) => triggerWidth.set(event.bounds.size.width));
					_$bindProp(__nsh_hv21, "class", () => `${height()} group flex-row items-center justify-between gap-2 rounded-(--radius-control) border bg-field pl-[12.8px] pr-2 transition-colors duration-180 ${open() ? "border-ring" : "border-input"}`);
					const __nsh_hv22 = _$element("text");
					_$bindProp(__nsh_hv22, "class", () => `flex-1 line-clamp-1 text-sm text-(--text-sm) ${current() ? "text-foreground" : "text-placeholder"}`);
					_$insert(__nsh_hv22, () => current()?.label ?? props.placeholder ?? "");
					const __nsh_hv23 = _$element("text");
					_$prop(__nsh_hv23, "accessibilityElementsHidden", true);
					_$bindProp(__nsh_hv23, "class", () => `text-(--text-xs) text-muted-foreground opacity-55 transition duration-180 group-hover:opacity-100 ${open() ? "rotate-180" : ""}`);
					const __nsh_hv24 = _$text("▾");
					_$append(__nsh_hv23, __nsh_hv24);
					_$append(__nsh_hv21, __nsh_hv22);
					_$append(__nsh_hv21, __nsh_hv23);
					return __nsh_hv21;
				})();
			},
			get children() {
				return (() => {
					const __nsh_hv25 = _$element("scroll");
					_$prop(__nsh_hv25, "class", "shrink");
					_$insert(__nsh_hv25, _$each(() => props.items, (item) => _$component(MenuItem, {
						get checked() {
							return item().value === props.value;
						},
						get indicator() {
							return (() => {
								const __nsh_hv26 = _$element("view");
								return __nsh_hv26;
							})();
						},
						indicatorClass: "hidden",
						onSelect: () => props.onChange(item().value),
						get testID() {
							return `${props.testID}-item-${item().value}`;
						},
						class: "mx-2 rounded-(--radius-control) px-2 py-2.5 hover:bg-hover focus:bg-hover",
						get children() {
							return (() => {
								const __nsh_hv27 = _$element("text");
								_$prop(__nsh_hv27, "class", "text-sm text-(--text-sm) leading-(--leading-20) text-foreground");
								_$insert(__nsh_hv27, () => item().label);
								return __nsh_hv27;
							})();
						}
					}), (item) => item.value));
					return __nsh_hv25;
				})();
			}
		}));
		return __nsh_hv20;
	})();
}
/** Console's `TextField` (`components/ui.tsx`), matching `SelectField` height (`h-9.5` / `h-11`). */
function SearchField(props) {
	const focused = signal(false);
	const height = () => props.size === "md" ? "h-11" : "h-9.5";
	return (() => {
		const __nsh_hv28 = _$element("view");
		_$bindProp(__nsh_hv28, "class", () => `${height()} flex-row items-center gap-2 rounded-(--radius-control) border bg-field pl-3 pr-2 transition-colors duration-180 ${focused() ? "border-ring" : "border-input"} ${props.class ?? ""}`);
		const __nsh_hv29 = _$clone(__nsh_ht2);
		const __nsh_hv30 = _$element("input");
		_$prop(__nsh_hv30, "class", "min-w-0 flex-1 self-stretch text-sm text-(--text-sm) text-foreground placeholder:text-placeholder caret-blue");
		_$bindProp(__nsh_hv30, "value", () => props.value);
		_$bindProp(__nsh_hv30, "placeholder", () => props.placeholder);
		_$bindProp(__nsh_hv30, "accessibilityLabel", () => props.placeholder);
		_$bindProp(__nsh_hv30, "testID", () => props.testID);
		_$prop(__nsh_hv30, "onFocus", () => focused.set(true));
		_$prop(__nsh_hv30, "onBlur", () => focused.set(false));
		_$prop(__nsh_hv30, "onChange", ({ value }) => props.onChange(value));
		_$append(__nsh_hv28, __nsh_hv29);
		_$append(__nsh_hv28, __nsh_hv30);
		_$insert(__nsh_hv28, _$cond(() => props.value.length > 0, () => _$component(Pressable, {
			get accessibilityLabel() {
				return props.clearLabel;
			},
			get testID() {
				return `${props.testID}-clear`;
			},
			onPress: () => props.onChange(""),
			class: "size-6 items-center justify-center rounded-full hover:bg-hover",
			get children() {
				return _$clone(__nsh_ht3);
			}
		})));
		return __nsh_hv28;
	})();
}
/** Console's `Tabs narrow` strip for the list header (`components/ui.tsx`). */
function SortTabs(props) {
	return (() => {
		const __nsh_hv31 = _$element("view");
		_$prop(__nsh_hv31, "role", "tablist");
		_$bindProp(__nsh_hv31, "accessibilityLabel", () => props.accessibilityLabel);
		_$bindProp(__nsh_hv31, "testID", () => props.testID);
		_$prop(__nsh_hv31, "class", "flex-row items-center");
		_$insert(__nsh_hv31, _$each(() => props.items, (item) => {
			const active = () => props.value === item().id;
			return _$component(Pressable, {
				role: "tab",
				get selected() {
					return active();
				},
				get accessibilityLabel() {
					return item().label;
				},
				get testID() {
					return `${props.testID}-${item().id}`;
				},
				onPress: () => props.onChange(item().id),
				class: "group relative h-9 shrink-0 flex-row items-center justify-center rounded-(--radius-control) px-2.5 focus-visible:bg-hover",
				get children() {
					return [(() => {
						const __nsh_hv32 = _$element("text");
						_$bindProp(__nsh_hv32, "class", () => `text-xs text-(--text-xs) font-medium transition-colors duration-120 ${active() ? "text-ink" : "text-muted-foreground group-hover:text-foreground"}`);
						_$prop(__nsh_hv32, "style", { numberOfLines: 1 });
						_$insert(__nsh_hv32, () => item().label);
						return __nsh_hv32;
					})(), _$cond(() => active(), () => _$clone(__nsh_ht4))];
				}
			});
		}, (item) => item.id));
		return __nsh_hv31;
	})();
}
/** Console's `ObserveSection variant="boxed"` (`components/observe/parts.tsx`). */
function BoxedSection(props) {
	const pad = () => props.flush ? 0 : props.padding ?? 16;
	return (() => {
		const __nsh_hv33 = _$element("view");
		_$prop(__nsh_hv33, "class", "rounded-(--radius-card) border border-line-soft bg-paper/70");
		_$bindProp(__nsh_hv33, "style", () => ({ padding: pad() }));
		_$bindProp(__nsh_hv33, "testID", () => props.testID);
		_$insert(__nsh_hv33, () => props.children);
		return __nsh_hv33;
	})();
}
function CostBar(props) {
	const part = (value) => props.model.cost > 0 ? value / props.model.cost : 0;
	return (() => {
		const __nsh_hv34 = _$element("view");
		_$prop(__nsh_hv34, "accessibilityElementsHidden", true);
		_$bindProp(__nsh_hv34, "class", () => `h-2.5 flex-row overflow-hidden rounded-full bg-foreground/8 ${props.class ?? ""}`);
		const __nsh_hv35 = _$element("view");
		_$prop(__nsh_hv35, "class", "flex-row transition-all");
		_$bindProp(__nsh_hv35, "style", () => ({
			width: `${Math.round(props.width * 1e3) / 10}%`,
			...glideStyle()
		}));
		const __nsh_hv36 = _$element("view");
		_$prop(__nsh_hv36, "class", "bg-primary");
		_$bindProp(__nsh_hv36, "style", () => ({
			flexGrow: part(props.model.parts.input),
			flexBasis: 0
		}));
		const __nsh_hv37 = _$element("view");
		_$prop(__nsh_hv37, "class", "bg-blue-light");
		_$bindProp(__nsh_hv37, "style", () => ({
			flexGrow: part(props.model.parts.cached),
			flexBasis: 0
		}));
		const __nsh_hv38 = _$element("view");
		_$prop(__nsh_hv38, "class", "bg-blue-lighter");
		_$bindProp(__nsh_hv38, "style", () => ({
			flexGrow: part(props.model.parts.output),
			flexBasis: 0
		}));
		_$append(__nsh_hv35, __nsh_hv36);
		_$append(__nsh_hv35, __nsh_hv37);
		_$append(__nsh_hv35, __nsh_hv38);
		_$append(__nsh_hv34, __nsh_hv35);
		return __nsh_hv34;
	})();
}
/* ---------- Page ---------- */
function ModelsCanvas() {
	const payload = signal({});
	const refreshing = signal(false);
	const error = signal("");
	const autoLoaded = signal(false);
	const request = signal({ ...DEFAULT_REQUEST });
	const scope = signal("latest");
	const group = signal("all");
	const query = signal("");
	const sort = signal("cost");
	const picked = signal("");
	const plot = signal({
		w: 0,
		h: 0
	});
	const post = (message) => host.post("canvas.message", JSON.stringify(message));
	function triggerRefresh() {
		if (refreshing()) return;
		batch(() => {
			refreshing.set(true);
			error.set("");
		});
		post({
			action: "refresh",
			args: {}
		});
	}
	host.on("canvas.message", (raw) => {
		if (typeof raw !== "string") return;
		let msg;
		try {
			msg = JSON.parse(raw);
		} catch {
			return;
		}
		if (msg.type === "init" || msg.type === "state") {
			const next = msg.state && typeof msg.state === "object" ? msg.state : {};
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
	const controlSize = () => mobile() ? "md" : "sm";
	const filter = () => ({
		scope: scope(),
		group: group(),
		query: query()
	});
	const library = computed(() => buildLibrary(models(), request(), filter(), sort()));
	const counts = computed(() => groupCounts(models(), scope()));
	const total = () => library().scope.length;
	const selected = computed(() => library().all.find((model) => model.id === picked()) ?? library().scope[0]);
	const inRows = (id) => library().rows.some((model) => model.id === id);
	const preset = () => REQUEST_PRESETS.find((item) => item.input === request().input && item.output === request().output && item.cache === request().cache)?.id ?? "";
	const setRequest = (patch) => request.set({
		...untracked(request),
		...patch
	});
	const barWidth = (model) => Math.max(.015, logPosition(model.cost, library().cheapest / 3, library().dearest));
	/* ---------- the map ---------- */
	const scales = computed(() => mapScales(library().all));
	const dotX = (model) => logPosition(model.rates.input, scales().input.low, scales().input.high) * plot().w;
	const dotY = (model) => (1 - logPosition(model.rates.output, scales().output.low, scales().output.high)) * plot().h;
	const shown = (model) => model.id === selected()?.id || inRows(model.id);
	const dotTip = (model) => `${model.name} · ${t("input")} ${formatRate(model.rates.input)} · ${t("output")} ${formatRate(model.rates.output)}${model.long ? ` · ${t("long_rates")}` : ""}`;
	const renderMap = () => (() => {
		const __nsh_hv39 = _$element("view");
		_$prop(__nsh_hv39, "class", "min-w-0 flex-1 gap-2");
		const __nsh_hv40 = _$element("view");
		_$prop(__nsh_hv40, "class", "flex-row items-center gap-3 pl-11");
		const __nsh_hv41 = _$element("text");
		_$prop(__nsh_hv41, "class", `${LABEL} min-w-0 flex-1`);
		_$insert(__nsh_hv41, () => t("map_title"));
		_$append(__nsh_hv40, __nsh_hv41);
		const __nsh_hv42 = _$element("view");
		_$prop(__nsh_hv42, "class", "flex-row gap-1.5");
		const __nsh_hv43 = _$element("view");
		_$prop(__nsh_hv43, "class", "relative w-10");
		_$bindProp(__nsh_hv43, "style", () => ({ height: wide() ? 340 : 260 }));
		_$prop(__nsh_hv43, "accessibilityElementsHidden", true);
		_$insert(__nsh_hv43, _$each(() => scales().output.ticks, (tick) => (() => {
			const __nsh_hv44 = _$element("text");
			_$prop(__nsh_hv44, "class", `${MONO} absolute right-0 text-(--text-11) text-muted-foreground`);
			_$bindProp(__nsh_hv44, "style", () => ({ top: (1 - logPosition(tick(), scales().output.low, scales().output.high)) * plot().h - 7 }));
			_$insert(__nsh_hv44, () => `$${tick()}`);
			return __nsh_hv44;
		})(), (tick) => String(tick)));
		const __nsh_hv45 = _$element("view");
		_$prop(__nsh_hv45, "class", "relative min-w-0 flex-1 border-b border-l border-line");
		_$bindProp(__nsh_hv45, "style", () => ({ height: wide() ? 340 : 260 }));
		_$prop(__nsh_hv45, "onLayout", ({ bounds }) => {
			const next = {
				w: Math.round(bounds.size.width),
				h: Math.round(bounds.size.height)
			};
			if (next.w !== plot().w || next.h !== plot().h) plot.set(next);
		});
		_$prop(__nsh_hv45, "testID", "models-map");
		_$insert(__nsh_hv45, _$cond(() => plot().w > 0, () => [
			_$each(() => scales().output.ticks, (tick) => (() => {
				const __nsh_hv46 = _$element("view");
				_$prop(__nsh_hv46, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv46, "class", "absolute left-0 right-0 h-px bg-line-faint");
				_$bindProp(__nsh_hv46, "style", () => ({ top: (1 - logPosition(tick(), scales().output.low, scales().output.high)) * plot().h }));
				return __nsh_hv46;
			})(), (tick) => `y${tick}`),
			_$each(() => scales().input.ticks, (tick) => (() => {
				const __nsh_hv47 = _$element("view");
				_$prop(__nsh_hv47, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv47, "class", "absolute bottom-0 top-0 w-px bg-line-faint");
				_$bindProp(__nsh_hv47, "style", () => ({ left: logPosition(tick(), scales().input.low, scales().input.high) * plot().w }));
				return __nsh_hv47;
			})(), (tick) => `x${tick}`),
			_$cond(() => !!selected(), () => [(() => {
				const __nsh_hv48 = _$element("view");
				_$prop(__nsh_hv48, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv48, "class", "absolute left-0 border-t border-dashed border-primary transition-all");
				_$bindProp(__nsh_hv48, "style", () => ({
					top: 0,
					width: dotX(selected()),
					transform: [{ translateY: dotY(selected()) }],
					...glideStyle()
				}));
				return __nsh_hv48;
			})(), (() => {
				const __nsh_hv49 = _$element("view");
				_$prop(__nsh_hv49, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv49, "class", "absolute bottom-0 border-l border-dashed border-primary transition-all");
				_$bindProp(__nsh_hv49, "style", () => ({
					left: 0,
					height: plot().h - dotY(selected()),
					transform: [{ translateX: dotX(selected()) }],
					...glideStyle()
				}));
				return __nsh_hv49;
			})()]),
			_$each(() => library().all.filter((model) => model.long && shown(model)), (model) => (() => {
				const __nsh_hv50 = _$element("view");
				_$prop(__nsh_hv50, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv50, "class", "absolute left-0 top-0 rounded-full border border-dashed");
				_$bindProp(__nsh_hv50, "style", () => ({
					width: DOT + 3,
					height: DOT + 3,
					borderColor: groupColor(model().group),
					transform: [{ translateX: logPosition(model().input, scales().input.low, scales().input.high) * plot().w - (DOT + 3) / 2 }, { translateY: (1 - logPosition(model().output, scales().output.low, scales().output.high)) * plot().h - (DOT + 3) / 2 }]
				}));
				_$bindProp(__nsh_hv50, "testID", () => `models-ghost-${model().id}`);
				return __nsh_hv50;
			})(), (model) => `ghost:${model.id}`),
			_$each(() => library().all, (model) => {
				const on = () => model().id === selected()?.id;
				return (() => {
					const __nsh_hv51 = _$element("view");
					_$prop(__nsh_hv51, "class", "absolute left-0 top-0 transition");
					_$bindProp(__nsh_hv51, "style", () => ({
						width: DOT_BOX,
						height: DOT_BOX,
						opacity: shown(model()) ? 1 : .12,
						zIndex: on() ? 3 : shown(model()) ? 1 : 0,
						transform: [{ translateX: dotX(model()) - DOT_BOX / 2 }, { translateY: dotY(model()) - DOT_BOX / 2 }],
						...glideStyle()
					}));
					_$insert(__nsh_hv51, _$component(Pressable, {
						get selected() {
							return on();
						},
						onPress: () => picked.set(model().id),
						get accessibilityLabel() {
							return dotTip(model());
						},
						get tooltip() {
							return _$component(Tip, { get text() {
								return dotTip(model());
							} });
						},
						get testID() {
							return `models-dot-${model().id}`;
						},
						class: "size-5 items-center justify-center rounded-full",
						get children() {
							return (() => {
								const __nsh_hv52 = _$element("view");
								_$bindProp(__nsh_hv52, "class", () => `rounded-full ${on() ? "border-2 border-card" : ""}`);
								_$bindProp(__nsh_hv52, "style", () => ({
									width: on() ? DOT_SELECTED : DOT,
									height: on() ? DOT_SELECTED : DOT,
									backgroundColor: groupColor(model().group),
									boxShadow: on() ? `0 0 0 2px ${String(token("primary") ?? "#2563eb")}` : undefined
								}));
								return __nsh_hv52;
							})();
						}
					}));
					return __nsh_hv51;
				})();
			}, (model) => model.id),
			_$cond(() => !!selected(), () => [
				(() => {
					const __nsh_hv53 = _$element("view");
					_$prop(__nsh_hv53, "accessibilityElementsHidden", true);
					_$prop(__nsh_hv53, "class", "absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5 transition-transform");
					_$bindProp(__nsh_hv53, "style", () => ({
						transform: [{ translateX: -44 }, { translateY: dotY(selected()) - 10 }],
						...glideStyle(),
						zIndex: 4
					}));
					const __nsh_hv54 = _$element("text");
					_$prop(__nsh_hv54, "class", `${MONO} text-(--text-11) font-medium text-primary-foreground`);
					_$prop(__nsh_hv54, "testID", "models-cross-output");
					_$insert(__nsh_hv54, () => formatRate(selected().rates.output));
					_$append(__nsh_hv53, __nsh_hv54);
					return __nsh_hv53;
				})(),
				(() => {
					const __nsh_hv55 = _$element("view");
					_$prop(__nsh_hv55, "accessibilityElementsHidden", true);
					_$prop(__nsh_hv55, "class", "absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5 transition-transform");
					_$bindProp(__nsh_hv55, "style", () => ({
						transform: [{ translateX: dotX(selected()) - 20 }, { translateY: plot().h + 4 }],
						...glideStyle(),
						zIndex: 4
					}));
					const __nsh_hv56 = _$element("text");
					_$prop(__nsh_hv56, "class", `${MONO} text-(--text-11) font-medium text-primary-foreground`);
					_$prop(__nsh_hv56, "testID", "models-cross-input");
					_$insert(__nsh_hv56, () => formatRate(selected().rates.input));
					_$append(__nsh_hv55, __nsh_hv56);
					return __nsh_hv55;
				})(),
				(() => {
					const __nsh_hv57 = _$element("view");
					_$prop(__nsh_hv57, "accessibilityElementsHidden", true);
					_$prop(__nsh_hv57, "class", "absolute left-0 top-0 rounded bg-card/90 px-1 transition-transform");
					_$bindProp(__nsh_hv57, "style", () => ({
						transform: [{ translateX: dotX(selected()) > plot().w * .7 ? dotX(selected()) - 150 : dotX(selected()) + 12 }, { translateY: dotY(selected()) - 24 }],
						...glideStyle(),
						zIndex: 4,
						pointerEvents: "none"
					}));
					const __nsh_hv58 = _$element("text");
					_$prop(__nsh_hv58, "class", `${MONO} text-xs text-(--text-xs) font-medium text-foreground`);
					_$prop(__nsh_hv58, "style", { numberOfLines: 1 });
					_$insert(__nsh_hv58, () => selected().name);
					_$append(__nsh_hv57, __nsh_hv58);
					return __nsh_hv57;
				})()
			])
		]));
		_$append(__nsh_hv42, __nsh_hv43);
		_$append(__nsh_hv42, __nsh_hv45);
		const __nsh_hv59 = _$element("view");
		_$prop(__nsh_hv59, "class", "relative ml-[46px] h-5");
		_$prop(__nsh_hv59, "accessibilityElementsHidden", true);
		_$insert(__nsh_hv59, _$each(() => scales().input.ticks, (tick) => (() => {
			const __nsh_hv60 = _$element("text");
			_$prop(__nsh_hv60, "class", `${MONO} absolute top-0 text-(--text-11) text-muted-foreground`);
			_$bindProp(__nsh_hv60, "style", () => ({ left: logPosition(tick(), scales().input.low, scales().input.high) * plot().w - 10 }));
			_$insert(__nsh_hv60, () => `$${tick()}`);
			return __nsh_hv60;
		})(), (tick) => String(tick)));
		_$append(__nsh_hv39, __nsh_hv40);
		_$append(__nsh_hv39, __nsh_hv42);
		_$append(__nsh_hv39, __nsh_hv59);
		return __nsh_hv39;
	})();
	/* ---------- the model looked at ---------- */
	const renderReadout = () => (() => {
		const __nsh_hv61 = _$element("view");
		_$prop(__nsh_hv61, "class", "gap-4");
		_$bindProp(__nsh_hv61, "style", () => wide() ? { width: 320 } : undefined);
		_$prop(__nsh_hv61, "testID", "models-selected");
		const __nsh_hv62 = _$element("view");
		_$prop(__nsh_hv62, "class", "gap-1");
		const __nsh_hv63 = _$element("view");
		_$prop(__nsh_hv63, "class", "flex-row items-center gap-1.5");
		const __nsh_hv64 = _$element("view");
		_$prop(__nsh_hv64, "accessibilityElementsHidden", true);
		_$prop(__nsh_hv64, "class", "size-2 rounded-full");
		_$bindProp(__nsh_hv64, "style", () => ({ backgroundColor: groupColor(selected().group) }));
		const __nsh_hv65 = _$element("text");
		_$prop(__nsh_hv65, "class", "text-xs text-(--text-xs) text-subtle");
		_$insert(__nsh_hv65, () => providerName(selected().provider));
		_$append(__nsh_hv63, __nsh_hv64);
		_$append(__nsh_hv63, __nsh_hv65);
		const __nsh_hv66 = _$element("text");
		_$prop(__nsh_hv66, "class", `${MONO} text-xl text-(--text-xl) font-medium tracking-[-0.4px] text-foreground`);
		_$prop(__nsh_hv66, "role", "header");
		_$prop(__nsh_hv66, "style", { numberOfLines: 1 });
		_$prop(__nsh_hv66, "testID", "models-selected-name");
		_$insert(__nsh_hv66, () => selected().name);
		_$append(__nsh_hv62, __nsh_hv63);
		_$append(__nsh_hv62, __nsh_hv66);
		const __nsh_hv67 = _$element("view");
		_$prop(__nsh_hv67, "class", "gap-1.5");
		const __nsh_hv68 = _$element("view");
		_$prop(__nsh_hv68, "class", "self-start");
		_$bindProp(__nsh_hv68, "tooltip", () => _$component(Tip, { get text() {
			return t("request_cost");
		} }));
		const __nsh_hv69 = _$element("text");
		_$prop(__nsh_hv69, "class", `${MONO} font-semibold tracking-[-0.055em] text-foreground`);
		_$bindProp(__nsh_hv69, "style", () => ({
			fontSize: wide() ? 64 : 52,
			lineHeight: wide() ? 58 : 48
		}));
		_$prop(__nsh_hv69, "testID", "models-selected-cost");
		_$insert(__nsh_hv69, () => formatCost(selected().cost));
		_$append(__nsh_hv68, __nsh_hv69);
		const __nsh_hv70 = _$element("text");
		_$prop(__nsh_hv70, "class", "text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground");
		_$prop(__nsh_hv70, "testID", "models-selected-note");
		_$insert(__nsh_hv70, () => selected().long ? t("note_long", {
			tokens: formatTokens(selected().tiers[0]?.max),
			rate: formatRate(selected().rates.input),
			base: formatRate(selected().input)
		}) : selected().tiers.length > 0 ? t("note_tiered", {
			tokens: formatTokens(selected().tiers[0]?.max),
			rate: formatRate(selected().tiers[1]?.input),
			base: formatRate(selected().input)
		}) : t("note_flat"));
		_$append(__nsh_hv67, __nsh_hv68);
		_$append(__nsh_hv67, __nsh_hv70);
		const __nsh_hv71 = _$element("view");
		_$prop(__nsh_hv71, "class", "gap-2");
		_$insert(__nsh_hv71, _$each(() => [
			{
				key: "input",
				label: t("input"),
				rate: selected().rates.input,
				cost: selected().parts.input
			},
			{
				key: "cached",
				label: t("cached"),
				rate: selected().rates.cached || selected().rates.input,
				cost: selected().parts.cached
			},
			{
				key: "output",
				label: t("output"),
				rate: selected().rates.output,
				cost: selected().parts.output
			}
		], (item) => (() => {
			const __nsh_hv72 = _$element("view");
			_$prop(__nsh_hv72, "class", "flex-row items-baseline gap-3");
			const __nsh_hv73 = _$element("text");
			_$prop(__nsh_hv73, "class", "min-w-0 flex-1 text-sm text-(--text-sm) text-subtle");
			_$insert(__nsh_hv73, () => item().label);
			const __nsh_hv74 = _$element("text");
			_$prop(__nsh_hv74, "class", `${MONO} text-xs text-(--text-xs) text-muted-foreground`);
			_$insert(__nsh_hv74, () => t("per_million", { rate: formatRate(item().rate) }));
			const __nsh_hv75 = _$element("text");
			_$prop(__nsh_hv75, "class", `${MONO} w-18 text-right text-sm text-(--text-sm) text-foreground`);
			_$bindProp(__nsh_hv75, "testID", () => `models-selected-${item().key}`);
			_$insert(__nsh_hv75, () => formatCost(item().cost));
			_$append(__nsh_hv72, __nsh_hv73);
			_$append(__nsh_hv72, __nsh_hv74);
			_$append(__nsh_hv72, __nsh_hv75);
			return __nsh_hv72;
		})(), (item) => item.key));
		const __nsh_hv76 = _$element("view");
		_$prop(__nsh_hv76, "class", "flex-row gap-4 border-t border-line-soft pt-3.5");
		const __nsh_hv77 = _$element("view");
		_$prop(__nsh_hv77, "class", "flex-1 gap-1");
		const __nsh_hv78 = _$element("text");
		_$prop(__nsh_hv78, "class", LABEL);
		_$insert(__nsh_hv78, () => t("context"));
		const __nsh_hv79 = _$element("text");
		_$prop(__nsh_hv79, "class", "text-base text-(--text-base) font-semibold text-foreground");
		_$insert(__nsh_hv79, () => formatTokens(selected().context));
		_$append(__nsh_hv77, __nsh_hv78);
		_$append(__nsh_hv77, __nsh_hv79);
		const __nsh_hv80 = _$element("view");
		_$prop(__nsh_hv80, "class", "flex-1 gap-1");
		const __nsh_hv81 = _$element("text");
		_$prop(__nsh_hv81, "class", LABEL);
		_$insert(__nsh_hv81, () => t("rank"));
		const __nsh_hv82 = _$element("text");
		_$prop(__nsh_hv82, "class", "text-base text-(--text-base) font-semibold text-foreground");
		_$prop(__nsh_hv82, "testID", "models-selected-rank");
		_$insert(__nsh_hv82, () => library().ranks.has(selected().id) ? t("rank_of", {
			rank: library().ranks.get(selected().id),
			total: total()
		}) : t("rank_older"));
		_$append(__nsh_hv80, __nsh_hv81);
		_$append(__nsh_hv80, __nsh_hv82);
		_$append(__nsh_hv76, __nsh_hv77);
		_$append(__nsh_hv76, __nsh_hv80);
		_$append(__nsh_hv61, __nsh_hv62);
		_$append(__nsh_hv61, __nsh_hv67);
		_$append(__nsh_hv61, __nsh_hv71);
		_$append(__nsh_hv61, __nsh_hv76);
		_$insert(__nsh_hv61, _$component(CostBar, {
			get model() {
				return selected();
			},
			width: 1
		}), __nsh_hv71);
		return __nsh_hv61;
	})();
	/* ---------- the list ---------- */
	const sortItems = () => [
		{
			id: "input",
			label: t("input")
		},
		{
			id: "output",
			label: t("output")
		},
		...wide() ? [{
			id: "context",
			label: t("context")
		}] : [],
		{
			id: "cost",
			label: t("request_cost")
		}
	];
	const renderRow = (model, pinned = false) => {
		const on = () => model().id === selected()?.id;
		return _$component(Pressable, {
			get selected() {
				return on();
			},
			onPress: () => picked.set(model().id),
			get accessibilityLabel() {
				return `${model().name}, ${formatCost(model().cost)}`;
			},
			get testID() {
				return `${pinned ? "models-pinned" : "models-row"}-${model().id}`;
			},
			class: "flex-row items-center gap-3 rounded-(--radius-control) px-3 hover:bg-hover-soft selected:bg-selection",
			get style() {
				return { minHeight: wide() ? ROW_HEIGHT : ROW_HEIGHT_NARROW };
			},
			get children() {
				return [
					(() => {
						const __nsh_hv83 = _$element("text");
						_$prop(__nsh_hv83, "class", `${MONO} w-6 text-(--text-11) text-muted-foreground`);
						_$insert(__nsh_hv83, () => library().ranks.has(model().id) ? String(library().ranks.get(model().id)).padStart(2, "0") : "··");
						return __nsh_hv83;
					})(),
					(() => {
						const __nsh_hv84 = _$element("view");
						_$prop(__nsh_hv84, "class", "min-w-0 flex-row items-center gap-2");
						_$prop(__nsh_hv84, "style", {
							flexGrow: 1.3,
							flexBasis: 0
						});
						const __nsh_hv85 = _$element("view");
						_$prop(__nsh_hv85, "accessibilityElementsHidden", true);
						_$prop(__nsh_hv85, "class", "size-2 shrink-0 rounded-full");
						_$bindProp(__nsh_hv85, "style", () => ({ backgroundColor: groupColor(model().group) }));
						const __nsh_hv86 = _$element("view");
						_$prop(__nsh_hv86, "class", "min-w-0 shrink gap-0.5");
						const __nsh_hv87 = _$element("text");
						_$prop(__nsh_hv87, "class", `${MONO} text-sm text-(--text-sm) text-foreground`);
						_$prop(__nsh_hv87, "style", { numberOfLines: 1 });
						_$insert(__nsh_hv87, () => model().name);
						_$append(__nsh_hv86, __nsh_hv87);
						_$insert(__nsh_hv86, _$cond(() => !wide(), () => (() => {
							const __nsh_hv88 = _$element("text");
							_$prop(__nsh_hv88, "class", `${MONO} text-(--text-11) text-muted-foreground`);
							_$prop(__nsh_hv88, "style", { numberOfLines: 1 });
							_$insert(__nsh_hv88, () => `${formatRate(model().rates.input)} · ${formatRate(model().rates.output)}`);
							return __nsh_hv88;
						})()));
						_$append(__nsh_hv84, __nsh_hv85);
						_$append(__nsh_hv84, __nsh_hv86);
						return __nsh_hv84;
					})(),
					_$cond(() => wide(), () => [
						(() => {
							const __nsh_hv89 = _$element("view");
							_$prop(__nsh_hv89, "class", "min-w-0");
							_$prop(__nsh_hv89, "style", {
								flexGrow: 2,
								flexBasis: 0
							});
							_$insert(__nsh_hv89, _$component(CostBar, {
								get model() {
									return model();
								},
								get width() {
									return barWidth(model());
								}
							}));
							return __nsh_hv89;
						})(),
						(() => {
							const __nsh_hv90 = _$element("text");
							_$prop(__nsh_hv90, "class", `${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`);
							_$insert(__nsh_hv90, () => formatTimes(model().cost, library().cheapest));
							return __nsh_hv90;
						})(),
						(() => {
							const __nsh_hv91 = _$element("text");
							_$prop(__nsh_hv91, "class", `${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`);
							_$insert(__nsh_hv91, () => formatRate(model().rates.input));
							return __nsh_hv91;
						})(),
						(() => {
							const __nsh_hv92 = _$element("text");
							_$prop(__nsh_hv92, "class", `${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`);
							_$insert(__nsh_hv92, () => formatRate(model().rates.output));
							return __nsh_hv92;
						})(),
						(() => {
							const __nsh_hv93 = _$element("text");
							_$prop(__nsh_hv93, "class", `${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`);
							_$insert(__nsh_hv93, () => formatTokens(model().context));
							return __nsh_hv93;
						})()
					]),
					(() => {
						const __nsh_hv94 = _$element("text");
						_$prop(__nsh_hv94, "class", `${MONO} w-20 text-right text-sm text-(--text-sm) font-medium text-foreground`);
						_$insert(__nsh_hv94, () => formatCost(model().cost));
						return __nsh_hv94;
					})()
				];
			}
		});
	};
	const pinnedShown = () => !!selected() && !inRows(selected().id);
	return (() => {
		const __nsh_hv95 = _$element("view");
		_$prop(__nsh_hv95, "class", "flex-1 bg-card");
		_$prop(__nsh_hv95, "testID", "models-page");
		const __nsh_hv96 = _$element("view");
		_$prop(__nsh_hv96, "class", "flex-row items-center justify-between gap-2 border-b border-line-soft py-2");
		_$bindProp(__nsh_hv96, "style", () => ({
			height: CHROME_BAR_HEIGHT,
			paddingHorizontal: gutterX()
		}));
		const __nsh_hv97 = _$element("text");
		_$prop(__nsh_hv97, "role", "header");
		_$prop(__nsh_hv97, "class", "min-w-0 flex-1 pb-[2.4px] pt-[0.4px] text-xl text-(--text-xl) font-normal leading-(--leading-22-8) tracking-[-0.6px] text-foreground");
		_$insert(__nsh_hv97, () => t("title"));
		_$append(__nsh_hv96, __nsh_hv97);
		_$insert(__nsh_hv96, _$component(Pressable, {
			get disabled() {
				return refreshing();
			},
			onPress: triggerRefresh,
			get accessibilityLabel() {
				return refreshing() ? t("refreshing") : t("refresh");
			},
			testID: "models-refresh",
			class: "h-8 flex-row items-center justify-center rounded-(--radius-control) px-2.5 hover:bg-hover active:bg-press disabled:opacity-50",
			get children() {
				return (() => {
					const __nsh_hv98 = _$element("text");
					_$prop(__nsh_hv98, "class", "text-xs text-(--text-xs) font-medium text-subtle");
					_$insert(__nsh_hv98, () => refreshing() ? t("refreshing") : t("refresh"));
					return __nsh_hv98;
				})();
			}
		}));
		const __nsh_hv99 = _$element("scroll");
		_$prop(__nsh_hv99, "class", "flex-1");
		const __nsh_hv100 = _$element("view");
		_$bindProp(__nsh_hv100, "style", () => ({
			rowGap: pageGap(),
			paddingTop: pageTop(),
			paddingHorizontal: gutterX(),
			paddingBottom: gutterY() + (theme()?.bottomInset ?? 0)
		}));
		_$insert(__nsh_hv100, [_$cond(() => !!error(), () => (() => {
			const __nsh_hv101 = _$element("view");
			_$prop(__nsh_hv101, "class", "rounded-(--radius-card) border border-danger/40 bg-close px-4 py-3");
			const __nsh_hv102 = _$element("text");
			_$prop(__nsh_hv102, "class", "text-xs text-(--text-xs) text-danger");
			_$prop(__nsh_hv102, "testID", "models-error");
			_$insert(__nsh_hv102, () => error());
			_$append(__nsh_hv101, __nsh_hv102);
			return __nsh_hv101;
		})()), _$cond(() => models().length > 0, () => [
			(() => {
				const __nsh_hv103 = _$element("view");
				_$prop(__nsh_hv103, "class", "flex-row flex-wrap items-end gap-x-6 gap-y-3");
				_$prop(__nsh_hv103, "testID", "models-request");
				const __nsh_hv104 = _$element("view");
				_$bindProp(__nsh_hv104, "class", () => `gap-2 ${wide() ? CONTROL_COLUMN : "w-full"}`);
				const __nsh_hv105 = _$element("text");
				_$prop(__nsh_hv105, "class", "text-xs text-(--text-xs) text-muted-foreground");
				_$insert(__nsh_hv105, () => t("request"));
				_$append(__nsh_hv104, __nsh_hv105);
				_$insert(__nsh_hv104, _$component(SelectField, {
					get accessibilityLabel() {
						return t("request");
					},
					get placeholder() {
						return t("preset_custom");
					},
					get items() {
						return REQUEST_PRESETS.map((item) => ({
							value: item.id,
							label: t(`preset_${item.id}`)
						}));
					},
					get value() {
						return preset() || null;
					},
					onChange: (id) => {
						const next = REQUEST_PRESETS.find((item) => item.id === id);
						if (next) request.set({
							input: next.input,
							output: next.output,
							cache: next.cache
						});
					},
					get size() {
						return controlSize();
					},
					testID: "models-presets"
				}));
				const __nsh_hv106 = _$element("view");
				_$prop(__nsh_hv106, "class", "min-w-0 flex-1 flex-row flex-wrap gap-x-5 gap-y-3");
				_$prop(__nsh_hv106, "style", { flexBasis: FADERS_WIDTH });
				_$insert(__nsh_hv106, [
					_$component(RequestFader, {
						get label() {
							return t("input_tokens");
						},
						get readout() {
							return formatWhole(request().input);
						},
						get position() {
							return tokensToSlider(request().input, INPUT_SCALE);
						},
						onChange: (position) => setRequest({ input: sliderToTokens(position, INPUT_SCALE) }),
						testID: "models-input-tokens"
					}),
					_$component(RequestFader, {
						get label() {
							return t("output_tokens");
						},
						get readout() {
							return formatWhole(request().output);
						},
						get position() {
							return tokensToSlider(request().output, OUTPUT_SCALE);
						},
						onChange: (position) => setRequest({ output: sliderToTokens(position, OUTPUT_SCALE) }),
						testID: "models-output-tokens"
					}),
					_$component(RequestFader, {
						get label() {
							return t("cache_share");
						},
						get readout() {
							return `${request().cache}%`;
						},
						get position() {
							return request().cache;
						},
						step: 5,
						onChange: (position) => setRequest({ cache: Math.round(position) }),
						testID: "models-cache-share"
					})
				]);
				_$append(__nsh_hv103, __nsh_hv104);
				_$append(__nsh_hv103, __nsh_hv106);
				return __nsh_hv103;
			})(),
			(() => {
				const __nsh_hv107 = _$element("view");
				_$prop(__nsh_hv107, "class", "gap-3");
				_$prop(__nsh_hv107, "testID", "models-filter");
				const __nsh_hv108 = _$element("view");
				_$prop(__nsh_hv108, "class", "flex-row flex-wrap items-center gap-x-6 gap-y-3");
				_$insert(__nsh_hv108, [_$component(SelectField, {
					get placeholder() {
						return t("scope");
					},
					get accessibilityLabel() {
						return t("scope");
					},
					get items() {
						return [{
							value: "latest",
							label: `${t("scope_latest")} · ${models().filter((model) => model.latest).length}`
						}, {
							value: "all",
							label: `${t("scope_all")} · ${models().length}`
						}];
					},
					get value() {
						return scope();
					},
					onChange: (id) => {
						const next = id === "all" ? "all" : "latest";
						scope.set(next);
						post({
							type: "ui_state",
							value: { scope: next }
						});
					},
					get size() {
						return controlSize();
					},
					get class() {
						return wide() ? CONTROL_COLUMN : "min-w-0 grow shrink basis-[200px]";
					},
					testID: "models-scope"
				}), _$component(SearchField, {
					get size() {
						return controlSize();
					},
					class: "min-w-0 grow shrink basis-[200px]",
					get value() {
						return query();
					},
					onChange: (value) => query.set(value),
					get placeholder() {
						return t("search");
					},
					get clearLabel() {
						return t("clear");
					},
					testID: "models-search"
				})]);
				const __nsh_hv109 = _$element("view");
				_$prop(__nsh_hv109, "class", "w-full flex-row flex-wrap gap-1.5");
				_$prop(__nsh_hv109, "role", "tablist");
				_$bindProp(__nsh_hv109, "accessibilityLabel", () => t("provider"));
				_$prop(__nsh_hv109, "testID", "models-provider");
				_$insert(__nsh_hv109, _$each(() => [
					"all",
					...PROVIDER_GROUPS,
					OTHER_GROUP
				].filter((id) => id === "all" || counts()[id] > 0), (id) => _$component(Pressable, {
					role: "tab",
					get selected() {
						return group() === id();
					},
					onPress: () => group.set(id()),
					get accessibilityLabel() {
						return id() === "all" ? t("provider_all") : id() === OTHER_GROUP ? t("provider_other") : providerName(id());
					},
					get testID() {
						return `models-group-${id()}`;
					},
					class: "h-8 flex-row items-center gap-1.5 rounded-full border border-line-soft px-3 transition-colors duration-180 hover:bg-hover selected:border-line selected:bg-selection",
					get children() {
						return [
							_$cond(() => id() !== "all", () => (() => {
								const __nsh_hv110 = _$element("view");
								_$prop(__nsh_hv110, "accessibilityElementsHidden", true);
								_$prop(__nsh_hv110, "class", "size-2 rounded-full");
								_$bindProp(__nsh_hv110, "style", () => ({ backgroundColor: groupColor(id()) }));
								return __nsh_hv110;
							})()),
							(() => {
								const __nsh_hv111 = _$element("text");
								_$prop(__nsh_hv111, "class", "text-xs text-(--text-xs) text-foreground");
								_$insert(__nsh_hv111, () => id() === "all" ? t("provider_all") : id() === OTHER_GROUP ? t("provider_other") : providerName(id()));
								return __nsh_hv111;
							})(),
							(() => {
								const __nsh_hv112 = _$element("text");
								_$prop(__nsh_hv112, "class", `${MONO} text-xs text-(--text-xs) text-muted-foreground`);
								_$insert(__nsh_hv112, () => String(counts()[id()] ?? 0));
								return __nsh_hv112;
							})()
						];
					}
				}), (id) => id));
				_$append(__nsh_hv107, __nsh_hv108);
				_$append(__nsh_hv107, __nsh_hv109);
				return __nsh_hv107;
			})(),
			_$cond(() => !!selected(), () => [_$component(BoxedSection, {
				get padding() {
					return wide() ? 22 : 16;
				},
				testID: "models-hero",
				get children() {
					return (() => {
						const __nsh_hv113 = _$element("view");
						_$bindProp(__nsh_hv113, "class", () => wide() ? "flex-row" : "");
						_$bindProp(__nsh_hv113, "style", () => wide() ? { columnGap: 26 } : { rowGap: 22 });
						_$insert(__nsh_hv113, [() => renderReadout(), () => renderMap()]);
						return __nsh_hv113;
					})();
				}
			}), _$component(BoxedSection, {
				flush: true,
				testID: "models-list",
				get children() {
					return [
						(() => {
							const __nsh_hv114 = _$element("view");
							_$prop(__nsh_hv114, "class", "flex-row items-center gap-3 border-b border-line-soft px-5 py-1");
							const __nsh_hv115 = _$element("text");
							_$prop(__nsh_hv115, "class", `${LABEL} min-w-0 flex-1`);
							_$prop(__nsh_hv115, "testID", "models-shown");
							_$insert(__nsh_hv115, () => library().rows.length === total() ? t("count", { count: total() }) : t("count_of", {
								count: library().rows.length,
								total: total()
							}));
							_$append(__nsh_hv114, __nsh_hv115);
							_$insert(__nsh_hv114, _$component(SortTabs, {
								get accessibilityLabel() {
									return t("sort");
								},
								get items() {
									return sortItems();
								},
								get value() {
									return sort();
								},
								onChange: (id) => sort.set(id),
								testID: "models-sort"
							}));
							return __nsh_hv114;
						})(),
						_$cond(() => pinnedShown(), () => (() => {
							const __nsh_hv116 = _$element("view");
							_$prop(__nsh_hv116, "class", "border-b border-line-soft px-2 py-1");
							_$insert(__nsh_hv116, () => renderRow(() => selected(), true));
							return __nsh_hv116;
						})()),
						_$cond(() => library().rows.length > 0, () => (() => {
							const __nsh_hv119 = _$element("view");
							_$prop(__nsh_hv119, "class", "px-2 py-1");
							_$prop(__nsh_hv119, "testID", "models-rows");
							_$insert(__nsh_hv119, _$each(() => library().rows, (model) => renderRow(model), (model) => model.id));
							return __nsh_hv119;
						})(), () => (() => {
							const __nsh_hv117 = _$element("view");
							_$prop(__nsh_hv117, "class", "px-5 py-8");
							const __nsh_hv118 = _$element("text");
							_$prop(__nsh_hv118, "class", "text-center text-sm text-(--text-sm) text-muted-foreground");
							_$prop(__nsh_hv118, "testID", "models-none");
							_$insert(__nsh_hv118, () => t("none"));
							_$append(__nsh_hv117, __nsh_hv118);
							return __nsh_hv117;
						})()),
						(() => {
							const __nsh_hv120 = _$element("view");
							_$prop(__nsh_hv120, "class", "flex-row flex-wrap items-center gap-x-4 gap-y-1 border-t border-line-soft px-5 py-2.5");
							_$prop(__nsh_hv120, "accessibilityElementsHidden", true);
							_$insert(__nsh_hv120, _$each(() => [
								{
									key: "input",
									label: t("input"),
									fill: "bg-primary"
								},
								{
									key: "cached",
									label: t("cached"),
									fill: "bg-blue-light"
								},
								{
									key: "output",
									label: t("output"),
									fill: "bg-blue-lighter"
								}
							], (item) => (() => {
								const __nsh_hv121 = _$element("view");
								_$prop(__nsh_hv121, "class", "flex-row items-center gap-1.5");
								const __nsh_hv122 = _$element("view");
								_$bindProp(__nsh_hv122, "class", () => `h-1.5 w-3.5 rounded-full ${item().fill}`);
								const __nsh_hv123 = _$element("text");
								_$prop(__nsh_hv123, "class", "text-xs text-(--text-xs) text-muted-foreground");
								_$insert(__nsh_hv123, () => item().label);
								_$append(__nsh_hv121, __nsh_hv122);
								_$append(__nsh_hv121, __nsh_hv123);
								return __nsh_hv121;
							})(), (item) => item.key));
							return __nsh_hv120;
						})()
					];
				}
			})])
		], () => _$component(BoxedSection, {
			padding: 32,
			get children() {
				return _$component(Empty, {
					get title() {
						return refreshing() ? t("empty_loading") : `${t("empty_title")} — ${t("empty_text")}`;
					},
					testID: "models-empty"
				});
			}
		}))]);
		_$append(__nsh_hv99, __nsh_hv100);
		_$append(__nsh_hv95, __nsh_hv96);
		_$append(__nsh_hv95, __nsh_hv99);
		return __nsh_hv95;
	})();
}
mount(ModelsCanvas);

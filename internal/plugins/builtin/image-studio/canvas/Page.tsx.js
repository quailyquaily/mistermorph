// precompiled:0.10.1:07bfc70f0dd0d0f7be26dad0372be73d191ca4988bc6037d3a8b341053c9fb49
import { element as _$element, append as _$append, insert as _$insert, prop as _$prop, bindProp as _$bindProp, component as _$component, cond as _$cond, each as _$each, template as _$template, clone as _$clone } from "nsh:rt";
const __nsh_ht0 = _$template([
	"text",
	{ class: "text-(--text-xs) text-primary-foreground" },
	"✓"
]);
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
const Button = __morphUI.Button;
const Card = __morphUI.Card;
const Empty = __morphUI.Empty;
const Input = __morphUI.Input;
const Tabs = __morphUI.Tabs;
const theme = __morphUI.theme;
import { batch, computed, host, locale, mount, signal, untracked, windowSize } from "nsh";
import { Button as Pressable } from "nsh/base";
;
const zh = locale().startsWith("zh");
const tr = (en, cn) => zh ? cn : en;
const MONO = "font-mono tabular-nums";
const LABEL = "font-mono text-(--text-11) uppercase leading-normal tracking-[0.6px] text-muted-foreground";
function formatBytes(bytes) {
	const n = Number(bytes) || 0;
	if (n >= 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(2)} MB`;
	if (n >= 1024) return `${Math.round(n / 1024)} KB`;
	return `${n} B`;
}
function formatTime(iso) {
	const s = String(iso || "").trim();
	const m = s.match(/^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2})/);
	return m ? `${m[1]} ${m[2]}` : s;
}
function ImageStudioCanvas() {
	const state = signal({});
	const inChat = signal(false);
	const busy = signal(false);
	const error = signal("");
	const autoLoaded = signal(false);
	const filter = signal("all");
	const query = signal("");
	const selectedId = signal("");
	const promptDraft = signal("");
	const post = (msg) => host.post("canvas.message", JSON.stringify(msg));
	function refresh() {
		if (busy()) return;
		batch(() => {
			busy.set(true);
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
			if (typeof msg.in_chat === "boolean") inChat.set(msg.in_chat);
			const next = msg.state && typeof msg.state === "object" ? msg.state : {};
			state.set(next);
			if (!untracked(autoLoaded) && next.status === undefined) {
				autoLoaded.set(true);
				refresh();
			}
		} else if (msg.type === "context") {
			if (typeof msg.in_chat === "boolean") inChat.set(msg.in_chat);
		} else if (msg.type === "action") {
			busy.set(false);
			if (!msg.ok && msg.error) {
				error.set(String(msg.error));
			} else if (msg.ok && msg.action && (msg.action === "generate_in_chat" || msg.action === "edit_in_chat")) {
				promptDraft.set("");
			}
		}
	});
	post({ type: "ready" });
	const items = computed(() => Array.isArray(state().items) ? state().items : []);
	const routeStatus = computed(() => state().status ?? {});
	const generatedCount = computed(() => items().filter((i) => i.source === "image_generate").length);
	const editedCount = computed(() => items().filter((i) => i.source === "image_edit").length);
	const visible = computed(() => {
		const q = query().trim().toLowerCase();
		return items().filter((item) => {
			if (filter() === "generate" && item.source !== "image_generate") return false;
			if (filter() === "edit" && item.source !== "image_edit") return false;
			if (!q) return true;
			return String(item.prompt || "").toLowerCase().includes(q) || String(item.revised_prompt || "").toLowerCase().includes(q) || String(item.path || "").toLowerCase().includes(q) || String(item.model || "").toLowerCase().includes(q) || String(item.id || "").toLowerCase().includes(q);
		});
	});
	const selected = computed(() => items().find((item) => item.id === selectedId()) ?? visible()[0]);
	const wide = () => windowSize().width > 860;
	function submitChatTask(mode) {
		const text = promptDraft().trim();
		if (!text || busy()) return;
		if (mode === "edit") {
			const target = selected();
			if (!target) return;
			busy.set(true);
			error.set("");
			post({
				action: "edit_in_chat",
				args: {
					prompt: text,
					input_path: target.path
				}
			});
			return;
		}
		busy.set(true);
		error.set("");
		post({
			action: "generate_in_chat",
			args: { prompt: text }
		});
	}
	return (() => {
		const __nsh_hv11 = _$element("scroll");
		_$prop(__nsh_hv11, "class", "flex-1 bg-background");
		_$prop(__nsh_hv11, "contentClass", "items-center px-4 pt-4");
		_$bindProp(__nsh_hv11, "contentStyle", () => ({ paddingBottom: 32 + (theme()?.bottomInset ?? 0) }));
		_$prop(__nsh_hv11, "testID", "image-studio-page");
		const __nsh_hv12 = _$element("view");
		_$prop(__nsh_hv12, "class", "w-full max-w-[1120px] gap-4");
		const __nsh_hv13 = _$element("view");
		_$prop(__nsh_hv13, "class", "flex-row flex-wrap items-center justify-between gap-3");
		const __nsh_hv14 = _$element("view");
		_$prop(__nsh_hv14, "class", "min-w-0 flex-1 gap-0.5");
		const __nsh_hv15 = _$element("text");
		_$prop(__nsh_hv15, "class", "text-(--text-lg) font-semibold text-foreground");
		_$insert(__nsh_hv15, () => tr("Image Studio", "图像工作室"));
		const __nsh_hv16 = _$element("text");
		_$prop(__nsh_hv16, "class", "text-(--text-xs) text-muted-foreground");
		_$prop(__nsh_hv16, "testID", "image-studio-route");
		_$insert(__nsh_hv16, () => routeStatus().configured ? `${routeStatus().provider || "llm"} / ${routeStatus().model || ""}${routeStatus().profile ? ` (${tr("profile", "配置")}: ${routeStatus().profile})` : ""}` : tr("No image model configured — set the Image route in Settings › Models", "尚未配置图像模型 — 请在 设置 › 模型路由 中指定 Image 路由"));
		_$append(__nsh_hv14, __nsh_hv15);
		_$append(__nsh_hv14, __nsh_hv16);
		const __nsh_hv17 = _$element("view");
		_$prop(__nsh_hv17, "class", "flex-row items-center gap-2");
		_$insert(__nsh_hv17, [_$component(Button, {
			variant: "outlined",
			get label() {
				return busy() ? tr("Refreshing…", "刷新中…") : tr("Refresh", "刷新");
			},
			get disabled() {
				return busy();
			},
			onPress: refresh,
			testID: "image-studio-refresh"
		}), _$cond(() => items().length > 0, () => _$component(Button, {
			variant: "plain",
			get label() {
				return tr("Clear List", "清空记录");
			},
			get disabled() {
				return busy();
			},
			onPress: () => {
				busy.set(true);
				post({
					action: "clear_history",
					args: {}
				});
			},
			testID: "image-studio-clear"
		}))]);
		_$append(__nsh_hv13, __nsh_hv14);
		_$append(__nsh_hv13, __nsh_hv17);
		const __nsh_hv21 = _$element("view");
		_$prop(__nsh_hv21, "class", "flex-row flex-wrap items-center gap-3");
		_$insert(__nsh_hv21, [_$component(Tabs, {
			get items() {
				return [
					{
						id: "all",
						label: `${tr("All", "全部")} · ${items().length}`
					},
					{
						id: "generate",
						label: `${tr("Generated", "生成")} · ${generatedCount()}`
					},
					{
						id: "edit",
						label: `${tr("Edited", "改图")} · ${editedCount()}`
					}
				];
			},
			get value() {
				return filter();
			},
			onChange: (id) => filter.set(id),
			testID: "image-studio-filter"
		}), _$component(Input, {
			class: "min-w-[200px] flex-1",
			get value() {
				return query();
			},
			get placeholder() {
				return tr("Search prompt, path, or model…", "搜索提示词、文件路径或模型…");
			},
			onChange: ({ value }) => query.set(value),
			testID: "image-studio-search"
		})]);
		_$append(__nsh_hv12, __nsh_hv13);
		_$append(__nsh_hv12, __nsh_hv21);
		_$insert(__nsh_hv12, [_$cond(() => !!error(), () => _$component(Card, {
			class: "border-danger/40 bg-close p-3",
			get children() {
				return (() => {
					const __nsh_hv18 = _$element("text");
					_$prop(__nsh_hv18, "class", "text-(--text-xs) text-danger");
					_$prop(__nsh_hv18, "testID", "image-studio-error");
					_$insert(__nsh_hv18, () => error());
					return __nsh_hv18;
				})();
			}
		})), _$cond(() => inChat(), () => _$component(Card, {
			class: "gap-3 p-4",
			testID: "image-studio-composer",
			get children() {
				return [(() => {
					const __nsh_hv19 = _$element("text");
					_$prop(__nsh_hv19, "class", LABEL);
					_$insert(__nsh_hv19, () => tr("Quick Studio Prompt", "在当前对话发起生成 / 改图"));
					return __nsh_hv19;
				})(), (() => {
					const __nsh_hv20 = _$element("view");
					_$prop(__nsh_hv20, "class", "flex-row flex-wrap items-center gap-2");
					_$insert(__nsh_hv20, [
						_$component(Input, {
							class: "min-w-[220px] flex-1",
							get value() {
								return promptDraft();
							},
							get placeholder() {
								return tr("Describe an image to generate or an edit to apply…", "输入画面描述或针对选中图片的修改指令…");
							},
							get readonly() {
								return busy();
							},
							onChange: ({ value }) => promptDraft.set(value),
							testID: "image-studio-prompt"
						}),
						_$component(Button, {
							variant: "primary",
							get label() {
								return tr("Generate", "生成新图");
							},
							get disabled() {
								return !promptDraft().trim() || busy();
							},
							onPress: () => submitChatTask("generate"),
							testID: "image-studio-generate-btn"
						}),
						_$cond(() => !!selected(), () => _$component(Button, {
							variant: "outlined",
							get label() {
								return tr("Edit Selected", "基于选中改图");
							},
							get disabled() {
								return !promptDraft().trim() || busy();
							},
							onPress: () => submitChatTask("edit"),
							testID: "image-studio-edit-btn"
						}))
					]);
					return __nsh_hv20;
				})()];
			}
		}))], __nsh_hv21);
		_$insert(__nsh_hv12, _$cond(() => visible().length > 0, () => (() => {
			const __nsh_hv22 = _$element("view");
			_$bindProp(__nsh_hv22, "class", () => wide() ? "flex-row items-start gap-4" : "gap-4");
			const __nsh_hv23 = _$element("view");
			_$prop(__nsh_hv23, "class", "min-w-0 flex-1 gap-2.5");
			_$prop(__nsh_hv23, "testID", "image-studio-list");
			_$insert(__nsh_hv23, _$each(() => visible(), (item) => {
				const active = () => item().id === selected()?.id;
				const isEdit = () => item().source === "image_edit";
				return _$component(Pressable, {
					onPress: () => selectedId.set(item().id),
					get testID() {
						return `image-studio-item-${item().id}`;
					},
					get class() {
						return `gap-2 rounded-xl border p-3.5 ${active() ? "border-line bg-selection" : "border-line-faint bg-card hover:bg-hover-soft"}`;
					},
					get children() {
						return [
							(() => {
								const __nsh_hv24 = _$element("view");
								_$prop(__nsh_hv24, "class", "flex-row flex-wrap items-center justify-between gap-2");
								const __nsh_hv25 = _$element("view");
								_$prop(__nsh_hv25, "class", "flex-row items-center gap-2");
								const __nsh_hv26 = _$element("view");
								_$bindProp(__nsh_hv26, "class", () => `rounded-full px-2 py-0.5 ${isEdit() ? "bg-warn-soft" : "bg-primary/14"}`);
								const __nsh_hv27 = _$element("text");
								_$bindProp(__nsh_hv27, "class", () => `font-mono text-(--text-11) font-medium ${isEdit() ? "text-warn" : "text-primary"}`);
								_$insert(__nsh_hv27, () => isEdit() ? tr("EDIT", "改图") : tr("GEN", "生成"));
								_$append(__nsh_hv26, __nsh_hv27);
								const __nsh_hv28 = _$element("text");
								_$prop(__nsh_hv28, "class", `${MONO} text-(--text-xs) text-muted-foreground`);
								_$insert(__nsh_hv28, () => item().id);
								_$append(__nsh_hv25, __nsh_hv26);
								_$append(__nsh_hv25, __nsh_hv28);
								const __nsh_hv29 = _$element("text");
								_$prop(__nsh_hv29, "class", `${MONO} text-(--text-11) text-muted-foreground`);
								_$insert(__nsh_hv29, () => formatTime(item().created_at));
								_$append(__nsh_hv24, __nsh_hv25);
								_$append(__nsh_hv24, __nsh_hv29);
								return __nsh_hv24;
							})(),
							_$cond(() => !!item().prompt, () => (() => {
								const __nsh_hv30 = _$element("text");
								_$prop(__nsh_hv30, "class", "text-(--text-sm) font-medium text-foreground");
								_$insert(__nsh_hv30, () => item().prompt);
								return __nsh_hv30;
							})()),
							(() => {
								const __nsh_hv31 = _$element("view");
								_$prop(__nsh_hv31, "class", "flex-row flex-wrap items-center gap-x-3 gap-y-1");
								const __nsh_hv32 = _$element("text");
								_$prop(__nsh_hv32, "class", `${MONO} truncate text-(--text-xs) text-subtle`);
								_$insert(__nsh_hv32, () => item().path);
								const __nsh_hv33 = _$element("text");
								_$prop(__nsh_hv33, "class", `${MONO} text-(--text-11) text-muted-foreground`);
								_$insert(__nsh_hv33, () => `${formatBytes(item().bytes)} · ${item().model || item().mime_type}`);
								_$append(__nsh_hv31, __nsh_hv32);
								_$append(__nsh_hv31, __nsh_hv33);
								return __nsh_hv31;
							})()
						];
					}
				});
			}, (item) => item.id));
			_$append(__nsh_hv22, __nsh_hv23);
			_$insert(__nsh_hv22, _$cond(() => !!selected(), () => _$component(Card, {
				class: "gap-3.5 p-4",
				get style() {
					return wide() ? { width: 360 } : undefined;
				},
				testID: "image-studio-detail",
				get children() {
					return [
						(() => {
							const __nsh_hv34 = _$element("view");
							_$prop(__nsh_hv34, "class", "gap-1");
							const __nsh_hv35 = _$element("text");
							_$prop(__nsh_hv35, "class", LABEL);
							_$insert(__nsh_hv35, () => tr("Selected Image", "图片详情与谱系"));
							const __nsh_hv36 = _$element("view");
							_$prop(__nsh_hv36, "selectable", true);
							const __nsh_hv37 = _$element("text");
							_$prop(__nsh_hv37, "class", `${MONO} text-(--text-sm) font-semibold text-foreground`);
							_$prop(__nsh_hv37, "testID", "image-studio-detail-id");
							_$insert(__nsh_hv37, () => selected().id);
							_$append(__nsh_hv36, __nsh_hv37);
							_$append(__nsh_hv34, __nsh_hv35);
							_$append(__nsh_hv34, __nsh_hv36);
							return __nsh_hv34;
						})(),
						(() => {
							const __nsh_hv38 = _$element("view");
							_$prop(__nsh_hv38, "class", "gap-1");
							const __nsh_hv39 = _$element("text");
							_$prop(__nsh_hv39, "class", LABEL);
							_$insert(__nsh_hv39, () => tr("Local Path", "保存路径"));
							const __nsh_hv40 = _$element("view");
							_$prop(__nsh_hv40, "selectable", true);
							_$prop(__nsh_hv40, "class", "rounded-lg border border-line-soft bg-segment p-2");
							const __nsh_hv41 = _$element("text");
							_$prop(__nsh_hv41, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$prop(__nsh_hv41, "testID", "image-studio-detail-path");
							_$insert(__nsh_hv41, () => selected().path);
							_$append(__nsh_hv40, __nsh_hv41);
							_$append(__nsh_hv38, __nsh_hv39);
							_$append(__nsh_hv38, __nsh_hv40);
							return __nsh_hv38;
						})(),
						_$cond(() => Array.isArray(selected().parent_ids) && selected().parent_ids.length > 0, () => (() => {
							const __nsh_hv42 = _$element("view");
							_$prop(__nsh_hv42, "class", "gap-1");
							const __nsh_hv43 = _$element("text");
							_$prop(__nsh_hv43, "class", LABEL);
							_$insert(__nsh_hv43, () => tr("Edited From (Parent)", "父级原图 ID"));
							const __nsh_hv44 = _$element("text");
							_$prop(__nsh_hv44, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$prop(__nsh_hv44, "testID", "image-studio-detail-parent");
							_$insert(__nsh_hv44, () => selected().parent_ids.join(", "));
							_$append(__nsh_hv42, __nsh_hv43);
							_$append(__nsh_hv42, __nsh_hv44);
							return __nsh_hv42;
						})()),
						_$cond(() => !!selected().prompt, () => (() => {
							const __nsh_hv45 = _$element("view");
							_$prop(__nsh_hv45, "class", "gap-1");
							const __nsh_hv46 = _$element("text");
							_$prop(__nsh_hv46, "class", LABEL);
							_$insert(__nsh_hv46, () => tr("Prompt", "输入提示词"));
							const __nsh_hv47 = _$element("view");
							_$prop(__nsh_hv47, "selectable", true);
							const __nsh_hv48 = _$element("text");
							_$prop(__nsh_hv48, "class", "text-(--text-xs) text-foreground");
							_$insert(__nsh_hv48, () => selected().prompt);
							_$append(__nsh_hv47, __nsh_hv48);
							_$append(__nsh_hv45, __nsh_hv46);
							_$append(__nsh_hv45, __nsh_hv47);
							return __nsh_hv45;
						})()),
						_$cond(() => !!selected().revised_prompt, () => (() => {
							const __nsh_hv49 = _$element("view");
							_$prop(__nsh_hv49, "class", "gap-1");
							const __nsh_hv50 = _$element("text");
							_$prop(__nsh_hv50, "class", LABEL);
							_$insert(__nsh_hv50, () => tr("Model Revised Prompt", "模型改写提示词"));
							const __nsh_hv51 = _$element("view");
							_$prop(__nsh_hv51, "selectable", true);
							const __nsh_hv52 = _$element("text");
							_$prop(__nsh_hv52, "class", "text-(--text-xs) text-muted-foreground");
							_$insert(__nsh_hv52, () => selected().revised_prompt);
							_$append(__nsh_hv51, __nsh_hv52);
							_$append(__nsh_hv49, __nsh_hv50);
							_$append(__nsh_hv49, __nsh_hv51);
							return __nsh_hv49;
						})()),
						(() => {
							const __nsh_hv53 = _$element("view");
							_$prop(__nsh_hv53, "class", "flex-row flex-wrap gap-4 border-t border-line-soft pt-3");
							const __nsh_hv54 = _$element("view");
							_$prop(__nsh_hv54, "class", "flex-1 gap-0.5");
							const __nsh_hv55 = _$element("text");
							_$prop(__nsh_hv55, "class", LABEL);
							_$insert(__nsh_hv55, () => tr("Model", "模型"));
							const __nsh_hv56 = _$element("text");
							_$prop(__nsh_hv56, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$insert(__nsh_hv56, () => selected().model ? `${selected().provider || ""}/${selected().model}` : "—");
							_$append(__nsh_hv54, __nsh_hv55);
							_$append(__nsh_hv54, __nsh_hv56);
							const __nsh_hv57 = _$element("view");
							_$prop(__nsh_hv57, "class", "flex-1 gap-0.5");
							const __nsh_hv58 = _$element("text");
							_$prop(__nsh_hv58, "class", LABEL);
							_$insert(__nsh_hv58, () => tr("Format & Size", "格式与大小"));
							const __nsh_hv59 = _$element("text");
							_$prop(__nsh_hv59, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$insert(__nsh_hv59, () => `${selected().mime_type} · ${formatBytes(selected().bytes)}`);
							_$append(__nsh_hv57, __nsh_hv58);
							_$append(__nsh_hv57, __nsh_hv59);
							_$append(__nsh_hv53, __nsh_hv54);
							_$append(__nsh_hv53, __nsh_hv57);
							return __nsh_hv53;
						})()
					];
				}
			})));
			return __nsh_hv22;
		})(), () => _$component(Card, {
			class: "items-center justify-center p-10",
			get children() {
				return _$component(Empty, {
					get title() {
						return items().length === 0 ? tr("No generated or edited images yet", "暂无生成或改图记录") : tr("No images match your filter", "没有符合筛选条件的图片记录");
					},
					testID: "image-studio-empty"
				});
			}
		})));
		_$append(__nsh_hv11, __nsh_hv12);
		return __nsh_hv11;
	})();
}
mount(ImageStudioCanvas);

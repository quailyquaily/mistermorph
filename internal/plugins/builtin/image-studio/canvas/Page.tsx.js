// precompiled:0.10.1:9fa74ddb7c4470d49cbc9239cd0e2cb2051b91f965360fb978150d49207771dc
import { element as _$element, append as _$append, insert as _$insert, prop as _$prop, bindProp as _$bindProp, component as _$component, cond as _$cond, each as _$each, template as _$template, clone as _$clone } from "nsh:rt";
const __nsh_ht0 = _$template([
	"text",
	{ class: "text-(--text-xs) text-primary-foreground" },
	"✓"
]);
const __nsh_ht1 = _$template([
	"text",
	{ class: "text-(--text-sm) font-medium text-muted-foreground" },
	"×"
]);
const __nsh_ht2 = _$template([
	"text",
	{ class: "text-(--text-xs) text-danger" },
	"×"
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
		__morphSetTheme({ cssVars: next.cssVars });
		__morphSetScheme(next.scheme);
		appearance.set(next);
	});
	function token(name) {
		const current = appearance();
		return current?.cssVars[current.scheme]?.[name] ?? current?.cssVars.theme[name];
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
const Progress = __morphUI.Progress;
const Tabs = __morphUI.Tabs;
import { batch, computed, effect, host, locale, mount, signal, untracked, windowSize } from "nsh";
import { Button as Pressable, Collapsible } from "nsh/base";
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
function formatFormatLabel(mimeType) {
	const norm = String(mimeType || "").trim().toLowerCase();
	if (norm === "image/png") return "PNG";
	if (norm === "image/jpeg" || norm === "image/jpg") return "JPEG";
	if (norm === "image/webp") return "WEBP";
	const slash = norm.indexOf("/");
	return slash >= 0 ? norm.slice(slash + 1).toUpperCase() : norm.toUpperCase() || "IMAGE";
}
function snippet(text, max = 56) {
	const clean = String(text || "").replace(/\s+/g, " ").trim();
	if (!clean) return "";
	return clean.length > max ? `${clean.slice(0, max - 1)}…` : clean;
}
function needsInitialRefresh(next) {
	if (next.status === undefined) return true;
	const list = Array.isArray(next.items) ? next.items : [];
	const nonMissing = list.filter((item) => !item.missing);
	if (nonMissing.length === 0) return false;
	// Pre-upgrade state.json records contain raw gallery metadata without projected thumbnails or dimensions.
	return !nonMissing.some((item) => Boolean(item.thumbnail_data_url) || Boolean(item.preview_data_url) || Boolean(item.width) || Boolean(item.height));
}
function ImageStudioCanvas() {
	const state = signal({});
	const declaredActions = signal([]);
	const refreshing = signal(false);
	const clearing = signal(false);
	const submitting = signal("");
	const error = signal("");
	const autoLoaded = signal(false);
	const filter = signal("all");
	const query = signal("");
	const selectedId = signal("");
	const editSourceId = signal("");
	const promptDraft = signal("");
	const revisedOpen = signal(false);
	const pathOpen = signal(false);
	let selectNewestOnState = false;
	let awaitingRefreshState = false;
	let lastAppliedStateSelection = "";
	let inFlightPreviewTargetId = "";
	const previewSettled = signal(0);
	const unpreviewableIds = new Set();
	const post = (msg) => host.post("canvas.message", JSON.stringify(msg));
	function refresh() {
		if (refreshing() || submitting()) return;
		unpreviewableIds.clear();
		inFlightPreviewTargetId = "";
		awaitingRefreshState = true;
		batch(() => {
			refreshing.set(true);
			error.set("");
			previewSettled.set(untracked(previewSettled) + 1);
		});
		const currentSel = untracked(selectedId);
		post({
			action: "refresh",
			args: currentSel ? { selected_id: currentSel } : {}
		});
	}
	function applyState(next) {
		awaitingRefreshState = false;
		const nextItems = Array.isArray(next.items) ? next.items : [];
		for (const item of nextItems) {
			if (item.preview_data_url) {
				unpreviewableIds.delete(item.id);
			}
		}
		let settledPreview = false;
		if (inFlightPreviewTargetId) {
			const targetId = inFlightPreviewTargetId;
			const expectedTargetId = next.preview_id === "first" && nextItems.length > 0 ? nextItems[0].id : String(next.preview_id || "");
			if (!expectedTargetId || expectedTargetId === targetId) {
				const target = nextItems.find((item) => item.id === targetId);
				if (target && !target.missing && !target.preview_data_url) {
					unpreviewableIds.add(targetId);
				}
				inFlightPreviewTargetId = "";
				settledPreview = true;
			}
		}
		batch(() => {
			state.set(next);
			if (settledPreview) {
				previewSettled.set(untracked(previewSettled) + 1);
			}
			const currentEditId = untracked(editSourceId);
			if (currentEditId && !nextItems.some((item) => item.id === currentEditId)) {
				editSourceId.set("");
			}
			if (next.selected_id && next.selected_id !== lastAppliedStateSelection) {
				lastAppliedStateSelection = next.selected_id;
				if (nextItems.some((item) => item.id === next.selected_id)) {
					selectedId.set(next.selected_id);
					selectNewestOnState = false;
				}
			} else if (selectNewestOnState && nextItems.length > 0) {
				selectedId.set(nextItems[0].id);
				selectNewestOnState = false;
			}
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
			if (msg.type === "init" && Array.isArray(msg.actions)) {
				declaredActions.set(msg.actions.map((a) => String(a)));
			}
			const next = msg.state && typeof msg.state === "object" ? msg.state : {};
			const shouldAutoRefresh = !untracked(autoLoaded) && needsInitialRefresh(next);
			if (msg.type === "init" || shouldAutoRefresh) {
				autoLoaded.set(true);
			}
			if (shouldAutoRefresh) {
				batch(() => {
					applyState(next);
					refresh();
				});
			} else {
				applyState(next);
			}
		} else if (msg.type === "action") {
			const act = String(msg.action || "");
			if (act === "refresh") {
				if (!msg.ok) {
					awaitingRefreshState = false;
				}
				refreshing.set(false);
			} else if (act === "preview") {
				if (!msg.ok && inFlightPreviewTargetId) {
					if (msg.code !== "busy") {
						unpreviewableIds.add(inFlightPreviewTargetId);
					}
					inFlightPreviewTargetId = "";
					previewSettled.set(untracked(previewSettled) + 1);
				}
			} else if (act === "clear_history") {
				clearing.set(false);
				if (msg.ok) {
					unpreviewableIds.clear();
					inFlightPreviewTargetId = "";
					batch(() => {
						selectedId.set("");
						editSourceId.set("");
						previewSettled.set(untracked(previewSettled) + 1);
					});
				}
			} else if (act === "generate" || act === "edit") {
				submitting.set("");
				if (msg.ok) {
					selectNewestOnState = true;
					batch(() => {
						promptDraft.set("");
						editSourceId.set("");
						error.set("");
						revisedOpen.set(false);
						pathOpen.set(false);
						if (untracked(filter) !== "all") filter.set("all");
						if (untracked(query)) query.set("");
					});
				}
			}
			if (!msg.ok && msg.code !== "cancelled" && act !== "preview") {
				selectNewestOnState = false;
				error.set(String(msg.error || msg.code || tr("Image operation failed.", "图像操作失败。")));
			}
		}
	});
	post({ type: "ready" });
	const items = computed(() => Array.isArray(state().items) ? state().items : []);
	const routeStatus = computed(() => state().status ?? {});
	const routeError = computed(() => String(routeStatus().error || "").trim());
	const configured = computed(() => routeStatus().configured === true);
	const busy = computed(() => !!submitting() || refreshing() || clearing());
	const generatedCount = computed(() => items().filter((i) => i.source === "image_generate").length);
	const editedCount = computed(() => items().filter((i) => i.source === "image_edit").length);
	const visible = computed(() => {
		const q = query().trim().toLowerCase();
		return items().filter((item) => {
			if (filter() === "generate" && item.source !== "image_generate") return false;
			if (filter() === "edit" && item.source !== "image_edit") return false;
			if (!q) return true;
			return String(item.prompt || "").toLowerCase().includes(q) || String(item.revised_prompt || "").toLowerCase().includes(q) || String(item.model || "").toLowerCase().includes(q) || String(item.provider || "").toLowerCase().includes(q) || String(item.path || "").toLowerCase().includes(q) || String(item.id || "").toLowerCase().includes(q);
		});
	});
	const selected = computed(() => {
		const id = selectedId();
		if (id) {
			const inVisible = visible().find((item) => item.id === id);
			if (inVisible) return inVisible;
			const inAll = items().find((item) => item.id === id);
			if (inAll && !query().trim() && filter() === "all") return inAll;
		}
		return visible()[0];
	});
	// Explicit Edit mode source: only set when the user chooses "Edit this image", never implicitly defaulted.
	const editSource = computed(() => {
		const id = editSourceId();
		if (!id) return undefined;
		return items().find((item) => item.id === id);
	});
	const isEditMode = computed(() => !!editSource());
	const parentItem = computed(() => {
		const sel = selected();
		const pid = sel?.parent_ids?.[0];
		if (!pid) return undefined;
		return items().find((item) => item.id === pid);
	});
	const hasDistinctRevisedPrompt = computed(() => {
		const sel = selected();
		if (!sel) return false;
		const rev = String(sel.revised_prompt || "").trim();
		if (!rev) return false;
		return rev !== String(sel.prompt || "").trim();
	});
	const canSubmit = computed(() => {
		if (!configured() || !!submitting()) return false;
		if (!promptDraft().trim()) return false;
		const src = editSource();
		if (src && src.missing) return false;
		return true;
	});
	// Upgrade the selected gallery item to a crisp on-demand 1024px preview when needed
	// (including items past the thumbnail budget or re-selected after another preview replaced theirs).
	effect(() => {
		void previewSettled();
		const sel = selected();
		const currentSubmitting = submitting();
		const currentRefreshing = refreshing();
		const currentClearing = clearing();
		const actions = declaredActions();
		if (!sel || currentSubmitting || currentRefreshing || currentClearing) return;
		if (awaitingRefreshState || selectNewestOnState || inFlightPreviewTargetId) return;
		if (sel.missing || sel.preview_data_url) return;
		if (actions.length > 0 && !actions.includes("preview")) return;
		if (unpreviewableIds.has(sel.id)) return;
		inFlightPreviewTargetId = sel.id;
		post({
			action: "preview",
			args: { id: sel.id }
		});
	});
	const wide = () => windowSize().width > 860;
	function selectItem(id) {
		batch(() => {
			selectedId.set(id);
			revisedOpen.set(false);
			pathOpen.set(false);
		});
	}
	function startEditingItem(item) {
		if (item.missing || submitting()) return;
		batch(() => {
			selectedId.set(item.id);
			editSourceId.set(item.id);
			error.set("");
		});
	}
	function clearEditSource() {
		if (submitting()) return;
		batch(() => {
			editSourceId.set("");
			error.set("");
		});
	}
	function reusePrompt(item) {
		if (!item.prompt || submitting()) return;
		batch(() => {
			promptDraft.set(item.prompt);
			error.set("");
		});
	}
	function jumpToParent(parent) {
		batch(() => {
			if (filter() !== "all") filter.set("all");
			if (query().trim()) query.set("");
			selectedId.set(parent.id);
			revisedOpen.set(false);
			pathOpen.set(false);
		});
	}
	function submitComposer() {
		const text = promptDraft().trim();
		if (!text || submitting()) return;
		if (!configured()) {
			error.set(routeError() || tr("No image model configured — set the Image route in Settings › Models.", "尚未配置图像模型 — 请在 设置 › 模型 中配置 Image 路由。"));
			return;
		}
		const source = editSource();
		if (source) {
			if (source.missing) {
				error.set(tr("The selected source image file was removed from disk.", "所选原图文件已从磁盘移除，无法继续编辑。"));
				return;
			}
			batch(() => {
				submitting.set("edit");
				error.set("");
			});
			selectNewestOnState = true;
			post({
				action: "edit",
				args: {
					prompt: text,
					input_path: source.path
				}
			});
			return;
		}
		batch(() => {
			submitting.set("generate");
			error.set("");
		});
		selectNewestOnState = true;
		post({
			action: "generate",
			args: { prompt: text }
		});
	}
	const submitLabel = computed(() => {
		if (submitting() === "edit") return tr("Editing…", "正在改图…");
		if (submitting() === "generate") return tr("Generating…", "正在生成…");
		if (isEditMode()) return tr("Edit Image", "生成改图");
		return tr("Generate", "生成图片");
	});
	const routeSummary = computed(() => {
		const st = routeStatus();
		if (!st.configured) {
			return routeError() || tr("No image model configured — set the Image route in Settings › Models", "尚未配置图像模型 — 请在 设置 › 模型 中配置 Image 路由");
		}
		const base = [st.provider || "llm", st.model || ""].filter(Boolean).join(" / ");
		return st.profile ? `${base} (${tr("profile", "配置")}: ${st.profile})` : base;
	});
	return (() => {
		const __nsh_hv11 = _$element("scroll");
		_$prop(__nsh_hv11, "class", "flex-1 bg-background");
		_$prop(__nsh_hv11, "contentClass", "items-center p-4 pb-8");
		_$prop(__nsh_hv11, "testID", "image-studio-page");
		const __nsh_hv12 = _$element("view");
		_$prop(__nsh_hv12, "class", "w-full max-w-[1160px] gap-4");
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
		_$insert(__nsh_hv16, () => routeSummary());
		_$append(__nsh_hv14, __nsh_hv15);
		_$append(__nsh_hv14, __nsh_hv16);
		const __nsh_hv17 = _$element("view");
		_$prop(__nsh_hv17, "class", "flex-row items-center gap-2");
		_$insert(__nsh_hv17, [_$component(Button, {
			variant: "outlined",
			get label() {
				return refreshing() ? tr("Refreshing…", "刷新中…") : tr("Refresh", "刷新");
			},
			get disabled() {
				return busy();
			},
			onPress: refresh,
			testID: "image-studio-refresh"
		}), _$cond(() => items().length > 0, () => _$component(Button, {
			variant: "plain",
			get label() {
				return tr("Clear List", "清空画廊");
			},
			get disabled() {
				return busy();
			},
			onPress: () => {
				clearing.set(true);
				error.set("");
				post({
					action: "clear_history",
					args: {}
				});
			},
			testID: "image-studio-clear"
		}))]);
		_$append(__nsh_hv13, __nsh_hv14);
		_$append(__nsh_hv13, __nsh_hv17);
		const __nsh_hv38 = _$element("view");
		_$prop(__nsh_hv38, "class", "flex-row flex-wrap items-center gap-3");
		_$insert(__nsh_hv38, [_$component(Tabs, {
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
				return tr("Search prompts or models…", "搜索提示词或模型…");
			},
			onChange: ({ value }) => query.set(value),
			testID: "image-studio-search"
		})]);
		_$append(__nsh_hv12, __nsh_hv13);
		_$append(__nsh_hv12, __nsh_hv38);
		_$insert(__nsh_hv12, _$component(Card, {
			class: "gap-3 p-4",
			testID: "image-studio-composer",
			get children() {
				return [
					(() => {
						const __nsh_hv18 = _$element("view");
						_$prop(__nsh_hv18, "class", "flex-row flex-wrap items-center justify-between gap-2");
						const __nsh_hv19 = _$element("view");
						_$prop(__nsh_hv19, "class", "flex-row items-center gap-2");
						const __nsh_hv20 = _$element("view");
						_$bindProp(__nsh_hv20, "class", () => `rounded-full px-2.5 py-0.5 ${isEditMode() ? "bg-warn-soft" : "bg-primary/14"}`);
						_$prop(__nsh_hv20, "testID", "image-studio-mode");
						const __nsh_hv21 = _$element("text");
						_$bindProp(__nsh_hv21, "class", () => `font-mono text-(--text-11) font-medium ${isEditMode() ? "text-warn" : "text-primary"}`);
						_$insert(__nsh_hv21, () => isEditMode() ? tr("Edit Image", "编辑图片") : tr("New Image", "生成新图"));
						_$append(__nsh_hv20, __nsh_hv21);
						const __nsh_hv22 = _$element("text");
						_$prop(__nsh_hv22, "class", "text-(--text-xs) text-muted-foreground");
						_$insert(__nsh_hv22, () => isEditMode() ? tr("Describe changes to apply to the chosen source image", "描述要对下方所选原图进行的修改") : tr("Create a new image directly in your studio gallery", "输入画面描述，直接生成新图片到画廊"));
						_$append(__nsh_hv19, __nsh_hv20);
						_$append(__nsh_hv19, __nsh_hv22);
						_$append(__nsh_hv18, __nsh_hv19);
						return __nsh_hv18;
					})(),
					((__nsh_hw) => _$cond(__nsh_hw, () => {
						let __nsh_hl;
						return ((source) => (() => {
							const __nsh_hv23 = _$element("view");
							_$prop(__nsh_hv23, "class", "flex-row items-center justify-between gap-2.5 rounded-xl border border-line bg-selection p-2");
							_$prop(__nsh_hv23, "testID", "image-studio-edit-source");
							const __nsh_hv24 = _$element("view");
							_$prop(__nsh_hv24, "class", "min-w-0 flex-1 flex-row items-center gap-2.5");
							const __nsh_hv25 = _$element("view");
							_$prop(__nsh_hv25, "class", "size-9 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-line-faint bg-muted");
							_$insert(__nsh_hv25, _$cond(() => !source().missing && !!source().thumbnail_data_url, () => (() => {
								const __nsh_hv27 = _$element("image");
								_$prop(__nsh_hv27, "class", "size-9 overflow-hidden");
								_$prop(__nsh_hv27, "style", { objectFit: "cover" });
								_$bindProp(__nsh_hv27, "src", () => source().thumbnail_data_url);
								_$bindProp(__nsh_hv27, "accessibilityLabel", () => source().prompt || source().id);
								_$prop(__nsh_hv27, "testID", "image-studio-edit-source-thumb");
								return __nsh_hv27;
							})(), () => (() => {
								const __nsh_hv26 = _$element("text");
								_$prop(__nsh_hv26, "class", "font-mono text-(--text-11) text-muted-foreground");
								_$insert(__nsh_hv26, () => source().missing ? "!" : formatFormatLabel(source().mime_type));
								return __nsh_hv26;
							})()));
							const __nsh_hv28 = _$element("view");
							_$prop(__nsh_hv28, "class", "min-w-0 flex-1 gap-0.5");
							const __nsh_hv29 = _$element("text");
							_$prop(__nsh_hv29, "class", LABEL);
							_$insert(__nsh_hv29, () => tr("Editing Source", "正在基于此图编辑"));
							const __nsh_hv30 = _$element("text");
							_$prop(__nsh_hv30, "class", "truncate text-(--text-xs) font-medium text-foreground");
							_$insert(__nsh_hv30, () => snippet(source().prompt, 72) || source().id);
							_$append(__nsh_hv28, __nsh_hv29);
							_$append(__nsh_hv28, __nsh_hv30);
							_$append(__nsh_hv24, __nsh_hv25);
							_$append(__nsh_hv24, __nsh_hv28);
							_$append(__nsh_hv23, __nsh_hv24);
							_$insert(__nsh_hv23, _$component(Pressable, {
								onPress: clearEditSource,
								get disabled() {
									return !!submitting();
								},
								get accessibilityLabel() {
									return tr("Clear source image and return to New Image", "取消原图并切回生成新图");
								},
								testID: "image-studio-edit-source-clear",
								class: "size-7 shrink-0 items-center justify-center rounded-full border border-line-soft bg-card hover:bg-hover disabled:opacity-50",
								get children() {
									return _$clone(__nsh_ht1);
								}
							}));
							return __nsh_hv23;
						})())(() => {
							const __nsh_hx = __nsh_hw();
							return __nsh_hx ? __nsh_hl = __nsh_hx : __nsh_hl;
						});
					}))(() => editSource()),
					(() => {
						const __nsh_hv31 = _$element("view");
						_$prop(__nsh_hv31, "class", "flex-row flex-wrap items-center gap-2");
						_$insert(__nsh_hv31, [_$component(Input, {
							class: "min-w-[220px] flex-1",
							get value() {
								return promptDraft();
							},
							get placeholder() {
								return isEditMode() ? tr("Describe how to edit this image (e.g. add warm sunset light)…", "输入修改指令（例如：将天空改为温暖的日落晚霞）…") : tr("Describe an image to generate (e.g. minimalist watercolor mountain cabin)…", "描述你想生成的画面（例如：水彩风格的雪山木屋与晨雾）…");
							},
							get readonly() {
								return !!submitting();
							},
							onChange: ({ value }) => promptDraft.set(value),
							onSubmit: submitComposer,
							submitBehavior: "submit",
							testID: "image-studio-prompt"
						}), _$component(Button, {
							variant: "primary",
							get label() {
								return submitLabel();
							},
							get disabled() {
								return !canSubmit();
							},
							onPress: submitComposer,
							testID: "image-studio-submit"
						})]);
						return __nsh_hv31;
					})(),
					_$cond(() => !configured() && !refreshing(), () => (() => {
						const __nsh_hv32 = _$element("view");
						_$bindProp(__nsh_hv32, "class", () => `rounded-lg border px-3 py-2 ${routeError() ? "border-danger/40 bg-close" : "border-line-soft bg-muted"}`);
						_$prop(__nsh_hv32, "testID", "image-studio-unconfigured");
						const __nsh_hv33 = _$element("text");
						_$bindProp(__nsh_hv33, "class", () => `text-(--text-xs) ${routeError() ? "text-danger" : "text-muted-foreground"}`);
						_$insert(__nsh_hv33, () => routeError() || tr("Set the Image route in Settings › Models to enable image generation and editing.", "请先前往 设置 › 模型 配置 Image 图像路由，即可启用生成与改图。"));
						_$append(__nsh_hv32, __nsh_hv33);
						return __nsh_hv32;
					})()),
					_$cond(() => !!submitting(), () => (() => {
						const __nsh_hv34 = _$element("view");
						_$prop(__nsh_hv34, "class", "gap-1.5");
						_$prop(__nsh_hv34, "testID", "image-studio-progress");
						const __nsh_hv35 = _$element("text");
						_$prop(__nsh_hv35, "class", "text-(--text-xs) text-muted-foreground");
						_$insert(__nsh_hv35, () => submitting() === "edit" ? tr("Applying edit and updating studio gallery…", "正在执行改图并更新画廊…") : tr("Generating image and updating studio gallery…", "正在生成新图片并更新画廊…"));
						_$append(__nsh_hv34, __nsh_hv35);
						_$insert(__nsh_hv34, _$component(Progress, { value: .65 }));
						return __nsh_hv34;
					})()),
					_$cond(() => !!error(), () => (() => {
						const __nsh_hv36 = _$element("view");
						_$prop(__nsh_hv36, "class", "flex-row items-center justify-between gap-2 rounded-lg border border-danger/40 bg-close px-3 py-2");
						const __nsh_hv37 = _$element("text");
						_$prop(__nsh_hv37, "class", "min-w-0 flex-1 text-(--text-xs) text-danger");
						_$prop(__nsh_hv37, "testID", "image-studio-error");
						_$insert(__nsh_hv37, () => error());
						_$append(__nsh_hv36, __nsh_hv37);
						_$insert(__nsh_hv36, _$component(Pressable, {
							onPress: () => error.set(""),
							get accessibilityLabel() {
								return tr("Dismiss error", "关闭错误提示");
							},
							class: "px-1.5 py-0.5 rounded-(--radius-control) hover:bg-hover",
							get children() {
								return _$clone(__nsh_ht2);
							}
						}));
						return __nsh_hv36;
					})())
				];
			}
		}), __nsh_hv38);
		_$insert(__nsh_hv12, _$cond(() => visible().length > 0, () => (() => {
			const __nsh_hv42 = _$element("view");
			_$bindProp(__nsh_hv42, "class", () => wide() ? "flex-row items-start gap-4" : "gap-4");
			const __nsh_hv43 = _$element("view");
			_$prop(__nsh_hv43, "class", "min-w-0 flex-1 flex-row flex-wrap gap-3");
			_$prop(__nsh_hv43, "testID", "image-studio-list");
			_$insert(__nsh_hv43, _$each(() => visible(), (item) => {
				const active = () => item().id === selected()?.id;
				const isEdited = () => item().source === "image_edit" || Array.isArray(item().parent_ids) && item().parent_ids.length > 0;
				const thumbSrc = () => item().thumbnail_data_url || item().preview_data_url || "";
				return _$component(Pressable, {
					onPress: () => selectItem(item().id),
					get testID() {
						return `image-studio-item-${item().id}`;
					},
					style: { flexBasis: 220 },
					get class() {
						return `min-w-[210px] flex-1 gap-2.5 overflow-hidden rounded-xl border p-2.5 ${active() ? "border-primary bg-selection" : "border-line-faint bg-card hover:bg-hover-soft"}`;
					},
					get children() {
						return [(() => {
							const __nsh_hv44 = _$element("view");
							_$prop(__nsh_hv44, "class", "h-40 w-full items-center justify-center overflow-hidden rounded-lg border border-line-faint bg-muted");
							_$insert(__nsh_hv44, _$cond(() => !item().missing, () => _$cond(() => !!thumbSrc(), () => (() => {
								const __nsh_hv48 = _$element("image");
								_$prop(__nsh_hv48, "class", "h-40 w-full overflow-hidden");
								_$prop(__nsh_hv48, "style", { objectFit: "cover" });
								_$bindProp(__nsh_hv48, "src", () => thumbSrc());
								_$bindProp(__nsh_hv48, "accessibilityLabel", () => item().prompt || tr("Generated image thumbnail", "图片缩略图"));
								_$bindProp(__nsh_hv48, "testID", () => `image-studio-thumb-${item().id}`);
								return __nsh_hv48;
							})(), () => (() => {
								const __nsh_hv47 = _$element("text");
								_$prop(__nsh_hv47, "class", "font-mono text-(--text-xs) text-muted-foreground");
								_$insert(__nsh_hv47, () => formatFormatLabel(item().mime_type));
								return __nsh_hv47;
							})()), () => (() => {
								const __nsh_hv45 = _$element("view");
								_$prop(__nsh_hv45, "class", "items-center justify-center gap-1 p-3");
								_$bindProp(__nsh_hv45, "testID", () => `image-studio-thumb-missing-${item().id}`);
								const __nsh_hv46 = _$element("text");
								_$prop(__nsh_hv46, "class", "text-center text-(--text-xs) font-medium text-muted-foreground");
								_$insert(__nsh_hv46, () => tr("File removed from disk", "文件已从磁盘移除"));
								_$append(__nsh_hv45, __nsh_hv46);
								return __nsh_hv45;
							})()));
							return __nsh_hv44;
						})(), (() => {
							const __nsh_hv49 = _$element("view");
							_$prop(__nsh_hv49, "class", "gap-1.5 px-0.5");
							const __nsh_hv50 = _$element("text");
							_$prop(__nsh_hv50, "class", "line-clamp-2 text-(--text-sm) font-medium text-foreground");
							_$insert(__nsh_hv50, () => item().prompt || tr("Untitled image", "未命名图片"));
							const __nsh_hv51 = _$element("view");
							_$prop(__nsh_hv51, "class", "flex-row flex-wrap items-center justify-between gap-2");
							const __nsh_hv52 = _$element("view");
							_$prop(__nsh_hv52, "class", "flex-row items-center gap-1.5");
							const __nsh_hv55 = _$element("text");
							_$prop(__nsh_hv55, "class", "text-(--text-11) text-muted-foreground");
							_$insert(__nsh_hv55, () => item().model || formatFormatLabel(item().mime_type));
							_$append(__nsh_hv52, __nsh_hv55);
							_$insert(__nsh_hv52, _$cond(() => isEdited(), () => (() => {
								const __nsh_hv53 = _$element("view");
								_$prop(__nsh_hv53, "class", "rounded-full bg-warn-soft px-2 py-0.5");
								const __nsh_hv54 = _$element("text");
								_$prop(__nsh_hv54, "class", "text-(--text-11) font-medium text-warn");
								_$insert(__nsh_hv54, () => tr("Edited", "已改图"));
								_$append(__nsh_hv53, __nsh_hv54);
								return __nsh_hv53;
							})()), __nsh_hv55);
							_$append(__nsh_hv51, __nsh_hv52);
							_$insert(__nsh_hv51, _$component(Pressable, {
								onPress: () => startEditingItem(item()),
								get disabled() {
									return !!item().missing || !!submitting();
								},
								get accessibilityLabel() {
									return tr("Edit this image", "编辑此图");
								},
								get testID() {
									return `image-studio-item-edit-${item().id}`;
								},
								class: "rounded-(--radius-control) border border-line-soft bg-outline-bg px-2 py-0.5 hover:bg-outline-bg-hover disabled:opacity-50",
								get children() {
									return (() => {
										const __nsh_hv56 = _$element("text");
										_$prop(__nsh_hv56, "class", "text-(--text-11) font-medium text-foreground");
										_$insert(__nsh_hv56, () => tr("Edit", "改图"));
										return __nsh_hv56;
									})();
								}
							}));
							_$append(__nsh_hv49, __nsh_hv50);
							_$append(__nsh_hv49, __nsh_hv51);
							return __nsh_hv49;
						})()];
					}
				});
			}, (item) => item.id));
			_$append(__nsh_hv42, __nsh_hv43);
			_$insert(__nsh_hv42, ((__nsh_hw) => _$cond(__nsh_hw, () => {
				let __nsh_hl;
				return ((sel) => {
					const previewSrc = () => sel().preview_data_url || sel().thumbnail_data_url || "";
					const isEdited = () => sel().source === "image_edit" || Array.isArray(sel().parent_ids) && sel().parent_ids.length > 0;
					return _$component(Card, {
						get class() {
							return wide() ? "w-[420px] shrink-0 gap-3.5 p-4" : "w-full gap-3.5 p-4";
						},
						testID: "image-studio-detail",
						get children() {
							return [
								(() => {
									const __nsh_hv57 = _$element("view");
									_$prop(__nsh_hv57, "class", "min-h-[220px] w-full items-center justify-center overflow-hidden rounded-xl border border-line-faint bg-muted");
									_$insert(__nsh_hv57, _$cond(() => !sel().missing, () => _$cond(() => !!previewSrc(), () => (() => {
										const __nsh_hv63 = _$element("image");
										_$prop(__nsh_hv63, "class", "w-full overflow-hidden");
										_$prop(__nsh_hv63, "style", {
											height: 280,
											objectFit: "contain"
										});
										_$bindProp(__nsh_hv63, "src", () => previewSrc());
										_$bindProp(__nsh_hv63, "accessibilityLabel", () => sel().prompt || tr("Selected image preview", "选中图片大图预览"));
										_$prop(__nsh_hv63, "testID", "image-studio-preview-image");
										return __nsh_hv63;
									})(), () => (() => {
										const __nsh_hv61 = _$element("view");
										_$prop(__nsh_hv61, "class", "items-center justify-center p-6");
										_$prop(__nsh_hv61, "testID", "image-studio-preview-unavailable");
										const __nsh_hv62 = _$element("text");
										_$prop(__nsh_hv62, "class", "font-mono text-(--text-xs) text-muted-foreground");
										_$insert(__nsh_hv62, () => `${formatFormatLabel(sel().mime_type)} · ${tr("Preview unavailable", "暂无图像预览")}`);
										_$append(__nsh_hv61, __nsh_hv62);
										return __nsh_hv61;
									})()), () => (() => {
										const __nsh_hv58 = _$element("view");
										_$prop(__nsh_hv58, "class", "items-center justify-center gap-1 p-6");
										_$prop(__nsh_hv58, "testID", "image-studio-missing-placeholder");
										const __nsh_hv59 = _$element("text");
										_$prop(__nsh_hv59, "class", "text-center text-(--text-sm) font-medium text-foreground");
										_$insert(__nsh_hv59, () => tr("File removed from disk", "文件已从磁盘移除"));
										const __nsh_hv60 = _$element("text");
										_$prop(__nsh_hv60, "class", "text-center text-(--text-xs) text-muted-foreground");
										_$insert(__nsh_hv60, () => tr("The local file is no longer at its saved path.", "该图片对应的本地文件已不存在。"));
										_$append(__nsh_hv58, __nsh_hv59);
										_$append(__nsh_hv58, __nsh_hv60);
										return __nsh_hv58;
									})()));
									return __nsh_hv57;
								})(),
								(() => {
									const __nsh_hv64 = _$element("view");
									_$prop(__nsh_hv64, "class", "flex-row flex-wrap items-center gap-2");
									_$insert(__nsh_hv64, [_$component(Button, {
										variant: "primary",
										class: "flex-1",
										get label() {
											return tr("Edit this image", "编辑此图");
										},
										get disabled() {
											return !!sel().missing || !!submitting();
										},
										onPress: () => startEditingItem(sel()),
										testID: "image-studio-edit-this"
									}), _$component(Button, {
										variant: "outlined",
										class: "flex-1",
										get label() {
											return tr("Reuse prompt", "复用提示词");
										},
										get disabled() {
											return !sel().prompt || !!submitting();
										},
										onPress: () => reusePrompt(sel()),
										testID: "image-studio-reuse-prompt"
									})]);
									return __nsh_hv64;
								})(),
								_$cond(() => !!sel().prompt, () => (() => {
									const __nsh_hv65 = _$element("view");
									_$prop(__nsh_hv65, "class", "gap-1");
									const __nsh_hv66 = _$element("view");
									_$prop(__nsh_hv66, "class", "flex-row items-center justify-between gap-2");
									const __nsh_hv67 = _$element("text");
									_$prop(__nsh_hv67, "class", LABEL);
									_$insert(__nsh_hv67, () => tr("Prompt", "提示词"));
									_$append(__nsh_hv66, __nsh_hv67);
									_$insert(__nsh_hv66, _$cond(() => isEdited(), () => (() => {
										const __nsh_hv68 = _$element("text");
										_$prop(__nsh_hv68, "class", "text-(--text-11) font-medium text-warn");
										_$insert(__nsh_hv68, () => tr("Edited", "已改图"));
										return __nsh_hv68;
									})()));
									const __nsh_hv69 = _$element("view");
									_$prop(__nsh_hv69, "selectable", true);
									const __nsh_hv70 = _$element("text");
									_$prop(__nsh_hv70, "class", "text-(--text-sm) text-foreground");
									_$prop(__nsh_hv70, "testID", "image-studio-detail-prompt");
									_$insert(__nsh_hv70, () => sel().prompt);
									_$append(__nsh_hv69, __nsh_hv70);
									_$append(__nsh_hv65, __nsh_hv66);
									_$append(__nsh_hv65, __nsh_hv69);
									return __nsh_hv65;
								})()),
								_$cond(() => hasDistinctRevisedPrompt(), () => _$component(Collapsible, {
									get open() {
										return revisedOpen();
									},
									reveal: true,
									class: "gap-1.5",
									get content() {
										return (() => {
											const __nsh_hv71 = _$element("view");
											_$prop(__nsh_hv71, "selectable", true);
											_$prop(__nsh_hv71, "class", "rounded-lg border border-line-faint bg-muted p-2.5");
											const __nsh_hv72 = _$element("text");
											_$prop(__nsh_hv72, "class", "text-(--text-xs) text-muted-foreground");
											_$prop(__nsh_hv72, "testID", "image-studio-detail-revised");
											_$insert(__nsh_hv72, () => sel().revised_prompt);
											_$append(__nsh_hv71, __nsh_hv72);
											return __nsh_hv71;
										})();
									},
									get children() {
										return _$component(Pressable, {
											onPress: () => revisedOpen.set(!revisedOpen()),
											get accessibilityState() {
												return { expanded: revisedOpen() };
											},
											testID: "image-studio-revised-toggle",
											class: "flex-row items-center justify-between gap-2 py-0.5",
											get children() {
												return [(() => {
													const __nsh_hv73 = _$element("text");
													_$prop(__nsh_hv73, "class", LABEL);
													_$insert(__nsh_hv73, () => tr("Model-revised prompt", "模型改写提示词"));
													return __nsh_hv73;
												})(), (() => {
													const __nsh_hv74 = _$element("text");
													_$prop(__nsh_hv74, "class", "font-mono text-(--text-11) text-muted-foreground");
													_$insert(__nsh_hv74, () => revisedOpen() ? tr("Hide", "收起") : tr("Show", "展开"));
													return __nsh_hv74;
												})()];
											}
										});
									}
								})),
								_$cond(() => Array.isArray(sel().parent_ids) && sel().parent_ids.length > 0, () => ((__nsh_hw) => _$cond(__nsh_hw, () => {
									let __nsh_hl;
									return ((parent) => _$component(Pressable, {
										onPress: () => jumpToParent(parent()),
										testID: "image-studio-detail-parent",
										class: "flex-row items-center justify-between gap-2 rounded-lg border border-line-soft bg-outline-bg px-3 py-2 hover:bg-outline-bg-hover",
										get children() {
											return [(() => {
												const __nsh_hv77 = _$element("view");
												_$prop(__nsh_hv77, "class", "min-w-0 flex-1 gap-0.5");
												const __nsh_hv78 = _$element("text");
												_$prop(__nsh_hv78, "class", LABEL);
												_$insert(__nsh_hv78, () => tr("Edited From", "改自原图"));
												const __nsh_hv79 = _$element("text");
												_$prop(__nsh_hv79, "class", "truncate text-(--text-xs) font-medium text-foreground");
												_$insert(__nsh_hv79, () => snippet(parent().prompt, 48) || tr("View parent image", "查看父级原图"));
												_$append(__nsh_hv77, __nsh_hv78);
												_$append(__nsh_hv77, __nsh_hv79);
												return __nsh_hv77;
											})(), (() => {
												const __nsh_hv80 = _$element("text");
												_$prop(__nsh_hv80, "class", "text-(--text-xs) font-medium text-primary");
												_$insert(__nsh_hv80, () => tr("View →", "查看 →"));
												return __nsh_hv80;
											})()];
										}
									}))(() => {
										const __nsh_hx = __nsh_hw();
										return __nsh_hx ? __nsh_hl = __nsh_hx : __nsh_hl;
									});
								}, () => (() => {
									const __nsh_hv75 = _$element("view");
									_$prop(__nsh_hv75, "class", "flex-row items-center gap-1.5");
									_$prop(__nsh_hv75, "testID", "image-studio-detail-parent");
									const __nsh_hv76 = _$element("text");
									_$prop(__nsh_hv76, "class", "text-(--text-xs) text-muted-foreground");
									_$insert(__nsh_hv76, () => tr("Edited from an earlier image", "改自更早的图片记录"));
									_$append(__nsh_hv75, __nsh_hv76);
									return __nsh_hv75;
								})()))(() => parentItem())),
								(() => {
									const __nsh_hv81 = _$element("view");
									_$prop(__nsh_hv81, "class", "gap-1 border-t border-line-soft pt-3");
									_$prop(__nsh_hv81, "testID", "image-studio-detail-meta");
									const __nsh_hv82 = _$element("view");
									_$prop(__nsh_hv82, "class", "flex-row flex-wrap items-center justify-between gap-2");
									const __nsh_hv83 = _$element("text");
									_$prop(__nsh_hv83, "class", `${MONO} text-(--text-xs) text-foreground`);
									_$insert(__nsh_hv83, () => sel().model ? [sel().provider, sel().model].filter(Boolean).join("/") : formatFormatLabel(sel().mime_type));
									const __nsh_hv84 = _$element("text");
									_$prop(__nsh_hv84, "class", `${MONO} text-(--text-11) text-muted-foreground`);
									_$insert(__nsh_hv84, () => [
										formatFormatLabel(sel().mime_type),
										sel().width && sel().height ? `${sel().width}×${sel().height}` : "",
										formatBytes(sel().bytes)
									].filter(Boolean).join(" · "));
									_$append(__nsh_hv82, __nsh_hv83);
									_$append(__nsh_hv82, __nsh_hv84);
									_$append(__nsh_hv81, __nsh_hv82);
									_$insert(__nsh_hv81, _$cond(() => !!sel().created_at, () => (() => {
										const __nsh_hv85 = _$element("text");
										_$prop(__nsh_hv85, "class", `${MONO} text-(--text-11) text-muted-foreground`);
										_$insert(__nsh_hv85, () => formatTime(sel().created_at));
										return __nsh_hv85;
									})()));
									return __nsh_hv81;
								})(),
								_$component(Collapsible, {
									get open() {
										return pathOpen();
									},
									reveal: true,
									class: "gap-1.5 border-t border-line-faint pt-2.5",
									get content() {
										return (() => {
											const __nsh_hv86 = _$element("view");
											_$prop(__nsh_hv86, "selectable", true);
											_$prop(__nsh_hv86, "class", "rounded-lg border border-line-soft bg-segment p-2");
											const __nsh_hv87 = _$element("text");
											_$prop(__nsh_hv87, "class", `${MONO} text-(--text-xs) text-muted-foreground`);
											_$prop(__nsh_hv87, "testID", "image-studio-detail-path");
											_$insert(__nsh_hv87, () => sel().path);
											_$append(__nsh_hv86, __nsh_hv87);
											return __nsh_hv86;
										})();
									},
									get children() {
										return _$component(Pressable, {
											onPress: () => pathOpen.set(!pathOpen()),
											get accessibilityState() {
												return { expanded: pathOpen() };
											},
											testID: "image-studio-path-toggle",
											class: "flex-row items-center justify-between gap-2 py-0.5",
											get children() {
												return [(() => {
													const __nsh_hv88 = _$element("text");
													_$prop(__nsh_hv88, "class", LABEL);
													_$insert(__nsh_hv88, () => tr("File path", "本地文件路径"));
													return __nsh_hv88;
												})(), (() => {
													const __nsh_hv89 = _$element("text");
													_$prop(__nsh_hv89, "class", "font-mono text-(--text-11) text-muted-foreground");
													_$insert(__nsh_hv89, () => pathOpen() ? tr("Hide", "收起") : tr("Show", "展开"));
													return __nsh_hv89;
												})()];
											}
										});
									}
								})
							];
						}
					});
				})(() => {
					const __nsh_hx = __nsh_hw();
					return __nsh_hx ? __nsh_hl = __nsh_hx : __nsh_hl;
				});
			}))(() => selected()));
			return __nsh_hv42;
		})(), () => _$component(Card, {
			class: "items-center justify-center gap-2 p-10",
			get children() {
				return _$cond(() => items().length === 0, () => (() => {
					const __nsh_hv39 = _$element("view");
					_$prop(__nsh_hv39, "class", "max-w-[520px] items-center gap-1.5");
					_$prop(__nsh_hv39, "testID", "image-studio-empty");
					const __nsh_hv40 = _$element("text");
					_$prop(__nsh_hv40, "class", "text-center text-(--text-base) font-semibold text-foreground");
					_$insert(__nsh_hv40, () => tr("Your studio gallery is empty", "工作室画廊暂无图片"));
					const __nsh_hv41 = _$element("text");
					_$prop(__nsh_hv41, "class", "text-center text-(--text-sm) text-muted-foreground");
					_$insert(__nsh_hv41, () => tr("Enter a prompt in the box above to generate your first image, or ask the agent in chat — everything appears in this gallery.", "在上方提示词框直接生成第一张图片，或在对话中让助手画图与改图 —— 所有图片都会展示在此画廊中。"));
					_$append(__nsh_hv39, __nsh_hv40);
					_$append(__nsh_hv39, __nsh_hv41);
					return __nsh_hv39;
				})(), () => _$component(Empty, {
					get title() {
						return tr("No images match your filter", "没有符合筛选条件的图片记录");
					},
					testID: "image-studio-empty"
				}));
			}
		})));
		_$append(__nsh_hv11, __nsh_hv12);
		return __nsh_hv11;
	})();
}
mount(ImageStudioCanvas);

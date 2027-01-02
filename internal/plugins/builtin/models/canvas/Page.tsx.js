// precompiled:0.10.1:13cde255e9891218a428a1994069eddb4ff3aaab85b399bc5dac77b84423c5be
import { element as _$element, append as _$append, insert as _$insert, prop as _$prop, bindProp as _$bindProp, component as _$component, cond as _$cond, each as _$each, template as _$template, clone as _$clone } from "nsh:rt";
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
// Linked into the page by the compiler. No Console stores, credentials or
// additional host methods are available in this module.
import { Canvas as __MorphCanvas, cleanup as __morphCleanup, computed as __morphComputed, createAnimatedValue as __morphAnimatedValue, Easing as __morphEasing, effect as __morphEffect, host as __morphHost, platform as __morphPlatform, reduceMotion as __morphReduceMotion, safeArea as __morphSafeArea, setColorScheme as __morphSetScheme, setTheme as __morphSetTheme, signal as __morphSignal, untracked as __morphUntracked, windowSize as __morphWindowSize } from "nsh";
import { Button as __MorphPress, Menu as __MorphMenu, MenuItem as __MorphMenuItem, Sheet as __MorphSheet } from "nsh/base";
const __morphUI = (() => {
	const appearance = __morphSignal(null);
	__morphHost.on("canvas.message", (raw) => {
		if (typeof raw !== "string") return;
		let message;
		try {
			message = JSON.parse(raw);
		} catch {
			return;
		}
		if (message.type !== "init" && message.type !== "appearance") return;
		const next = message.appearance;
		if (!next) return;
		__morphSetTheme({ cssVars: next.cssVars });
		__morphSetScheme(next.scheme);
		appearance.set(next);
	});
	function token(name) {
		const current = appearance();
		return current?.cssVars?.[current.scheme]?.[name] ?? current?.cssVars?.theme?.[name];
	}
	function channels(color) {
		const value = String(color || "").trim();
		const hex = /^#([0-9a-f]{3,8})$/i.exec(value)?.[1];
		if (hex) {
			const full = hex.length <= 4 ? hex.split("").map((c) => c + c).join("") : hex;
			const at = (i) => parseInt(full.slice(i, i + 2), 16);
			return [
				at(0),
				at(2),
				at(4),
				full.length >= 8 ? at(6) / 255 : 1
			];
		}
		const rgb = /^rgba?\(([^)]+)\)$/i.exec(value)?.[1];
		if (rgb) {
			const parts = rgb.split(/[\s,/]+/).filter(Boolean).map(Number);
			return [
				parts[0] || 0,
				parts[1] || 0,
				parts[2] || 0,
				parts.length > 3 && Number.isFinite(parts[3]) ? parts[3] : 1
			];
		}
		return [
			0,
			0,
			0,
			1
		];
	}
	function withAlpha(color, alpha = 1) {
		const [r, g, b, a] = channels(color);
		const two = (n) => Math.round(Math.max(0, Math.min(255, n))).toString(16).padStart(2, "0");
		return `#${two(r)}${two(g)}${two(b)}${two(a * alpha * 255)}`;
	}
	const CONTINUOUS = "corner-squircle";
	const CONTROL_CORNERS = `rounded-(--radius-control) ${CONTINUOUS}`;
	const CARD_CORNERS = `rounded-(--radius-card) ${CONTINUOUS}`;
	const POPOVER_CORNERS = `rounded-(--radius-popover) ${CONTINUOUS}`;
	const DIALOG_CORNERS = `rounded-(--radius-dialog) ${CONTINUOUS}`;
	const isMobileSheet = __morphPlatform.os === "android" || __morphPlatform.os === "ios";
	const motionMs = (ms) => __morphReduceMotion() ? 0 : ms;
	function popupShadow() {
		const sheen = String(token("sheen") ?? "#ffffffd9");
		const shadow = String(token("solid-shadow") ?? "#182e4826");
		return `inset 0 1px 0 ${sheen}, 0 1px 2px ${withAlpha(shadow, .34)}, 0 12px 28px ${withAlpha(shadow, .94)}`;
	}
	/* ---------- Vector Canvas icons matching Console geometry ---------- */
	function MagnifierIcon() {
		const size = 15;
		const s = size / 256;
		return _$component(__MorphCanvas, {
			accessibilityElementsHidden: true,
			class: "shrink-0",
			style: {
				width: size,
				height: size,
				pointerEvents: "none"
			},
			draw: (cx) => {
				cx.strokeStyle = String(token("muted-foreground") ?? "#4d6683");
				cx.lineWidth = Math.max(1.25, 16 * s);
				cx.lineCap = "round";
				cx.lineJoin = "round";
				cx.beginPath();
				cx.arc(112 * s, 112 * s, 80 * s, 0, Math.PI * 2);
				cx.moveTo(168.57 * s, 168.57 * s);
				cx.lineTo(224 * s, 224 * s);
				cx.stroke();
			}
		});
	}
	function ClearIcon() {
		const size = 16;
		const s = size / 24;
		return _$component(__MorphCanvas, {
			accessibilityElementsHidden: true,
			class: "shrink-0",
			style: {
				width: size,
				height: size,
				pointerEvents: "none"
			},
			draw: (cx) => {
				cx.strokeStyle = String(token("subtle") ?? "#2c435c");
				cx.lineWidth = 2 * s;
				cx.lineCap = "round";
				cx.lineJoin = "round";
				cx.beginPath();
				cx.moveTo(9.6 * s, 4 * s);
				cx.lineTo(18.8 * s, 4 * s);
				cx.arcTo(22 * s, 4 * s, 22 * s, 7.2 * s, 3.2 * s);
				cx.lineTo(22 * s, 16.8 * s);
				cx.arcTo(22 * s, 20 * s, 18.8 * s, 20 * s, 3.2 * s);
				cx.lineTo(9.6 * s, 20 * s);
				cx.arcTo(8 * s, 20 * s, 7.04 * s, 18.72 * s, 3.2 * s);
				cx.lineTo(2.72 * s, 12.96 * s);
				cx.arcTo(2 * s, 12 * s, 2.72 * s, 11.04 * s, 1.6 * s);
				cx.lineTo(7.04 * s, 5.28 * s);
				cx.arcTo(8 * s, 4 * s, 9.6 * s, 4 * s, 3.2 * s);
				cx.closePath();
				cx.moveTo(17 * s, 9 * s);
				cx.lineTo(11 * s, 15 * s);
				cx.moveTo(11 * s, 9 * s);
				cx.lineTo(17 * s, 15 * s);
				cx.stroke();
			}
		});
	}
	function ChevronIcon(props) {
		const size = 14;
		const s = size / 256;
		return _$component(__MorphCanvas, {
			accessibilityElementsHidden: true,
			get class() {
				return `shrink-0 opacity-50 transition duration-180 group-hover:opacity-100 ${props.open ? "rotate-180" : ""}`;
			},
			style: {
				width: size,
				height: size,
				pointerEvents: "none"
			},
			draw: (cx) => {
				cx.strokeStyle = String(token("muted-foreground") ?? "#4d6683");
				cx.lineWidth = Math.max(1.25, 16 * s);
				cx.lineCap = "round";
				cx.lineJoin = "round";
				cx.beginPath();
				cx.moveTo(48 * s, 96 * s);
				cx.lineTo(128 * s, 176 * s);
				cx.lineTo(208 * s, 96 * s);
				cx.stroke();
			}
		});
	}
	/* ---------- Button & Card ---------- */
	const buttons = {
		primary: ["bg-primary border-[0.5px] border-primary-line hover:bg-primary-hover active:bg-primary-press disabled:bg-primary", "text-primary-foreground"],
		outlined: ["bg-outline-bg border border-line hover:bg-outline-bg-hover hover:border-outline-line-hover active:bg-press disabled:bg-outline-bg disabled:border-line", "text-foreground"],
		plain: ["hover:bg-hover active:bg-press disabled:bg-transparent", "text-subtle group-hover:text-foreground group-disabled:text-subtle"],
		danger: ["bg-danger border-[0.5px] border-danger-line hover:bg-danger-hover active:bg-danger-press disabled:bg-danger", "text-on-accent"]
	};
	function Button(props) {
		const look = () => buttons[props.variant] ?? buttons.primary;
		const sizeBox = () => props.size === "sm" ? "min-h-9 px-3 py-1.5" : "min-h-11 px-4 py-2";
		const corners = () => props.pill ? "rounded-full" : CONTROL_CORNERS;
		return _$component(__MorphPress, {
			get class() {
				return `group flex-row items-center justify-center transition-colors duration-180 disabled:opacity-50 ${sizeBox()} ${corners()} ${look()[0]} ${props.class ?? ""}`;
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
				return props.accessibilityLabel ?? props.label;
			},
			get children() {
				return (() => {
					const __nsh_hv0 = _$element("text");
					_$bindProp(__nsh_hv0, "class", () => `text-sm text-(--text-sm) font-medium ${look()[1]}`);
					_$insert(__nsh_hv0, () => props.label);
					return __nsh_hv0;
				})();
			}
		});
	}
	function Card(props) {
		return (() => {
			const __nsh_hv1 = _$element("view");
			_$bindProp(__nsh_hv1, "class", () => `${CARD_CORNERS} border border-line-faint bg-card ${props.onPress ? "active:bg-hover" : ""} ${props.class ?? ""}`);
			_$bindProp(__nsh_hv1, "style", () => props.style);
			_$bindProp(__nsh_hv1, "onPress", () => props.onPress);
			_$bindProp(__nsh_hv1, "testID", () => props.testID);
			_$insert(__nsh_hv1, () => props.children);
			return __nsh_hv1;
		})();
	}
	/* ---------- Input ---------- */
	const CLEAR_SIZES = {
		md: 32,
		sm: 28
	};
	const CLEAR_RADIUS = {
		md: 2,
		sm: 3
	};
	const FIELD_TRANSITION = {
		transitionProperty: "colors, box-shadow",
		transitionDuration: 200,
		transitionTimingFunction: "ease-in-out"
	};
	function Input(props) {
		const focused = __morphSignal(false);
		const isSearch = () => props.type === "search";
		const isMultiline = () => Boolean(props.multiline);
		const lines = () => Math.max(1, props.rows ?? (isMultiline() ? 3 : 1));
		const sizeKey = () => props.size === "sm" ? "sm" : "md";
		const boxSize = () => sizeKey() === "sm" ? "h-9.5" : "h-11";
		const pill = () => (props.pill ?? isSearch()) && !isMultiline();
		const clearable = () => (props.clearable ?? isSearch()) && !isMultiline();
		const marked = () => Boolean(props.error || props.invalid);
		const disabled = () => Boolean(props.disabled);
		const showClear = () => clearable() && Boolean(props.value) && !disabled() && !props.readonly;
		const focusStyle = () => {
			if (marked()) return undefined;
			const ring = String(token("ring") ?? "#39587b9e");
			return {
				borderColor: ring,
				boxShadow: `0 0 0 3px ${withAlpha(ring, .2)}`
			};
		};
		return (() => {
			const __nsh_hv2 = _$element("view");
			_$bindProp(__nsh_hv2, "class", () => `gap-1 ${props.class ?? ""}`);
			const __nsh_hv4 = _$element("view");
			_$bindProp(__nsh_hv4, "class", () => `flex-row gap-2 ${pill() ? "rounded-full" : CONTROL_CORNERS} border bg-field ${isMultiline() ? "items-start" : `items-center ${boxSize()}`} ${isSearch() && !isMultiline() ? pill() ? "pl-3.5" : "pl-2.5" : ""} ${marked() ? "border-danger" : focused() ? "border-ring" : "border-input"} ${disabled() ? "bg-transparent opacity-50" : ""}`);
			_$bindProp(__nsh_hv4, "focusWithinStyle", () => focusStyle());
			_$prop(__nsh_hv4, "style", FIELD_TRANSITION);
			const __nsh_hv5 = _$element("input");
			_$bindProp(__nsh_hv5, "class", () => `min-w-0 flex-1 self-stretch ${isMultiline() ? "p-3 leading-(--leading-18-2)" : `${isSearch() ? "pl-0.5" : pill() ? "pl-3.5" : "pl-3"} ${showClear() ? "pr-1" : pill() ? "pr-3.5" : "pr-3"} py-1.5`} text-sm text-(--text-sm) text-foreground placeholder:text-placeholder caret-blue`);
			_$bindProp(__nsh_hv5, "style", () => isMultiline() ? { minHeight: lines() * 18.2 + 24 } : undefined);
			_$bindProp(__nsh_hv5, "value", () => props.value);
			_$bindProp(__nsh_hv5, "placeholder", () => props.placeholder);
			_$bindProp(__nsh_hv5, "multiline", () => props.multiline);
			_$bindProp(__nsh_hv5, "readonly", () => props.readonly || disabled());
			_$bindProp(__nsh_hv5, "maxLength", () => props.maxLength);
			_$prop(__nsh_hv5, "autoCapitalize", "none");
			_$prop(__nsh_hv5, "autoCorrect", false);
			_$bindProp(__nsh_hv5, "accessibilityLabel", () => props.accessibilityLabel || props.label || props.placeholder);
			_$bindProp(__nsh_hv5, "testID", () => props.testID);
			_$prop(__nsh_hv5, "onFocus", () => focused.set(true));
			_$prop(__nsh_hv5, "onBlur", () => focused.set(false));
			_$bindProp(__nsh_hv5, "onChange", () => props.onChange);
			_$bindProp(__nsh_hv5, "onSubmit", () => props.onSubmit);
			_$bindProp(__nsh_hv5, "submitBehavior", () => isMultiline() ? undefined : props.submitBehavior);
			_$append(__nsh_hv4, __nsh_hv5);
			_$insert(__nsh_hv4, _$cond(() => isSearch() && !isMultiline(), () => _$component(MagnifierIcon, {})), __nsh_hv5);
			_$insert(__nsh_hv4, _$cond(() => showClear(), () => _$component(__MorphPress, {
				onPress: () => {
					props.onChange?.({ value: "" });
					props.onClear?.();
				},
				get accessibilityLabel() {
					return props.clearLabel || "Clear";
				},
				get testID() {
					return props.testID ? `${props.testID}-clear` : undefined;
				},
				get class() {
					return `group mr-[5px] items-center justify-center ${pill() ? "rounded-full" : CONTINUOUS} transition-colors duration-180 hover:bg-hover active:bg-press`;
				},
				get style() {
					return {
						width: CLEAR_SIZES[sizeKey()],
						height: CLEAR_SIZES[sizeKey()],
						...pill() ? {} : { borderRadius: CLEAR_RADIUS[sizeKey()] }
					};
				},
				get children() {
					return _$component(ClearIcon, {});
				}
			})));
			_$append(__nsh_hv2, __nsh_hv4);
			_$insert(__nsh_hv2, _$cond(() => props.label, () => (() => {
				const __nsh_hv3 = _$element("text");
				_$prop(__nsh_hv3, "class", "text-xs text-(--text-xs) font-medium text-subtle");
				_$insert(__nsh_hv3, () => props.label);
				return __nsh_hv3;
			})()), __nsh_hv4);
			_$insert(__nsh_hv2, _$cond(() => props.error || props.hint, () => (() => {
				const __nsh_hv6 = _$element("text");
				_$bindProp(__nsh_hv6, "class", () => `text-xs text-(--text-xs) ${props.error ? "text-danger" : "text-muted-foreground"}`);
				_$insert(__nsh_hv6, () => props.error || props.hint);
				return __nsh_hv6;
			})()));
			return __nsh_hv2;
		})();
	}
	/* ---------- Select ---------- */
	function Select(props) {
		const open = __morphSignal(false);
		const sheetOpen = __morphSignal(false);
		const triggerWidth = __morphSignal(0);
		const current = () => (props.items || []).find((item) => item.value === props.value);
		const name = () => props.accessibilityLabel || props.label || props.placeholder;
		const height = () => ({
			md: "h-11",
			sm: "h-9.5",
			xs: "h-8"
		})[props.size ?? "md"] ?? "h-11";
		const isOpen = () => (isMobileSheet ? sheetOpen() : open()) && !props.disabled;
		const triggerClass = () => `${height()} flex-row items-center justify-between gap-2 ${CONTROL_CORNERS} border bg-field ${props.size === "xs" ? "pl-[9.6px]" : "pl-[12.8px]"} pr-2 transition-colors duration-180`;
		const valueText = () => (() => {
			const __nsh_hv7 = _$element("text");
			_$bindProp(__nsh_hv7, "class", () => `flex-1 line-clamp-1 ${props.size === "xs" ? "text-xs text-(--text-xs)" : "text-sm text-(--text-sm)"} ${current() ? "text-foreground" : "text-placeholder"}`);
			_$insert(__nsh_hv7, () => current()?.label ?? props.placeholder ?? "");
			return __nsh_hv7;
		})();
		const openChange = (next) => {
			if (isMobileSheet) {
				if (next && !props.disabled) sheetOpen.set(true);
				return;
			}
			open.set(next);
		};
		return (() => {
			const __nsh_hv8 = _$element("view");
			_$bindProp(__nsh_hv8, "class", () => `gap-1 ${props.class ?? ""}`);
			_$insert(__nsh_hv8, [
				_$cond(() => props.label, () => (() => {
					const __nsh_hv9 = _$element("text");
					_$prop(__nsh_hv9, "class", "text-xs text-(--text-xs) font-medium text-subtle");
					_$insert(__nsh_hv9, () => props.label);
					return __nsh_hv9;
				})()),
				_$cond(() => !props.disabled, () => _$component(__MorphMenu, {
					open: isMobileSheet ? false : undefined,
					placement: "bottom",
					align: "end",
					offset: 8,
					onOpenChange: ({ open: next }) => openChange(next),
					popupClass: `min-w-55 max-h-80 ${POPOVER_CORNERS} border border-line-faint bg-dialog py-2 transition duration-120`,
					get popupStyle() {
						return {
							minWidth: Math.max(220, triggerWidth()),
							boxShadow: popupShadow(),
							transitionTimingFunction: "cubic-bezier(0.2, 0, 0, 1)"
						};
					},
					popupStartingClass: "opacity-0 -translate-y-1",
					popupEndingClass: "opacity-0",
					get trigger() {
						return (() => {
							const __nsh_hv11 = _$element("view");
							_$bindProp(__nsh_hv11, "testID", () => props.testID);
							_$bindProp(__nsh_hv11, "accessibilityLabel", () => name());
							_$bindProp(__nsh_hv11, "accessibilityValue", () => ({ text: current()?.label ?? "" }));
							_$prop(__nsh_hv11, "onLayout", (event) => triggerWidth.set(event.bounds.size.width));
							_$bindProp(__nsh_hv11, "class", () => `${triggerClass()} group ${isOpen() ? "border-ring" : "border-input"}`);
							_$insert(__nsh_hv11, [() => valueText(), _$component(ChevronIcon, { get open() {
								return isOpen();
							} })]);
							return __nsh_hv11;
						})();
					},
					get children() {
						return (() => {
							const __nsh_hv12 = _$element("scroll");
							_$prop(__nsh_hv12, "class", "shrink");
							_$prop(__nsh_hv12, "scrollbar", false);
							_$insert(__nsh_hv12, _$each(() => props.items, (item) => _$component(__MorphMenuItem, {
								get disabled() {
									return item().disabled;
								},
								get checked() {
									return item().value === props.value;
								},
								get indicator() {
									return (() => {
										const __nsh_hv13 = _$element("view");
										return __nsh_hv13;
									})();
								},
								indicatorClass: "hidden",
								get testID() {
									return props.testID ? `${props.testID}-item-${item().value}` : undefined;
								},
								onSelect: () => props.onChange?.(item().value),
								class: `mx-2 rounded-[3px] ${CONTINUOUS} px-2 py-2.5 hover:bg-hover focus:bg-hover disabled:opacity-50`,
								get children() {
									return [(() => {
										const __nsh_hv14 = _$element("text");
										_$prop(__nsh_hv14, "class", "text-sm text-(--text-sm) leading-(--leading-20) text-foreground");
										_$insert(__nsh_hv14, () => item().label);
										return __nsh_hv14;
									})(), _$cond(() => item().description, () => (() => {
										const __nsh_hv15 = _$element("text");
										_$prop(__nsh_hv15, "class", "text-xs text-(--text-xs) text-muted-foreground");
										_$insert(__nsh_hv15, () => item().description);
										return __nsh_hv15;
									})())];
								}
							}), (item) => item.value));
							return __nsh_hv12;
						})();
					}
				}), () => (() => {
					const __nsh_hv10 = _$element("view");
					_$bindProp(__nsh_hv10, "testID", () => props.testID);
					_$bindProp(__nsh_hv10, "accessibilityLabel", () => name());
					_$bindProp(__nsh_hv10, "accessibilityValue", () => ({ text: current()?.label ?? "" }));
					_$prop(__nsh_hv10, "accessibilityState", { disabled: true });
					_$bindProp(__nsh_hv10, "class", () => `${triggerClass()} border-input opacity-50`);
					_$insert(__nsh_hv10, [() => valueText(), _$component(ChevronIcon, { open: false })]);
					return __nsh_hv10;
				})()),
				_$cond(() => isMobileSheet, () => (() => {
					const __nsh_hv16 = _$element("view");
					_$prop(__nsh_hv16, "class", "absolute left-0 top-0 size-0");
					_$prop(__nsh_hv16, "style", { pointerEvents: "box-none" });
					_$insert(__nsh_hv16, _$component(__MorphSheet, {
						get open() {
							return sheetOpen() && !props.disabled;
						},
						side: "bottom",
						closeOnSwipe: true,
						get accessibilityLabel() {
							return name();
						},
						backdropClass: "bg-scrim",
						popupClass: "w-full items-center px-3 pt-2",
						get popupStyle() {
							return { paddingBottom: Math.max(12, (__morphSafeArea().bottom || 0) + 8) };
						},
						onOpenChange: ({ open: next }) => {
							if (!next) sheetOpen.set(false);
						},
						get children() {
							return (() => {
								const __nsh_hv17 = _$element("view");
								_$bindProp(__nsh_hv17, "testID", () => props.testID ? `${props.testID}-sheet` : undefined);
								_$prop(__nsh_hv17, "class", `w-full max-w-[560px] max-h-80 overflow-hidden ${DIALOG_CORNERS} border border-line-faint bg-dialog py-2`);
								_$bindProp(__nsh_hv17, "style", () => ({ boxShadow: popupShadow() }));
								const __nsh_hv20 = _$element("scroll");
								_$prop(__nsh_hv20, "class", "shrink");
								_$prop(__nsh_hv20, "role", "listbox");
								_$bindProp(__nsh_hv20, "accessibilityLabel", () => name());
								_$insert(__nsh_hv20, _$each(() => props.items, (item) => _$component(__MorphPress, {
									role: "option",
									get disabled() {
										return item().disabled;
									},
									get selected() {
										return item().value === props.value;
									},
									get accessibilityLabel() {
										return item().label;
									},
									get accessibilityState() {
										return {
											selected: item().value === props.value,
											disabled: Boolean(item().disabled)
										};
									},
									get testID() {
										return props.testID ? `${props.testID}-item-${item().value}` : undefined;
									},
									onPress: () => {
										if (item().disabled) return;
										props.onChange?.(item().value);
										sheetOpen.set(false);
									},
									class: `mx-2 min-h-11 justify-center rounded-[9px] ${CONTINUOUS} px-3 py-2 hover:bg-hover active:bg-press selected:bg-selection disabled:opacity-50`,
									get children() {
										return [(() => {
											const __nsh_hv21 = _$element("text");
											_$prop(__nsh_hv21, "class", "text-sm text-(--text-sm) leading-(--leading-20) text-foreground");
											_$insert(__nsh_hv21, () => item().label);
											return __nsh_hv21;
										})(), _$cond(() => item().description, () => (() => {
											const __nsh_hv22 = _$element("text");
											_$prop(__nsh_hv22, "class", "text-xs text-(--text-xs) text-muted-foreground");
											_$insert(__nsh_hv22, () => item().description);
											return __nsh_hv22;
										})())];
									}
								}), (item) => item.value));
								_$append(__nsh_hv17, __nsh_hv20);
								_$insert(__nsh_hv17, _$cond(() => name(), () => (() => {
									const __nsh_hv18 = _$element("view");
									_$prop(__nsh_hv18, "class", "border-b border-line-faint px-4 pb-2 pt-1");
									const __nsh_hv19 = _$element("text");
									_$prop(__nsh_hv19, "class", "text-xs text-(--text-xs) font-medium text-muted-foreground");
									_$insert(__nsh_hv19, () => name());
									_$append(__nsh_hv18, __nsh_hv19);
									return __nsh_hv18;
								})()), __nsh_hv20);
								return __nsh_hv17;
							})();
						}
					}));
					return __nsh_hv16;
				})())
			]);
			return __nsh_hv8;
		})();
	}
	/* ---------- SagRule & Tabs ---------- */
	const SAG_GLIDE_MS = 320;
	const SAG_GLIDE_EASE = __morphEasing.bezier(.3, .7, .2, 1);
	const SAG_TRAVEL_DEPTH = .55;
	const SAG_DEPTH = 3;
	const SAG_SPAN = .7;
	const SAG_STEPS = 48;
	const SAG_PROFILE = Array.from({ length: SAG_STEPS + 1 }, (_, k) => {
		const u = -1 + 2 * k / SAG_STEPS;
		return [u, (1 - u * u) ** 2];
	});
	const TAB_REVEAL_MARGIN = 16;
	const TAB_OVERFLOW_SLACK = .5;
	function sagHalf(size) {
		return Math.max(16, size * SAG_SPAN);
	}
	function tabRevealOffset(box, viewport, content, offset) {
		const max = Math.max(0, content - viewport);
		const clamp = (value) => Math.min(max, Math.max(0, value));
		if (!(viewport > 0) || max <= 0) return 0;
		if (box.w > viewport) return clamp(box.x);
		if (box.w + TAB_REVEAL_MARGIN * 2 > viewport) return clamp(box.x - (viewport - box.w) / 2);
		const start = box.x - TAB_REVEAL_MARGIN;
		const end = box.x + box.w + TAB_REVEAL_MARGIN;
		if (box.x < offset) return clamp(start);
		if (box.x + box.w > offset + viewport) return clamp(end - viewport);
		return clamp(offset);
	}
	function createSag(center, half, depth) {
		const at = __morphAnimatedValue(0);
		const span = __morphAnimatedValue(__morphUntracked(half));
		const deep = __morphAnimatedValue(0);
		let shown = false;
		__morphEffect(() => {
			const c = center();
			const h = half();
			__morphUntracked(() => {
				const duration = motionMs(SAG_GLIDE_MS);
				if (c === null) {
					if (shown) void deep.timing(0, {
						duration,
						easing: SAG_GLIDE_EASE
					});
					shown = false;
					return;
				}
				if (!shown) {
					at.set(c);
					span.set(h);
					void deep.timing(depth, {
						duration,
						easing: SAG_GLIDE_EASE
					});
					shown = true;
					return;
				}
				void at.timing(c, {
					duration,
					easing: SAG_GLIDE_EASE
				});
				void span.timing(h, {
					duration,
					easing: SAG_GLIDE_EASE
				});
				if (duration > 0) {
					void deep.keyframes([
						{
							offset: 0,
							value: depth
						},
						{
							offset: .4,
							value: depth * SAG_TRAVEL_DEPTH,
							easing: "easeOut"
						},
						{
							offset: 1,
							value: depth,
							easing: "easeInOut"
						}
					], { duration });
				}
			});
		});
		__morphCleanup(() => {
			for (const value of [
				at,
				span,
				deep
			]) void value.stop();
		});
		return {
			at,
			span,
			deep
		};
	}
	function dipGradient(cx, half) {
		const blue = String(token("blue") ?? token("primary") ?? "#3f6793");
		const gradient = cx.createLinearGradient(-half, 0, half, 0);
		gradient.addColorStop(0, withAlpha(blue, 0));
		gradient.addColorStop(.5, withAlpha(blue, 1));
		gradient.addColorStop(1, withAlpha(blue, 0));
		return gradient;
	}
	function SagRule(props) {
		const depth = __morphUntracked(() => props.depth ?? SAG_DEPTH);
		const y = __morphUntracked(() => props.line ?? .7);
		const sag = createSag(props.center, () => props.half, depth);
		return _$component(__MorphCanvas, {
			accessibilityElementsHidden: true,
			get class() {
				return props.class;
			},
			style: { pointerEvents: "none" },
			draw: (cx, size) => {
				const far = size.width + 64;
				const point = (u, across) => [sag.span.mul(u), sag.deep.mul(across).add(y)];
				cx.beginPath();
				cx.rect(0, 0, size.width, size.height);
				cx.clip();
				cx.translate(sag.at, 0);
				cx.lineCap = "round";
				cx.lineJoin = "round";
				cx.lineWidth = 1;
				cx.strokeStyle = String(token("line-soft") ?? "#39587b24");
				cx.beginPath();
				cx.moveTo(-far, y);
				for (const [u, across] of SAG_PROFILE) {
					const [px, py] = point(u, across);
					cx.lineTo(px, py);
				}
				cx.lineTo(far * 2, y);
				cx.stroke();
				cx.lineWidth = 1.4;
				cx.globalAlpha = sag.deep.div(depth);
				cx.strokeStyle = dipGradient(cx, props.half);
				cx.beginPath();
				SAG_PROFILE.forEach(([u, across], index) => {
					const [px, py] = point(u, across);
					if (index === 0) cx.moveTo(px, py);
					else cx.lineTo(px, py);
				});
				cx.stroke();
			}
		});
	}
	function SegmentedTabs(props) {
		return (() => {
			const __nsh_hv23 = _$element("view");
			_$prop(__nsh_hv23, "role", "tablist");
			_$bindProp(__nsh_hv23, "accessibilityLabel", () => props.accessibilityLabel);
			_$bindProp(__nsh_hv23, "class", () => `flex-row items-center ${CONTROL_CORNERS} bg-muted p-1 ${props.class ?? ""}`);
			_$bindProp(__nsh_hv23, "testID", () => props.testID);
			_$insert(__nsh_hv23, _$each(() => props.items, (item) => _$component(__MorphPress, {
				role: "tab",
				get selected() {
					return props.value === item().id;
				},
				get disabled() {
					return item().disabled;
				},
				get accessibilityLabel() {
					return item().label;
				},
				get testID() {
					return item().testID ?? (props.testID ? `${props.testID}-${item().id}` : undefined);
				},
				class: `flex-1 min-h-9 flex-row items-center justify-center gap-1.5 ${CONTROL_CORNERS} px-2.5 selected:bg-card disabled:opacity-50`,
				onPress: () => !item().disabled && props.onChange(item().id),
				get children() {
					return [(() => {
						const __nsh_hv24 = _$element("text");
						_$bindProp(__nsh_hv24, "class", () => `text-sm text-(--text-sm) font-medium ${props.value === item().id ? "text-foreground" : "text-muted-foreground"}`);
						_$insert(__nsh_hv24, () => item().label);
						return __nsh_hv24;
					})(), _$cond(() => item().count !== undefined && item().count !== "", () => (() => {
						const __nsh_hv25 = _$element("text");
						_$prop(__nsh_hv25, "class", "font-mono text-xs text-(--text-xs) text-muted-foreground");
						_$insert(__nsh_hv25, () => String(item().count));
						return __nsh_hv25;
					})())];
				}
			}), (item) => item.id));
			return __nsh_hv23;
		})();
	}
	function LineTabs(props) {
		const narrow = () => props.narrow ?? __morphWindowSize().width < 380;
		const boxes = __morphSignal({});
		const viewport = __morphSignal(0);
		const content = __morphSignal(0);
		const scrollerReady = __morphSignal(0);
		let offset = 0;
		let scroller;
		let laidOut = false;
		const scrolls = __morphComputed(() => viewport() > 0 && content() > viewport() + TAB_OVERFLOW_SLACK);
		const current = () => boxes()[props.value] ?? null;
		const maxOffset = () => Math.max(0, __morphUntracked(content) - __morphUntracked(viewport));
		const setBox = (id, event) => {
			const box = {
				x: event.bounds.origin.x,
				w: event.bounds.size.width
			};
			const old = __morphUntracked(boxes)[id];
			if (!old || old.x !== box.x || old.w !== box.w) {
				boxes.set({
					...__morphUntracked(boxes),
					[id]: box
				});
			}
		};
		const reveal = (id, animated) => {
			const box = __morphUntracked(boxes)[id];
			if (!box || !scroller || !__morphUntracked(scrolls)) return;
			const next = tabRevealOffset(box, __morphUntracked(viewport), __morphUntracked(content), Math.min(offset, maxOffset()));
			if (Math.abs(next - offset) <= TAB_OVERFLOW_SLACK) return;
			scroller.scrollTo({
				x: next,
				animated: animated && !__morphUntracked(__morphReduceMotion)
			});
			offset = next;
		};
		let shown = null;
		__morphEffect(() => {
			const value = props.value;
			const box = boxes()[value];
			const room = viewport();
			content();
			scrolls();
			scrollerReady();
			if (!box || room <= 0) return;
			const moved = shown !== null && shown !== value;
			shown = value;
			__morphUntracked(() => reveal(value, moved));
		});
		const setViewport = (event) => {
			const w = event.bounds.size.width;
			if (w !== __morphUntracked(viewport)) viewport.set(w);
		};
		const Options = () => (() => {
			const __nsh_hv26 = _$element("view");
			_$prop(__nsh_hv26, "class", "relative grow shrink-0 flex-row items-center");
			_$prop(__nsh_hv26, "style", { paddingBottom: 6 });
			_$prop(__nsh_hv26, "onLayout", (event) => {
				const w = event.bounds.size.width;
				if (w !== __morphUntracked(content)) content.set(w);
			});
			_$insert(__nsh_hv26, [_$each(() => props.items, (item) => (() => {
				const __nsh_hv27 = _$element("view");
				_$prop(__nsh_hv27, "role", "tab");
				_$bindProp(__nsh_hv27, "accessibilityLabel", () => item().label);
				_$bindProp(__nsh_hv27, "accessibilityState", () => ({
					selected: props.value === item().id,
					disabled: Boolean(item().disabled)
				}));
				_$bindProp(__nsh_hv27, "disabled", () => item().disabled);
				_$bindProp(__nsh_hv27, "testID", () => item().testID ?? (props.testID ? `${props.testID}-${item().id}` : undefined));
				_$prop(__nsh_hv27, "onPress", () => !item().disabled && props.onChange(item().id));
				_$prop(__nsh_hv27, "onFocus", () => reveal(item().id, true));
				_$prop(__nsh_hv27, "onLayout", (event) => setBox(item().id, event));
				_$prop(__nsh_hv27, "class", `group h-9 shrink-0 flex-row items-center justify-center ${CONTROL_CORNERS} transition-colors duration-180 focus-visible:bg-hover disabled:opacity-50`);
				const __nsh_hv28 = _$element("view");
				_$bindProp(__nsh_hv28, "class", () => `h-9 flex-row items-center justify-center gap-1.5 ${narrow() ? "px-2" : "px-3"}`);
				const __nsh_hv29 = _$element("text");
				_$bindProp(__nsh_hv29, "class", () => `${narrow() ? "text-xs text-(--text-xs) leading-(--leading-16-8)" : "text-sm text-(--text-sm) leading-(--leading-19-6)"} font-medium transition-colors duration-120 ${props.value === item().id ? "text-ink" : "text-muted-foreground group-hover:text-foreground"}`);
				_$prop(__nsh_hv29, "style", { numberOfLines: 1 });
				_$insert(__nsh_hv29, () => item().label);
				_$append(__nsh_hv28, __nsh_hv29);
				_$insert(__nsh_hv28, _$cond(() => item().count !== undefined && item().count !== "", () => (() => {
					const __nsh_hv30 = _$element("text");
					_$prop(__nsh_hv30, "class", "font-mono text-xs text-(--text-xs) text-muted-foreground");
					_$insert(__nsh_hv30, () => String(item().count));
					return __nsh_hv30;
				})()));
				_$append(__nsh_hv27, __nsh_hv28);
				return __nsh_hv27;
			})(), (item) => item.id), _$component(SagRule, {
				center: () => current() ? current().x + current().w / 2 : null,
				get half() {
					return sagHalf(Math.min(current()?.w ?? 38, 64));
				},
				class: "absolute bottom-0 left-0 right-0 h-[7px]"
			})]);
			return __nsh_hv26;
		})();
		return (() => {
			const __nsh_hv31 = _$element("view");
			_$bindProp(__nsh_hv31, "class", () => `relative flex-row items-center self-start max-w-full ${props.class ?? ""}`);
			_$prop(__nsh_hv31, "role", "tablist");
			_$bindProp(__nsh_hv31, "accessibilityLabel", () => props.accessibilityLabel);
			_$bindProp(__nsh_hv31, "testID", () => props.testID);
			_$insert(__nsh_hv31, _$cond(() => scrolls(), () => (() => {
				const __nsh_hv33 = _$element("scroll");
				_$prop(__nsh_hv33, "horizontal", true);
				_$prop(__nsh_hv33, "scrollbar", false);
				_$prop(__nsh_hv33, "keyboardShouldPersistTaps", "handled");
				_$bindProp(__nsh_hv33, "testID", () => props.testID ? `${props.testID}-scroll` : undefined);
				_$prop(__nsh_hv33, "class", "-mb-[6px] min-w-0 shrink grow");
				_$prop(__nsh_hv33, "contentClass", "grow");
				_$prop(__nsh_hv33, "scrollEventThrottle", 16);
				_$prop(__nsh_hv33, "ref", (node) => {
					scroller = node;
					offset = 0;
					laidOut = false;
				});
				_$prop(__nsh_hv33, "onLayout", (event) => {
					setViewport(event);
					if (!laidOut) {
						laidOut = true;
						scrollerReady.update((n) => n + 1);
					}
				});
				_$prop(__nsh_hv33, "onScroll", (event) => {
					offset = event.offset.x;
				});
				_$insert(__nsh_hv33, _$component(Options, {}));
				return __nsh_hv33;
			})(), () => (() => {
				const __nsh_hv32 = _$element("view");
				_$prop(__nsh_hv32, "class", "-mb-[6px] min-w-0 shrink grow flex-row overflow-hidden");
				_$prop(__nsh_hv32, "ref", () => {
					scroller = undefined;
					offset = 0;
				});
				_$prop(__nsh_hv32, "onLayout", setViewport);
				_$insert(__nsh_hv32, _$component(Options, {}));
				return __nsh_hv32;
			})()));
			return __nsh_hv31;
		})();
	}
	function Tabs(props) {
		return _$cond(() => props.variant === "segmented", () => _$component(SegmentedTabs, props), () => _$component(LineTabs, props));
	}
	/* ---------- Checkbox, Progress, Empty, Media ---------- */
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
					const __nsh_hv34 = _$element("view");
					_$bindProp(__nsh_hv34, "class", () => `size-5 rounded-full border items-center justify-center ${props.checked ? "bg-primary border-primary" : "border-line"}`);
					_$insert(__nsh_hv34, _$cond(() => props.checked, () => _$clone(__nsh_ht0)));
					return __nsh_hv34;
				})(), (() => {
					const __nsh_hv35 = _$element("text");
					_$bindProp(__nsh_hv35, "class", () => `flex-1 text-(--text-sm) ${props.checked ? "text-muted-foreground" : "text-foreground"}`);
					_$insert(__nsh_hv35, () => props.label);
					return __nsh_hv35;
				})()];
			}
		});
	}
	function Progress(props) {
		return (() => {
			const __nsh_hv36 = _$element("view");
			_$bindProp(__nsh_hv36, "class", () => `h-1 rounded-full overflow-hidden bg-muted ${props.class ?? ""}`);
			_$bindProp(__nsh_hv36, "testID", () => props.testID);
			const __nsh_hv37 = _$element("view");
			_$prop(__nsh_hv37, "class", "h-full rounded-full bg-primary");
			_$bindProp(__nsh_hv37, "style", () => ({ width: `${100 * Math.min(1, Math.max(0, props.value || 0))}%` }));
			_$append(__nsh_hv36, __nsh_hv37);
			return __nsh_hv36;
		})();
	}
	function Empty(props) {
		return (() => {
			const __nsh_hv38 = _$element("text");
			_$bindProp(__nsh_hv38, "class", () => `text-center p-6 text-(--text-sm) text-muted-foreground ${props.class ?? ""}`);
			_$bindProp(__nsh_hv38, "testID", () => props.testID);
			_$insert(__nsh_hv38, () => props.title);
			return __nsh_hv38;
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
		Select,
		Tabs,
		Checkbox,
		Progress,
		Empty,
		theme: () => appearance(),
		token
	};
})();
const Button = __morphUI.Button;
const Empty = __morphUI.Empty;
const Input = __morphUI.Input;
const Select = __morphUI.Select;
const Tabs = __morphUI.Tabs;
const token = __morphUI.token;
import { batch, computed, host, locale, mount, reduceMotion, signal, untracked, windowSize } from "nsh";
import { Button as Pressable, Slider, Tooltip } from "nsh/base";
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
				const __nsh_hv39 = _$element("text");
				_$prop(__nsh_hv39, "class", "text-xs text-(--text-xs) leading-(--leading-17-4) text-foreground");
				_$insert(__nsh_hv39, () => props.text);
				return __nsh_hv39;
			})();
		}
	});
}
/** Console's `Fader` (`components/shared/Fader.tsx`) + `RequestFader`. */
function RequestFader(props) {
	const percent = () => Math.min(100, Math.max(0, props.position));
	return (() => {
		const __nsh_hv40 = _$element("view");
		_$prop(__nsh_hv40, "class", "min-w-0 flex-1 gap-1.5");
		_$prop(__nsh_hv40, "style", { flexBasis: 200 });
		const __nsh_hv41 = _$element("view");
		_$prop(__nsh_hv41, "class", "flex-row items-baseline justify-between gap-2");
		const __nsh_hv42 = _$element("text");
		_$prop(__nsh_hv42, "class", "text-xs text-(--text-xs) text-muted-foreground");
		_$insert(__nsh_hv42, () => props.label);
		const __nsh_hv43 = _$element("text");
		_$prop(__nsh_hv43, "class", `${MONO} text-(--text-13) font-medium text-foreground`);
		_$bindProp(__nsh_hv43, "testID", () => `${props.testID}-value`);
		_$insert(__nsh_hv43, () => props.readout);
		_$append(__nsh_hv41, __nsh_hv42);
		_$append(__nsh_hv41, __nsh_hv43);
		const __nsh_hv44 = _$element("view");
		_$prop(__nsh_hv44, "class", "relative w-full overflow-hidden rounded-(--radius-control) border border-input bg-muted transition-colors duration-120 hover:border-ink/32");
		const __nsh_hv45 = _$element("view");
		_$prop(__nsh_hv45, "class", "absolute inset-0");
		_$prop(__nsh_hv45, "style", { pointerEvents: "none" });
		_$prop(__nsh_hv45, "accessibilityElementsHidden", true);
		_$prop(__nsh_hv45, "importantForAccessibility", "no-hide-descendants");
		const __nsh_hv46 = _$element("view");
		_$prop(__nsh_hv46, "class", "absolute inset-y-0 left-0 rounded-(--radius-control) bg-foreground/12");
		_$bindProp(__nsh_hv46, "style", () => ({
			width: `${percent()}%`,
			minWidth: FADER_MIN_FILL
		}));
		const __nsh_hv47 = _$clone(__nsh_ht1);
		_$append(__nsh_hv46, __nsh_hv47);
		_$append(__nsh_hv45, __nsh_hv46);
		_$append(__nsh_hv44, __nsh_hv45);
		_$insert(__nsh_hv44, _$component(Slider, {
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
		_$append(__nsh_hv40, __nsh_hv41);
		_$append(__nsh_hv40, __nsh_hv44);
		return __nsh_hv40;
	})();
}
/** Console's `ObserveSection variant="boxed"` (`components/observe/parts.tsx`). */
function BoxedSection(props) {
	const pad = () => props.flush ? 0 : props.padding ?? 16;
	return (() => {
		const __nsh_hv48 = _$element("view");
		_$prop(__nsh_hv48, "class", "rounded-(--radius-card) border border-line-soft bg-paper/70");
		_$bindProp(__nsh_hv48, "style", () => ({ padding: pad() }));
		_$bindProp(__nsh_hv48, "testID", () => props.testID);
		_$insert(__nsh_hv48, () => props.children);
		return __nsh_hv48;
	})();
}
function CostBar(props) {
	const part = (value) => props.model.cost > 0 ? value / props.model.cost : 0;
	return (() => {
		const __nsh_hv49 = _$element("view");
		_$prop(__nsh_hv49, "accessibilityElementsHidden", true);
		_$bindProp(__nsh_hv49, "class", () => `h-2.5 flex-row overflow-hidden rounded-full bg-foreground/8 ${props.class ?? ""}`);
		const __nsh_hv50 = _$element("view");
		_$prop(__nsh_hv50, "class", "flex-row transition-all");
		_$bindProp(__nsh_hv50, "style", () => ({
			width: `${Math.round(props.width * 1e3) / 10}%`,
			...glideStyle()
		}));
		const __nsh_hv51 = _$element("view");
		_$prop(__nsh_hv51, "class", "bg-primary");
		_$bindProp(__nsh_hv51, "style", () => ({
			flexGrow: part(props.model.parts.input),
			flexBasis: 0
		}));
		const __nsh_hv52 = _$element("view");
		_$prop(__nsh_hv52, "class", "bg-blue-light");
		_$bindProp(__nsh_hv52, "style", () => ({
			flexGrow: part(props.model.parts.cached),
			flexBasis: 0
		}));
		const __nsh_hv53 = _$element("view");
		_$prop(__nsh_hv53, "class", "bg-blue-lighter");
		_$bindProp(__nsh_hv53, "style", () => ({
			flexGrow: part(props.model.parts.output),
			flexBasis: 0
		}));
		_$append(__nsh_hv50, __nsh_hv51);
		_$append(__nsh_hv50, __nsh_hv52);
		_$append(__nsh_hv50, __nsh_hv53);
		_$append(__nsh_hv49, __nsh_hv50);
		return __nsh_hv49;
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
		const __nsh_hv54 = _$element("view");
		_$prop(__nsh_hv54, "class", "min-w-0 flex-1 gap-2");
		const __nsh_hv55 = _$element("view");
		_$prop(__nsh_hv55, "class", "flex-row items-center gap-3 pl-11");
		const __nsh_hv56 = _$element("text");
		_$prop(__nsh_hv56, "class", `${LABEL} min-w-0 flex-1`);
		_$insert(__nsh_hv56, () => t("map_title"));
		_$append(__nsh_hv55, __nsh_hv56);
		const __nsh_hv57 = _$element("view");
		_$prop(__nsh_hv57, "class", "flex-row gap-1.5");
		const __nsh_hv58 = _$element("view");
		_$prop(__nsh_hv58, "class", "relative w-10");
		_$bindProp(__nsh_hv58, "style", () => ({ height: wide() ? 340 : 260 }));
		_$prop(__nsh_hv58, "accessibilityElementsHidden", true);
		_$insert(__nsh_hv58, _$each(() => scales().output.ticks, (tick) => (() => {
			const __nsh_hv59 = _$element("text");
			_$prop(__nsh_hv59, "class", `${MONO} absolute right-0 text-(--text-11) text-muted-foreground`);
			_$bindProp(__nsh_hv59, "style", () => ({ top: (1 - logPosition(tick(), scales().output.low, scales().output.high)) * plot().h - 7 }));
			_$insert(__nsh_hv59, () => `$${tick()}`);
			return __nsh_hv59;
		})(), (tick) => String(tick)));
		const __nsh_hv60 = _$element("view");
		_$prop(__nsh_hv60, "class", "relative min-w-0 flex-1 border-b border-l border-line");
		_$bindProp(__nsh_hv60, "style", () => ({ height: wide() ? 340 : 260 }));
		_$prop(__nsh_hv60, "onLayout", ({ bounds }) => {
			const next = {
				w: Math.round(bounds.size.width),
				h: Math.round(bounds.size.height)
			};
			if (next.w !== plot().w || next.h !== plot().h) plot.set(next);
		});
		_$prop(__nsh_hv60, "testID", "models-map");
		_$insert(__nsh_hv60, _$cond(() => plot().w > 0, () => [
			_$each(() => scales().output.ticks, (tick) => (() => {
				const __nsh_hv61 = _$element("view");
				_$prop(__nsh_hv61, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv61, "class", "absolute left-0 right-0 h-px bg-line-faint");
				_$bindProp(__nsh_hv61, "style", () => ({ top: (1 - logPosition(tick(), scales().output.low, scales().output.high)) * plot().h }));
				return __nsh_hv61;
			})(), (tick) => `y${tick}`),
			_$each(() => scales().input.ticks, (tick) => (() => {
				const __nsh_hv62 = _$element("view");
				_$prop(__nsh_hv62, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv62, "class", "absolute bottom-0 top-0 w-px bg-line-faint");
				_$bindProp(__nsh_hv62, "style", () => ({ left: logPosition(tick(), scales().input.low, scales().input.high) * plot().w }));
				return __nsh_hv62;
			})(), (tick) => `x${tick}`),
			_$cond(() => !!selected(), () => [(() => {
				const __nsh_hv63 = _$element("view");
				_$prop(__nsh_hv63, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv63, "class", "absolute left-0 border-t border-dashed border-primary transition-all");
				_$bindProp(__nsh_hv63, "style", () => ({
					top: 0,
					width: dotX(selected()),
					transform: [{ translateY: dotY(selected()) }],
					...glideStyle()
				}));
				return __nsh_hv63;
			})(), (() => {
				const __nsh_hv64 = _$element("view");
				_$prop(__nsh_hv64, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv64, "class", "absolute bottom-0 border-l border-dashed border-primary transition-all");
				_$bindProp(__nsh_hv64, "style", () => ({
					left: 0,
					height: plot().h - dotY(selected()),
					transform: [{ translateX: dotX(selected()) }],
					...glideStyle()
				}));
				return __nsh_hv64;
			})()]),
			_$each(() => library().all.filter((model) => model.long && shown(model)), (model) => (() => {
				const __nsh_hv65 = _$element("view");
				_$prop(__nsh_hv65, "accessibilityElementsHidden", true);
				_$prop(__nsh_hv65, "class", "absolute left-0 top-0 rounded-full border border-dashed");
				_$bindProp(__nsh_hv65, "style", () => ({
					width: DOT + 3,
					height: DOT + 3,
					borderColor: groupColor(model().group),
					transform: [{ translateX: logPosition(model().input, scales().input.low, scales().input.high) * plot().w - (DOT + 3) / 2 }, { translateY: (1 - logPosition(model().output, scales().output.low, scales().output.high)) * plot().h - (DOT + 3) / 2 }]
				}));
				_$bindProp(__nsh_hv65, "testID", () => `models-ghost-${model().id}`);
				return __nsh_hv65;
			})(), (model) => `ghost:${model.id}`),
			_$each(() => library().all, (model) => {
				const on = () => model().id === selected()?.id;
				return (() => {
					const __nsh_hv66 = _$element("view");
					_$prop(__nsh_hv66, "class", "absolute left-0 top-0 transition");
					_$bindProp(__nsh_hv66, "style", () => ({
						width: DOT_BOX,
						height: DOT_BOX,
						opacity: shown(model()) ? 1 : .12,
						zIndex: on() ? 3 : shown(model()) ? 1 : 0,
						transform: [{ translateX: dotX(model()) - DOT_BOX / 2 }, { translateY: dotY(model()) - DOT_BOX / 2 }],
						...glideStyle()
					}));
					_$insert(__nsh_hv66, _$component(Pressable, {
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
								const __nsh_hv67 = _$element("view");
								_$bindProp(__nsh_hv67, "class", () => `rounded-full ${on() ? "border-2 border-card" : ""}`);
								_$bindProp(__nsh_hv67, "style", () => ({
									width: on() ? DOT_SELECTED : DOT,
									height: on() ? DOT_SELECTED : DOT,
									backgroundColor: groupColor(model().group),
									boxShadow: on() ? `0 0 0 2px ${String(token("primary") ?? "#2563eb")}` : undefined
								}));
								return __nsh_hv67;
							})();
						}
					}));
					return __nsh_hv66;
				})();
			}, (model) => model.id),
			_$cond(() => !!selected(), () => [
				(() => {
					const __nsh_hv68 = _$element("view");
					_$prop(__nsh_hv68, "accessibilityElementsHidden", true);
					_$prop(__nsh_hv68, "class", "absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5 transition-transform");
					_$bindProp(__nsh_hv68, "style", () => ({
						transform: [{ translateX: -44 }, { translateY: dotY(selected()) - 10 }],
						...glideStyle(),
						zIndex: 4
					}));
					const __nsh_hv69 = _$element("text");
					_$prop(__nsh_hv69, "class", `${MONO} text-(--text-11) font-medium text-primary-foreground`);
					_$prop(__nsh_hv69, "testID", "models-cross-output");
					_$insert(__nsh_hv69, () => formatRate(selected().rates.output));
					_$append(__nsh_hv68, __nsh_hv69);
					return __nsh_hv68;
				})(),
				(() => {
					const __nsh_hv70 = _$element("view");
					_$prop(__nsh_hv70, "accessibilityElementsHidden", true);
					_$prop(__nsh_hv70, "class", "absolute left-0 top-0 rounded-md bg-primary px-1.5 py-0.5 transition-transform");
					_$bindProp(__nsh_hv70, "style", () => ({
						transform: [{ translateX: dotX(selected()) - 20 }, { translateY: plot().h + 4 }],
						...glideStyle(),
						zIndex: 4
					}));
					const __nsh_hv71 = _$element("text");
					_$prop(__nsh_hv71, "class", `${MONO} text-(--text-11) font-medium text-primary-foreground`);
					_$prop(__nsh_hv71, "testID", "models-cross-input");
					_$insert(__nsh_hv71, () => formatRate(selected().rates.input));
					_$append(__nsh_hv70, __nsh_hv71);
					return __nsh_hv70;
				})(),
				(() => {
					const __nsh_hv72 = _$element("view");
					_$prop(__nsh_hv72, "accessibilityElementsHidden", true);
					_$prop(__nsh_hv72, "class", "absolute left-0 top-0 rounded bg-card/90 px-1 transition-transform");
					_$bindProp(__nsh_hv72, "style", () => ({
						transform: [{ translateX: dotX(selected()) > plot().w * .7 ? dotX(selected()) - 150 : dotX(selected()) + 12 }, { translateY: dotY(selected()) - 24 }],
						...glideStyle(),
						zIndex: 4,
						pointerEvents: "none"
					}));
					const __nsh_hv73 = _$element("text");
					_$prop(__nsh_hv73, "class", `${MONO} text-xs text-(--text-xs) font-medium text-foreground`);
					_$prop(__nsh_hv73, "style", { numberOfLines: 1 });
					_$insert(__nsh_hv73, () => selected().name);
					_$append(__nsh_hv72, __nsh_hv73);
					return __nsh_hv72;
				})()
			])
		]));
		_$append(__nsh_hv57, __nsh_hv58);
		_$append(__nsh_hv57, __nsh_hv60);
		const __nsh_hv74 = _$element("view");
		_$prop(__nsh_hv74, "class", "relative ml-[46px] h-5");
		_$prop(__nsh_hv74, "accessibilityElementsHidden", true);
		_$insert(__nsh_hv74, _$each(() => scales().input.ticks, (tick) => (() => {
			const __nsh_hv75 = _$element("text");
			_$prop(__nsh_hv75, "class", `${MONO} absolute top-0 text-(--text-11) text-muted-foreground`);
			_$bindProp(__nsh_hv75, "style", () => ({ left: logPosition(tick(), scales().input.low, scales().input.high) * plot().w - 10 }));
			_$insert(__nsh_hv75, () => `$${tick()}`);
			return __nsh_hv75;
		})(), (tick) => String(tick)));
		_$append(__nsh_hv54, __nsh_hv55);
		_$append(__nsh_hv54, __nsh_hv57);
		_$append(__nsh_hv54, __nsh_hv74);
		return __nsh_hv54;
	})();
	/* ---------- the model looked at ---------- */
	const renderReadout = () => (() => {
		const __nsh_hv76 = _$element("view");
		_$prop(__nsh_hv76, "class", "gap-4");
		_$bindProp(__nsh_hv76, "style", () => wide() ? { width: 320 } : undefined);
		_$prop(__nsh_hv76, "testID", "models-selected");
		const __nsh_hv77 = _$element("view");
		_$prop(__nsh_hv77, "class", "gap-1");
		const __nsh_hv78 = _$element("view");
		_$prop(__nsh_hv78, "class", "flex-row items-center gap-1.5");
		const __nsh_hv79 = _$element("view");
		_$prop(__nsh_hv79, "accessibilityElementsHidden", true);
		_$prop(__nsh_hv79, "class", "size-2 rounded-full");
		_$bindProp(__nsh_hv79, "style", () => ({ backgroundColor: groupColor(selected().group) }));
		const __nsh_hv80 = _$element("text");
		_$prop(__nsh_hv80, "class", "text-xs text-(--text-xs) text-subtle");
		_$insert(__nsh_hv80, () => providerName(selected().provider));
		_$append(__nsh_hv78, __nsh_hv79);
		_$append(__nsh_hv78, __nsh_hv80);
		const __nsh_hv81 = _$element("text");
		_$prop(__nsh_hv81, "class", `${MONO} text-xl text-(--text-xl) font-medium tracking-[-0.4px] text-foreground`);
		_$prop(__nsh_hv81, "role", "header");
		_$prop(__nsh_hv81, "style", { numberOfLines: 1 });
		_$prop(__nsh_hv81, "testID", "models-selected-name");
		_$insert(__nsh_hv81, () => selected().name);
		_$append(__nsh_hv77, __nsh_hv78);
		_$append(__nsh_hv77, __nsh_hv81);
		const __nsh_hv82 = _$element("view");
		_$prop(__nsh_hv82, "class", "gap-1.5");
		const __nsh_hv83 = _$element("view");
		_$prop(__nsh_hv83, "class", "self-start");
		_$bindProp(__nsh_hv83, "tooltip", () => _$component(Tip, { get text() {
			return t("request_cost");
		} }));
		const __nsh_hv84 = _$element("text");
		_$prop(__nsh_hv84, "class", `${MONO} font-semibold tracking-[-0.055em] text-foreground`);
		_$bindProp(__nsh_hv84, "style", () => ({
			fontSize: wide() ? 64 : 52,
			lineHeight: wide() ? 58 : 48
		}));
		_$prop(__nsh_hv84, "testID", "models-selected-cost");
		_$insert(__nsh_hv84, () => formatCost(selected().cost));
		_$append(__nsh_hv83, __nsh_hv84);
		const __nsh_hv85 = _$element("text");
		_$prop(__nsh_hv85, "class", "text-xs text-(--text-xs) leading-(--leading-18) text-muted-foreground");
		_$prop(__nsh_hv85, "testID", "models-selected-note");
		_$insert(__nsh_hv85, () => selected().long ? t("note_long", {
			tokens: formatTokens(selected().tiers[0]?.max),
			rate: formatRate(selected().rates.input),
			base: formatRate(selected().input)
		}) : selected().tiers.length > 0 ? t("note_tiered", {
			tokens: formatTokens(selected().tiers[0]?.max),
			rate: formatRate(selected().tiers[1]?.input),
			base: formatRate(selected().input)
		}) : t("note_flat"));
		_$append(__nsh_hv82, __nsh_hv83);
		_$append(__nsh_hv82, __nsh_hv85);
		const __nsh_hv86 = _$element("view");
		_$prop(__nsh_hv86, "class", "gap-2");
		_$insert(__nsh_hv86, _$each(() => [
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
			const __nsh_hv87 = _$element("view");
			_$prop(__nsh_hv87, "class", "flex-row items-baseline gap-3");
			const __nsh_hv88 = _$element("text");
			_$prop(__nsh_hv88, "class", "min-w-0 flex-1 text-sm text-(--text-sm) text-subtle");
			_$insert(__nsh_hv88, () => item().label);
			const __nsh_hv89 = _$element("text");
			_$prop(__nsh_hv89, "class", `${MONO} text-xs text-(--text-xs) text-muted-foreground`);
			_$insert(__nsh_hv89, () => t("per_million", { rate: formatRate(item().rate) }));
			const __nsh_hv90 = _$element("text");
			_$prop(__nsh_hv90, "class", `${MONO} w-18 text-right text-sm text-(--text-sm) text-foreground`);
			_$bindProp(__nsh_hv90, "testID", () => `models-selected-${item().key}`);
			_$insert(__nsh_hv90, () => formatCost(item().cost));
			_$append(__nsh_hv87, __nsh_hv88);
			_$append(__nsh_hv87, __nsh_hv89);
			_$append(__nsh_hv87, __nsh_hv90);
			return __nsh_hv87;
		})(), (item) => item.key));
		const __nsh_hv91 = _$element("view");
		_$prop(__nsh_hv91, "class", "flex-row gap-4 border-t border-line-soft pt-3.5");
		const __nsh_hv92 = _$element("view");
		_$prop(__nsh_hv92, "class", "flex-1 gap-1");
		const __nsh_hv93 = _$element("text");
		_$prop(__nsh_hv93, "class", LABEL);
		_$insert(__nsh_hv93, () => t("context"));
		const __nsh_hv94 = _$element("text");
		_$prop(__nsh_hv94, "class", "text-base text-(--text-base) font-semibold text-foreground");
		_$insert(__nsh_hv94, () => formatTokens(selected().context));
		_$append(__nsh_hv92, __nsh_hv93);
		_$append(__nsh_hv92, __nsh_hv94);
		const __nsh_hv95 = _$element("view");
		_$prop(__nsh_hv95, "class", "flex-1 gap-1");
		const __nsh_hv96 = _$element("text");
		_$prop(__nsh_hv96, "class", LABEL);
		_$insert(__nsh_hv96, () => t("rank"));
		const __nsh_hv97 = _$element("text");
		_$prop(__nsh_hv97, "class", "text-base text-(--text-base) font-semibold text-foreground");
		_$prop(__nsh_hv97, "testID", "models-selected-rank");
		_$insert(__nsh_hv97, () => library().ranks.has(selected().id) ? t("rank_of", {
			rank: library().ranks.get(selected().id),
			total: total()
		}) : t("rank_older"));
		_$append(__nsh_hv95, __nsh_hv96);
		_$append(__nsh_hv95, __nsh_hv97);
		_$append(__nsh_hv91, __nsh_hv92);
		_$append(__nsh_hv91, __nsh_hv95);
		_$append(__nsh_hv76, __nsh_hv77);
		_$append(__nsh_hv76, __nsh_hv82);
		_$append(__nsh_hv76, __nsh_hv86);
		_$append(__nsh_hv76, __nsh_hv91);
		_$insert(__nsh_hv76, _$component(CostBar, {
			get model() {
				return selected();
			},
			width: 1
		}), __nsh_hv86);
		return __nsh_hv76;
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
						const __nsh_hv98 = _$element("text");
						_$prop(__nsh_hv98, "class", `${MONO} w-6 text-(--text-11) text-muted-foreground`);
						_$insert(__nsh_hv98, () => library().ranks.has(model().id) ? String(library().ranks.get(model().id)).padStart(2, "0") : "··");
						return __nsh_hv98;
					})(),
					(() => {
						const __nsh_hv99 = _$element("view");
						_$prop(__nsh_hv99, "class", "min-w-0 flex-row items-center gap-2");
						_$prop(__nsh_hv99, "style", {
							flexGrow: 1.3,
							flexBasis: 0
						});
						const __nsh_hv100 = _$element("view");
						_$prop(__nsh_hv100, "accessibilityElementsHidden", true);
						_$prop(__nsh_hv100, "class", "size-2 shrink-0 rounded-full");
						_$bindProp(__nsh_hv100, "style", () => ({ backgroundColor: groupColor(model().group) }));
						const __nsh_hv101 = _$element("view");
						_$prop(__nsh_hv101, "class", "min-w-0 shrink gap-0.5");
						const __nsh_hv102 = _$element("text");
						_$prop(__nsh_hv102, "class", `${MONO} text-sm text-(--text-sm) text-foreground`);
						_$prop(__nsh_hv102, "style", { numberOfLines: 1 });
						_$insert(__nsh_hv102, () => model().name);
						_$append(__nsh_hv101, __nsh_hv102);
						_$insert(__nsh_hv101, _$cond(() => !wide(), () => (() => {
							const __nsh_hv103 = _$element("text");
							_$prop(__nsh_hv103, "class", `${MONO} text-(--text-11) text-muted-foreground`);
							_$prop(__nsh_hv103, "style", { numberOfLines: 1 });
							_$insert(__nsh_hv103, () => `${formatRate(model().rates.input)} · ${formatRate(model().rates.output)}`);
							return __nsh_hv103;
						})()));
						_$append(__nsh_hv99, __nsh_hv100);
						_$append(__nsh_hv99, __nsh_hv101);
						return __nsh_hv99;
					})(),
					_$cond(() => wide(), () => [
						(() => {
							const __nsh_hv104 = _$element("view");
							_$prop(__nsh_hv104, "class", "min-w-0");
							_$prop(__nsh_hv104, "style", {
								flexGrow: 2,
								flexBasis: 0
							});
							_$insert(__nsh_hv104, _$component(CostBar, {
								get model() {
									return model();
								},
								get width() {
									return barWidth(model());
								}
							}));
							return __nsh_hv104;
						})(),
						(() => {
							const __nsh_hv105 = _$element("text");
							_$prop(__nsh_hv105, "class", `${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`);
							_$insert(__nsh_hv105, () => formatTimes(model().cost, library().cheapest));
							return __nsh_hv105;
						})(),
						(() => {
							const __nsh_hv106 = _$element("text");
							_$prop(__nsh_hv106, "class", `${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`);
							_$insert(__nsh_hv106, () => formatRate(model().rates.input));
							return __nsh_hv106;
						})(),
						(() => {
							const __nsh_hv107 = _$element("text");
							_$prop(__nsh_hv107, "class", `${MONO} w-16 text-right text-xs text-(--text-xs) text-subtle`);
							_$insert(__nsh_hv107, () => formatRate(model().rates.output));
							return __nsh_hv107;
						})(),
						(() => {
							const __nsh_hv108 = _$element("text");
							_$prop(__nsh_hv108, "class", `${MONO} w-14 text-right text-xs text-(--text-xs) text-muted-foreground`);
							_$insert(__nsh_hv108, () => formatTokens(model().context));
							return __nsh_hv108;
						})()
					]),
					(() => {
						const __nsh_hv109 = _$element("text");
						_$prop(__nsh_hv109, "class", `${MONO} w-20 text-right text-sm text-(--text-sm) font-medium text-foreground`);
						_$insert(__nsh_hv109, () => formatCost(model().cost));
						return __nsh_hv109;
					})()
				];
			}
		});
	};
	const pinnedShown = () => !!selected() && !inRows(selected().id);
	return (() => {
		const __nsh_hv110 = _$element("view");
		_$prop(__nsh_hv110, "class", "flex-1 bg-card");
		_$prop(__nsh_hv110, "testID", "models-page");
		const __nsh_hv111 = _$element("view");
		_$prop(__nsh_hv111, "class", "flex-row items-center justify-between gap-2 border-b border-line-soft py-2");
		_$bindProp(__nsh_hv111, "style", () => ({
			height: CHROME_BAR_HEIGHT,
			paddingHorizontal: gutterX()
		}));
		const __nsh_hv112 = _$element("text");
		_$prop(__nsh_hv112, "role", "header");
		_$prop(__nsh_hv112, "class", "min-w-0 flex-1 pb-[2.4px] pt-[0.4px] text-xl text-(--text-xl) font-normal leading-(--leading-22-8) tracking-[-0.6px] text-foreground");
		_$insert(__nsh_hv112, () => t("title"));
		_$append(__nsh_hv111, __nsh_hv112);
		_$insert(__nsh_hv111, _$component(Button, {
			variant: "plain",
			size: "sm",
			get label() {
				return refreshing() ? t("refreshing") : t("refresh");
			},
			get disabled() {
				return refreshing();
			},
			onPress: triggerRefresh,
			testID: "models-refresh"
		}));
		const __nsh_hv113 = _$element("scroll");
		_$prop(__nsh_hv113, "class", "flex-1");
		const __nsh_hv114 = _$element("view");
		_$bindProp(__nsh_hv114, "style", () => ({
			rowGap: pageGap(),
			paddingTop: pageTop(),
			paddingHorizontal: gutterX(),
			paddingBottom: gutterY()
		}));
		_$insert(__nsh_hv114, [_$cond(() => !!error(), () => (() => {
			const __nsh_hv115 = _$element("view");
			_$prop(__nsh_hv115, "class", "rounded-(--radius-card) border border-danger/40 bg-close px-4 py-3");
			const __nsh_hv116 = _$element("text");
			_$prop(__nsh_hv116, "class", "text-xs text-(--text-xs) text-danger");
			_$prop(__nsh_hv116, "testID", "models-error");
			_$insert(__nsh_hv116, () => error());
			_$append(__nsh_hv115, __nsh_hv116);
			return __nsh_hv115;
		})()), _$cond(() => models().length > 0, () => [
			(() => {
				const __nsh_hv117 = _$element("view");
				_$prop(__nsh_hv117, "class", "flex-row flex-wrap items-end gap-x-6 gap-y-3");
				_$prop(__nsh_hv117, "testID", "models-request");
				const __nsh_hv118 = _$element("view");
				_$bindProp(__nsh_hv118, "class", () => `gap-2 ${wide() ? CONTROL_COLUMN : "w-full"}`);
				const __nsh_hv119 = _$element("text");
				_$prop(__nsh_hv119, "class", "text-xs text-(--text-xs) text-muted-foreground");
				_$insert(__nsh_hv119, () => t("request"));
				_$append(__nsh_hv118, __nsh_hv119);
				_$insert(__nsh_hv118, _$component(Select, {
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
				const __nsh_hv120 = _$element("view");
				_$prop(__nsh_hv120, "class", "min-w-0 flex-1 flex-row flex-wrap gap-x-5 gap-y-3");
				_$prop(__nsh_hv120, "style", { flexBasis: FADERS_WIDTH });
				_$insert(__nsh_hv120, [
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
				_$append(__nsh_hv117, __nsh_hv118);
				_$append(__nsh_hv117, __nsh_hv120);
				return __nsh_hv117;
			})(),
			(() => {
				const __nsh_hv121 = _$element("view");
				_$prop(__nsh_hv121, "class", "gap-3");
				_$prop(__nsh_hv121, "testID", "models-filter");
				const __nsh_hv122 = _$element("view");
				_$prop(__nsh_hv122, "class", "flex-row flex-wrap items-center gap-x-6 gap-y-3");
				_$insert(__nsh_hv122, [_$component(Select, {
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
				}), _$component(Input, {
					type: "search",
					get size() {
						return controlSize();
					},
					class: "min-w-0 grow shrink basis-[200px]",
					get value() {
						return query();
					},
					onChange: ({ value }) => query.set(value),
					get placeholder() {
						return t("search");
					},
					get clearLabel() {
						return t("clear");
					},
					testID: "models-search"
				})]);
				const __nsh_hv123 = _$element("view");
				_$prop(__nsh_hv123, "class", "w-full flex-row flex-wrap gap-1.5");
				_$prop(__nsh_hv123, "role", "tablist");
				_$bindProp(__nsh_hv123, "accessibilityLabel", () => t("provider"));
				_$prop(__nsh_hv123, "testID", "models-provider");
				_$insert(__nsh_hv123, _$each(() => [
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
								const __nsh_hv124 = _$element("view");
								_$prop(__nsh_hv124, "accessibilityElementsHidden", true);
								_$prop(__nsh_hv124, "class", "size-2 rounded-full");
								_$bindProp(__nsh_hv124, "style", () => ({ backgroundColor: groupColor(id()) }));
								return __nsh_hv124;
							})()),
							(() => {
								const __nsh_hv125 = _$element("text");
								_$prop(__nsh_hv125, "class", "text-xs text-(--text-xs) text-foreground");
								_$insert(__nsh_hv125, () => id() === "all" ? t("provider_all") : id() === OTHER_GROUP ? t("provider_other") : providerName(id()));
								return __nsh_hv125;
							})(),
							(() => {
								const __nsh_hv126 = _$element("text");
								_$prop(__nsh_hv126, "class", `${MONO} text-xs text-(--text-xs) text-muted-foreground`);
								_$insert(__nsh_hv126, () => String(counts()[id()] ?? 0));
								return __nsh_hv126;
							})()
						];
					}
				}), (id) => id));
				_$append(__nsh_hv121, __nsh_hv122);
				_$append(__nsh_hv121, __nsh_hv123);
				return __nsh_hv121;
			})(),
			_$cond(() => !!selected(), () => [_$component(BoxedSection, {
				get padding() {
					return wide() ? 22 : 16;
				},
				testID: "models-hero",
				get children() {
					return (() => {
						const __nsh_hv127 = _$element("view");
						_$bindProp(__nsh_hv127, "class", () => wide() ? "flex-row" : "");
						_$bindProp(__nsh_hv127, "style", () => wide() ? { columnGap: 26 } : { rowGap: 22 });
						_$insert(__nsh_hv127, [() => renderReadout(), () => renderMap()]);
						return __nsh_hv127;
					})();
				}
			}), _$component(BoxedSection, {
				flush: true,
				testID: "models-list",
				get children() {
					return [
						(() => {
							const __nsh_hv128 = _$element("view");
							_$prop(__nsh_hv128, "class", "flex-row items-center gap-3 border-b border-line-soft px-5 py-1");
							const __nsh_hv129 = _$element("text");
							_$prop(__nsh_hv129, "class", `${LABEL} min-w-0 flex-1`);
							_$prop(__nsh_hv129, "testID", "models-shown");
							_$insert(__nsh_hv129, () => library().rows.length === total() ? t("count", { count: total() }) : t("count_of", {
								count: library().rows.length,
								total: total()
							}));
							_$append(__nsh_hv128, __nsh_hv129);
							_$insert(__nsh_hv128, _$component(Tabs, {
								narrow: true,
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
							return __nsh_hv128;
						})(),
						_$cond(() => pinnedShown(), () => (() => {
							const __nsh_hv130 = _$element("view");
							_$prop(__nsh_hv130, "class", "border-b border-line-soft px-2 py-1");
							_$insert(__nsh_hv130, () => renderRow(() => selected(), true));
							return __nsh_hv130;
						})()),
						_$cond(() => library().rows.length > 0, () => (() => {
							const __nsh_hv133 = _$element("view");
							_$prop(__nsh_hv133, "class", "px-2 py-1");
							_$prop(__nsh_hv133, "testID", "models-rows");
							_$insert(__nsh_hv133, _$each(() => library().rows, (model) => renderRow(model), (model) => model.id));
							return __nsh_hv133;
						})(), () => (() => {
							const __nsh_hv131 = _$element("view");
							_$prop(__nsh_hv131, "class", "px-5 py-8");
							const __nsh_hv132 = _$element("text");
							_$prop(__nsh_hv132, "class", "text-center text-sm text-(--text-sm) text-muted-foreground");
							_$prop(__nsh_hv132, "testID", "models-none");
							_$insert(__nsh_hv132, () => t("none"));
							_$append(__nsh_hv131, __nsh_hv132);
							return __nsh_hv131;
						})()),
						(() => {
							const __nsh_hv134 = _$element("view");
							_$prop(__nsh_hv134, "class", "flex-row flex-wrap items-center gap-x-4 gap-y-1 border-t border-line-soft px-5 py-2.5");
							_$prop(__nsh_hv134, "accessibilityElementsHidden", true);
							_$insert(__nsh_hv134, _$each(() => [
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
								const __nsh_hv135 = _$element("view");
								_$prop(__nsh_hv135, "class", "flex-row items-center gap-1.5");
								const __nsh_hv136 = _$element("view");
								_$bindProp(__nsh_hv136, "class", () => `h-1.5 w-3.5 rounded-full ${item().fill}`);
								const __nsh_hv137 = _$element("text");
								_$prop(__nsh_hv137, "class", "text-xs text-(--text-xs) text-muted-foreground");
								_$insert(__nsh_hv137, () => item().label);
								_$append(__nsh_hv135, __nsh_hv136);
								_$append(__nsh_hv135, __nsh_hv137);
								return __nsh_hv135;
							})(), (item) => item.key));
							return __nsh_hv134;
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
		_$append(__nsh_hv113, __nsh_hv114);
		_$append(__nsh_hv110, __nsh_hv111);
		_$append(__nsh_hv110, __nsh_hv113);
		return __nsh_hv110;
	})();
}
mount(ModelsCanvas);

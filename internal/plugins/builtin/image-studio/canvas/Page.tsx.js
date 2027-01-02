// precompiled:0.10.1:8ef9dc3e1bc59964af46e662719e7e65da442df43c9587c1c5296e387732774f
import { element as _$element, append as _$append, insert as _$insert, prop as _$prop, bindProp as _$bindProp, component as _$component, cond as _$cond, each as _$each, template as _$template, clone as _$clone } from "nsh:rt";
const __nsh_ht0 = _$template([
	"text",
	{ class: "text-(--text-xs) text-primary-foreground" },
	"✓"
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
const Card = __morphUI.Card;
const Empty = __morphUI.Empty;
const Input = __morphUI.Input;
const Tabs = __morphUI.Tabs;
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
		const __nsh_hv39 = _$element("scroll");
		_$prop(__nsh_hv39, "class", "flex-1 bg-background");
		_$prop(__nsh_hv39, "contentClass", "items-center p-4 pb-8");
		_$prop(__nsh_hv39, "testID", "image-studio-page");
		const __nsh_hv40 = _$element("view");
		_$prop(__nsh_hv40, "class", "w-full max-w-[1120px] gap-4");
		const __nsh_hv41 = _$element("view");
		_$prop(__nsh_hv41, "class", "flex-row flex-wrap items-center justify-between gap-3");
		const __nsh_hv42 = _$element("view");
		_$prop(__nsh_hv42, "class", "min-w-0 flex-1 gap-0.5");
		const __nsh_hv43 = _$element("text");
		_$prop(__nsh_hv43, "class", "text-(--text-lg) font-semibold text-foreground");
		_$insert(__nsh_hv43, () => tr("Image Studio", "图像工作室"));
		const __nsh_hv44 = _$element("text");
		_$prop(__nsh_hv44, "class", "text-(--text-xs) text-muted-foreground");
		_$prop(__nsh_hv44, "testID", "image-studio-route");
		_$insert(__nsh_hv44, () => routeStatus().configured ? `${routeStatus().provider || "llm"} / ${routeStatus().model || ""}${routeStatus().profile ? ` (${tr("profile", "配置")}: ${routeStatus().profile})` : ""}` : tr("No image model configured — set the Image route in Settings › Models", "尚未配置图像模型 — 请在 设置 › 模型路由 中指定 Image 路由"));
		_$append(__nsh_hv42, __nsh_hv43);
		_$append(__nsh_hv42, __nsh_hv44);
		const __nsh_hv45 = _$element("view");
		_$prop(__nsh_hv45, "class", "flex-row items-center gap-2");
		_$insert(__nsh_hv45, [_$component(Button, {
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
		_$append(__nsh_hv41, __nsh_hv42);
		_$append(__nsh_hv41, __nsh_hv45);
		const __nsh_hv49 = _$element("view");
		_$prop(__nsh_hv49, "class", "flex-row flex-wrap items-center gap-3");
		_$insert(__nsh_hv49, [_$component(Tabs, {
			get items() {
				return [
					{
						id: "all",
						label: tr("All", "全部"),
						count: items().length
					},
					{
						id: "generate",
						label: tr("Generated", "生成"),
						count: generatedCount()
					},
					{
						id: "edit",
						label: tr("Edited", "改图"),
						count: editedCount()
					}
				];
			},
			get value() {
				return filter();
			},
			onChange: (id) => filter.set(id),
			testID: "image-studio-filter"
		}), _$component(Input, {
			type: "search",
			size: "sm",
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
		_$append(__nsh_hv40, __nsh_hv41);
		_$append(__nsh_hv40, __nsh_hv49);
		_$insert(__nsh_hv40, [_$cond(() => !!error(), () => _$component(Card, {
			class: "border-danger/40 bg-close p-3",
			get children() {
				return (() => {
					const __nsh_hv46 = _$element("text");
					_$prop(__nsh_hv46, "class", "text-(--text-xs) text-danger");
					_$prop(__nsh_hv46, "testID", "image-studio-error");
					_$insert(__nsh_hv46, () => error());
					return __nsh_hv46;
				})();
			}
		})), _$cond(() => inChat(), () => _$component(Card, {
			class: "gap-3 p-4",
			testID: "image-studio-composer",
			get children() {
				return [(() => {
					const __nsh_hv47 = _$element("text");
					_$prop(__nsh_hv47, "class", LABEL);
					_$insert(__nsh_hv47, () => tr("Quick Studio Prompt", "在当前对话发起生成 / 改图"));
					return __nsh_hv47;
				})(), (() => {
					const __nsh_hv48 = _$element("view");
					_$prop(__nsh_hv48, "class", "flex-row flex-wrap items-center gap-2");
					_$insert(__nsh_hv48, [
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
					return __nsh_hv48;
				})()];
			}
		}))], __nsh_hv49);
		_$insert(__nsh_hv40, _$cond(() => visible().length > 0, () => (() => {
			const __nsh_hv50 = _$element("view");
			_$bindProp(__nsh_hv50, "class", () => wide() ? "flex-row items-start gap-4" : "gap-4");
			const __nsh_hv51 = _$element("view");
			_$prop(__nsh_hv51, "class", "min-w-0 flex-1 gap-2.5");
			_$prop(__nsh_hv51, "testID", "image-studio-list");
			_$insert(__nsh_hv51, _$each(() => visible(), (item) => {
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
								const __nsh_hv52 = _$element("view");
								_$prop(__nsh_hv52, "class", "flex-row flex-wrap items-center justify-between gap-2");
								const __nsh_hv53 = _$element("view");
								_$prop(__nsh_hv53, "class", "flex-row items-center gap-2");
								const __nsh_hv54 = _$element("view");
								_$bindProp(__nsh_hv54, "class", () => `rounded-full px-2 py-0.5 ${isEdit() ? "bg-warn-soft" : "bg-primary/14"}`);
								const __nsh_hv55 = _$element("text");
								_$bindProp(__nsh_hv55, "class", () => `font-mono text-(--text-11) font-medium ${isEdit() ? "text-warn" : "text-primary"}`);
								_$insert(__nsh_hv55, () => isEdit() ? tr("EDIT", "改图") : tr("GEN", "生成"));
								_$append(__nsh_hv54, __nsh_hv55);
								const __nsh_hv56 = _$element("text");
								_$prop(__nsh_hv56, "class", `${MONO} text-(--text-xs) text-muted-foreground`);
								_$insert(__nsh_hv56, () => item().id);
								_$append(__nsh_hv53, __nsh_hv54);
								_$append(__nsh_hv53, __nsh_hv56);
								const __nsh_hv57 = _$element("text");
								_$prop(__nsh_hv57, "class", `${MONO} text-(--text-11) text-muted-foreground`);
								_$insert(__nsh_hv57, () => formatTime(item().created_at));
								_$append(__nsh_hv52, __nsh_hv53);
								_$append(__nsh_hv52, __nsh_hv57);
								return __nsh_hv52;
							})(),
							_$cond(() => !!item().prompt, () => (() => {
								const __nsh_hv58 = _$element("text");
								_$prop(__nsh_hv58, "class", "text-(--text-sm) font-medium text-foreground");
								_$insert(__nsh_hv58, () => item().prompt);
								return __nsh_hv58;
							})()),
							(() => {
								const __nsh_hv59 = _$element("view");
								_$prop(__nsh_hv59, "class", "flex-row flex-wrap items-center gap-x-3 gap-y-1");
								const __nsh_hv60 = _$element("text");
								_$prop(__nsh_hv60, "class", `${MONO} truncate text-(--text-xs) text-subtle`);
								_$insert(__nsh_hv60, () => item().path);
								const __nsh_hv61 = _$element("text");
								_$prop(__nsh_hv61, "class", `${MONO} text-(--text-11) text-muted-foreground`);
								_$insert(__nsh_hv61, () => `${formatBytes(item().bytes)} · ${item().model || item().mime_type}`);
								_$append(__nsh_hv59, __nsh_hv60);
								_$append(__nsh_hv59, __nsh_hv61);
								return __nsh_hv59;
							})()
						];
					}
				});
			}, (item) => item.id));
			_$append(__nsh_hv50, __nsh_hv51);
			_$insert(__nsh_hv50, _$cond(() => !!selected(), () => _$component(Card, {
				class: "gap-3.5 p-4",
				get style() {
					return wide() ? { width: 360 } : undefined;
				},
				testID: "image-studio-detail",
				get children() {
					return [
						(() => {
							const __nsh_hv62 = _$element("view");
							_$prop(__nsh_hv62, "class", "gap-1");
							const __nsh_hv63 = _$element("text");
							_$prop(__nsh_hv63, "class", LABEL);
							_$insert(__nsh_hv63, () => tr("Selected Image", "图片详情与谱系"));
							const __nsh_hv64 = _$element("view");
							_$prop(__nsh_hv64, "selectable", true);
							const __nsh_hv65 = _$element("text");
							_$prop(__nsh_hv65, "class", `${MONO} text-(--text-sm) font-semibold text-foreground`);
							_$prop(__nsh_hv65, "testID", "image-studio-detail-id");
							_$insert(__nsh_hv65, () => selected().id);
							_$append(__nsh_hv64, __nsh_hv65);
							_$append(__nsh_hv62, __nsh_hv63);
							_$append(__nsh_hv62, __nsh_hv64);
							return __nsh_hv62;
						})(),
						(() => {
							const __nsh_hv66 = _$element("view");
							_$prop(__nsh_hv66, "class", "gap-1");
							const __nsh_hv67 = _$element("text");
							_$prop(__nsh_hv67, "class", LABEL);
							_$insert(__nsh_hv67, () => tr("Local Path", "保存路径"));
							const __nsh_hv68 = _$element("view");
							_$prop(__nsh_hv68, "selectable", true);
							_$prop(__nsh_hv68, "class", "rounded-lg border border-line-soft bg-segment p-2");
							const __nsh_hv69 = _$element("text");
							_$prop(__nsh_hv69, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$prop(__nsh_hv69, "testID", "image-studio-detail-path");
							_$insert(__nsh_hv69, () => selected().path);
							_$append(__nsh_hv68, __nsh_hv69);
							_$append(__nsh_hv66, __nsh_hv67);
							_$append(__nsh_hv66, __nsh_hv68);
							return __nsh_hv66;
						})(),
						_$cond(() => Array.isArray(selected().parent_ids) && selected().parent_ids.length > 0, () => (() => {
							const __nsh_hv70 = _$element("view");
							_$prop(__nsh_hv70, "class", "gap-1");
							const __nsh_hv71 = _$element("text");
							_$prop(__nsh_hv71, "class", LABEL);
							_$insert(__nsh_hv71, () => tr("Edited From (Parent)", "父级原图 ID"));
							const __nsh_hv72 = _$element("text");
							_$prop(__nsh_hv72, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$prop(__nsh_hv72, "testID", "image-studio-detail-parent");
							_$insert(__nsh_hv72, () => selected().parent_ids.join(", "));
							_$append(__nsh_hv70, __nsh_hv71);
							_$append(__nsh_hv70, __nsh_hv72);
							return __nsh_hv70;
						})()),
						_$cond(() => !!selected().prompt, () => (() => {
							const __nsh_hv73 = _$element("view");
							_$prop(__nsh_hv73, "class", "gap-1");
							const __nsh_hv74 = _$element("text");
							_$prop(__nsh_hv74, "class", LABEL);
							_$insert(__nsh_hv74, () => tr("Prompt", "输入提示词"));
							const __nsh_hv75 = _$element("view");
							_$prop(__nsh_hv75, "selectable", true);
							const __nsh_hv76 = _$element("text");
							_$prop(__nsh_hv76, "class", "text-(--text-xs) text-foreground");
							_$insert(__nsh_hv76, () => selected().prompt);
							_$append(__nsh_hv75, __nsh_hv76);
							_$append(__nsh_hv73, __nsh_hv74);
							_$append(__nsh_hv73, __nsh_hv75);
							return __nsh_hv73;
						})()),
						_$cond(() => !!selected().revised_prompt, () => (() => {
							const __nsh_hv77 = _$element("view");
							_$prop(__nsh_hv77, "class", "gap-1");
							const __nsh_hv78 = _$element("text");
							_$prop(__nsh_hv78, "class", LABEL);
							_$insert(__nsh_hv78, () => tr("Model Revised Prompt", "模型改写提示词"));
							const __nsh_hv79 = _$element("view");
							_$prop(__nsh_hv79, "selectable", true);
							const __nsh_hv80 = _$element("text");
							_$prop(__nsh_hv80, "class", "text-(--text-xs) text-muted-foreground");
							_$insert(__nsh_hv80, () => selected().revised_prompt);
							_$append(__nsh_hv79, __nsh_hv80);
							_$append(__nsh_hv77, __nsh_hv78);
							_$append(__nsh_hv77, __nsh_hv79);
							return __nsh_hv77;
						})()),
						(() => {
							const __nsh_hv81 = _$element("view");
							_$prop(__nsh_hv81, "class", "flex-row flex-wrap gap-4 border-t border-line-soft pt-3");
							const __nsh_hv82 = _$element("view");
							_$prop(__nsh_hv82, "class", "flex-1 gap-0.5");
							const __nsh_hv83 = _$element("text");
							_$prop(__nsh_hv83, "class", LABEL);
							_$insert(__nsh_hv83, () => tr("Model", "模型"));
							const __nsh_hv84 = _$element("text");
							_$prop(__nsh_hv84, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$insert(__nsh_hv84, () => selected().model ? `${selected().provider || ""}/${selected().model}` : "—");
							_$append(__nsh_hv82, __nsh_hv83);
							_$append(__nsh_hv82, __nsh_hv84);
							const __nsh_hv85 = _$element("view");
							_$prop(__nsh_hv85, "class", "flex-1 gap-0.5");
							const __nsh_hv86 = _$element("text");
							_$prop(__nsh_hv86, "class", LABEL);
							_$insert(__nsh_hv86, () => tr("Format & Size", "格式与大小"));
							const __nsh_hv87 = _$element("text");
							_$prop(__nsh_hv87, "class", `${MONO} text-(--text-xs) text-foreground`);
							_$insert(__nsh_hv87, () => `${selected().mime_type} · ${formatBytes(selected().bytes)}`);
							_$append(__nsh_hv85, __nsh_hv86);
							_$append(__nsh_hv85, __nsh_hv87);
							_$append(__nsh_hv81, __nsh_hv82);
							_$append(__nsh_hv81, __nsh_hv85);
							return __nsh_hv81;
						})()
					];
				}
			})));
			return __nsh_hv50;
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
		_$append(__nsh_hv39, __nsh_hv40);
		return __nsh_hv39;
	})();
}
mount(ImageStudioCanvas);

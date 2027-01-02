// Linked into the page by the compiler. No Console stores, credentials or
// additional host methods are available in this module.
import {
  Canvas as __MorphCanvas,
  cleanup as __morphCleanup,
  computed as __morphComputed,
  createAnimatedValue as __morphAnimatedValue,
  Easing as __morphEasing,
  effect as __morphEffect,
  host as __morphHost,
  platform as __morphPlatform,
  reduceMotion as __morphReduceMotion,
  safeArea as __morphSafeArea,
  Scroll as __MorphScroll,
  setColorScheme as __morphSetScheme,
  setTheme as __morphSetTheme,
  signal as __morphSignal,
  Text as __MorphText,
  untracked as __morphUntracked,
  View as __MorphView,
  windowSize as __morphWindowSize,
} from "nsh";
import {
  Button as __MorphPress,
  Input as __MorphInput,
  Menu as __MorphMenu,
  MenuItem as __MorphMenuItem,
  Sheet as __MorphSheet,
} from "nsh/base";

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
      return [at(0), at(2), at(4), full.length >= 8 ? at(6) / 255 : 1];
    }
    const rgb = /^rgba?\(([^)]+)\)$/i.exec(value)?.[1];
    if (rgb) {
      const parts = rgb.split(/[\s,/]+/).filter(Boolean).map(Number);
      return [parts[0] || 0, parts[1] || 0, parts[2] || 0, parts.length > 3 && Number.isFinite(parts[3]) ? parts[3] : 1];
    }
    return [0, 0, 0, 1];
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
  const motionMs = (ms) => (__morphReduceMotion() ? 0 : ms);

  function popupShadow() {
    const sheen = String(token("sheen") ?? "#ffffffd9");
    const shadow = String(token("solid-shadow") ?? "#182e4826");
    return `inset 0 1px 0 ${sheen}, 0 1px 2px ${withAlpha(shadow, 0.34)}, 0 12px 28px ${withAlpha(shadow, 0.94)}`;
  }

  /* ---------- Vector Canvas icons matching Console geometry ---------- */

  function MagnifierIcon() {
    const size = 15;
    const s = size / 256;
    return (
      <__MorphCanvas
        accessibilityElementsHidden
        class="shrink-0"
        style={{ width: size, height: size, pointerEvents: "none" }}
        draw={(cx) => {
          cx.strokeStyle = String(token("muted-foreground") ?? "#4d6683");
          cx.lineWidth = Math.max(1.25, 16 * s);
          cx.lineCap = "round";
          cx.lineJoin = "round";
          cx.beginPath();
          cx.arc(112 * s, 112 * s, 80 * s, 0, Math.PI * 2);
          cx.moveTo(168.57 * s, 168.57 * s);
          cx.lineTo(224 * s, 224 * s);
          cx.stroke();
        }}
      />
    );
  }

  function ClearIcon() {
    const size = 16;
    const s = size / 24;
    return (
      <__MorphCanvas
        accessibilityElementsHidden
        class="shrink-0"
        style={{ width: size, height: size, pointerEvents: "none" }}
        draw={(cx) => {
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
        }}
      />
    );
  }

  function ChevronIcon(props) {
    const size = 14;
    const s = size / 256;
    return (
      <__MorphCanvas
        accessibilityElementsHidden
        class={`shrink-0 opacity-50 transition duration-180 group-hover:opacity-100 ${props.open ? "rotate-180" : ""}`}
        style={{ width: size, height: size, pointerEvents: "none" }}
        draw={(cx) => {
          cx.strokeStyle = String(token("muted-foreground") ?? "#4d6683");
          cx.lineWidth = Math.max(1.25, 16 * s);
          cx.lineCap = "round";
          cx.lineJoin = "round";
          cx.beginPath();
          cx.moveTo(48 * s, 96 * s);
          cx.lineTo(128 * s, 176 * s);
          cx.lineTo(208 * s, 96 * s);
          cx.stroke();
        }}
      />
    );
  }

  /* ---------- Button & Card ---------- */

  const buttons = {
    primary: [
      "bg-primary border-[0.5px] border-primary-line hover:bg-primary-hover active:bg-primary-press disabled:bg-primary",
      "text-primary-foreground",
    ],
    outlined: [
      "bg-outline-bg border border-line hover:bg-outline-bg-hover hover:border-outline-line-hover active:bg-press disabled:bg-outline-bg disabled:border-line",
      "text-foreground",
    ],
    plain: [
      "hover:bg-hover active:bg-press disabled:bg-transparent",
      "text-subtle group-hover:text-foreground group-disabled:text-subtle",
    ],
    danger: [
      "bg-danger border-[0.5px] border-danger-line hover:bg-danger-hover active:bg-danger-press disabled:bg-danger",
      "text-on-accent",
    ],
  };

  function Button(props) {
    const look = () => buttons[props.variant] ?? buttons.primary;
    const sizeBox = () => (props.size === "sm" ? "min-h-9 px-3 py-1.5" : "min-h-11 px-4 py-2");
    const corners = () => (props.pill ? "rounded-full" : CONTROL_CORNERS);
    return (
      <__MorphPress
        class={`group flex-row items-center justify-center transition-colors duration-180 disabled:opacity-50 ${sizeBox()} ${corners()} ${look()[0]} ${props.class ?? ""}`}
        disabled={props.disabled}
        onPress={props.onPress}
        testID={props.testID}
        accessibilityLabel={props.accessibilityLabel ?? props.label}
      >
        <__MorphText class={`text-sm text-(--text-sm) font-medium ${look()[1]}`}>{props.label}</__MorphText>
      </__MorphPress>
    );
  }

  function Card(props) {
    return (
      <__MorphView
        class={`${CARD_CORNERS} border border-line-faint bg-card ${props.onPress ? "active:bg-hover" : ""} ${props.class ?? ""}`}
        style={props.style}
        onPress={props.onPress}
        testID={props.testID}
      >
        {props.children}
      </__MorphView>
    );
  }

  /* ---------- Input ---------- */

  const CLEAR_SIZES = { md: 32, sm: 28 };
  const CLEAR_RADIUS = { md: 2, sm: 3 };
  const FIELD_TRANSITION = {
    transitionProperty: "colors, box-shadow",
    transitionDuration: 200,
    transitionTimingFunction: "ease-in-out",
  };

  function Input(props) {
    const focused = __morphSignal(false);
    const isSearch = () => props.type === "search";
    const isMultiline = () => Boolean(props.multiline);
    const lines = () => Math.max(1, props.rows ?? (isMultiline() ? 3 : 1));
    const sizeKey = () => (props.size === "sm" ? "sm" : "md");
    const boxSize = () => (sizeKey() === "sm" ? "h-9.5" : "h-11");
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
        boxShadow: `0 0 0 3px ${withAlpha(ring, 0.2)}`,
      };
    };

    return (
      <__MorphView class={`gap-1 ${props.class ?? ""}`}>
        <If when={props.label}>
          <__MorphText class="text-xs text-(--text-xs) font-medium text-subtle">{props.label}</__MorphText>
        </If>
        <__MorphView
          class={`flex-row gap-2 ${pill() ? "rounded-full" : CONTROL_CORNERS} border bg-field ${
            isMultiline() ? "items-start" : `items-center ${boxSize()}`
          } ${isSearch() && !isMultiline() ? (pill() ? "pl-3.5" : "pl-2.5") : ""} ${
            marked() ? "border-danger" : focused() ? "border-ring" : "border-input"
          } ${disabled() ? "bg-transparent opacity-50" : ""}`}
          focusWithinStyle={focusStyle()}
          style={FIELD_TRANSITION}
        >
          <If when={isSearch() && !isMultiline()}>
            <MagnifierIcon />
          </If>
          <__MorphInput
            class={`min-w-0 flex-1 self-stretch ${
              isMultiline()
                ? "p-3 leading-(--leading-18-2)"
                : `${isSearch() ? "pl-0.5" : pill() ? "pl-3.5" : "pl-3"} ${
                    showClear() ? "pr-1" : pill() ? "pr-3.5" : "pr-3"
                  } py-1.5`
            } text-sm text-(--text-sm) text-foreground placeholder:text-placeholder caret-blue`}
            style={isMultiline() ? { minHeight: lines() * 18.2 + 24 } : undefined}
            value={props.value}
            placeholder={props.placeholder}
            multiline={props.multiline}
            readonly={props.readonly || disabled()}
            maxLength={props.maxLength}
            autoCapitalize="none"
            autoCorrect={false}
            accessibilityLabel={props.accessibilityLabel || props.label || props.placeholder}
            testID={props.testID}
            onFocus={() => focused.set(true)}
            onBlur={() => focused.set(false)}
            onChange={props.onChange}
            onSubmit={props.onSubmit}
            submitBehavior={isMultiline() ? undefined : props.submitBehavior}
          />
          <If when={showClear()}>
            <__MorphPress
              onPress={() => {
                props.onChange?.({ value: "" });
                props.onClear?.();
              }}
              accessibilityLabel={props.clearLabel || "Clear"}
              testID={props.testID ? `${props.testID}-clear` : undefined}
              class={`group mr-[5px] items-center justify-center ${
                pill() ? "rounded-full" : CONTINUOUS
              } transition-colors duration-180 hover:bg-hover active:bg-press`}
              style={{
                width: CLEAR_SIZES[sizeKey()],
                height: CLEAR_SIZES[sizeKey()],
                ...(pill() ? {} : { borderRadius: CLEAR_RADIUS[sizeKey()] }),
              }}
            >
              <ClearIcon />
            </__MorphPress>
          </If>
        </__MorphView>
        <If when={props.error || props.hint}>
          <__MorphText class={`text-xs text-(--text-xs) ${props.error ? "text-danger" : "text-muted-foreground"}`}>
            {props.error || props.hint}
          </__MorphText>
        </If>
      </__MorphView>
    );
  }

  /* ---------- Select ---------- */

  function Select(props) {
    const open = __morphSignal(false);
    const sheetOpen = __morphSignal(false);
    const triggerWidth = __morphSignal(0);
    const current = () => (props.items || []).find((item) => item.value === props.value);
    const name = () => props.accessibilityLabel || props.label || props.placeholder;
    const height = () => ({ md: "h-11", sm: "h-9.5", xs: "h-8" })[props.size ?? "md"] ?? "h-11";
    const isOpen = () => (isMobileSheet ? sheetOpen() : open()) && !props.disabled;
    const triggerClass = () =>
      `${height()} flex-row items-center justify-between gap-2 ${CONTROL_CORNERS} border bg-field ${
        props.size === "xs" ? "pl-[9.6px]" : "pl-[12.8px]"
      } pr-2 transition-colors duration-180`;
    const valueText = () => (
      <__MorphText
        class={`flex-1 line-clamp-1 ${
          props.size === "xs" ? "text-xs text-(--text-xs)" : "text-sm text-(--text-sm)"
        } ${current() ? "text-foreground" : "text-placeholder"}`}
      >
        {current()?.label ?? props.placeholder ?? ""}
      </__MorphText>
    );

    const openChange = (next) => {
      if (isMobileSheet) {
        if (next && !props.disabled) sheetOpen.set(true);
        return;
      }
      open.set(next);
    };

    return (
      <__MorphView class={`gap-1 ${props.class ?? ""}`}>
        <If when={props.label}>
          <__MorphText class="text-xs text-(--text-xs) font-medium text-subtle">{props.label}</__MorphText>
        </If>
        <If
          when={!props.disabled}
          else={
            <__MorphView
              testID={props.testID}
              accessibilityLabel={name()}
              accessibilityValue={{ text: current()?.label ?? "" }}
              accessibilityState={{ disabled: true }}
              class={`${triggerClass()} border-input opacity-50`}
            >
              {valueText()}
              <ChevronIcon open={false} />
            </__MorphView>
          }
        >
          <__MorphMenu
            open={isMobileSheet ? false : undefined}
            placement="bottom"
            align="end"
            offset={8}
            onOpenChange={({ open: next }) => openChange(next)}
            popupClass={`min-w-55 max-h-80 ${POPOVER_CORNERS} border border-line-faint bg-dialog py-2 transition duration-120`}
            popupStyle={{
              minWidth: Math.max(220, triggerWidth()),
              boxShadow: popupShadow(),
              transitionTimingFunction: "cubic-bezier(0.2, 0, 0, 1)",
            }}
            popupStartingClass="opacity-0 -translate-y-1"
            popupEndingClass="opacity-0"
            trigger={
              <__MorphView
                testID={props.testID}
                accessibilityLabel={name()}
                accessibilityValue={{ text: current()?.label ?? "" }}
                onLayout={(event) => triggerWidth.set(event.bounds.size.width)}
                class={`${triggerClass()} group ${isOpen() ? "border-ring" : "border-input"}`}
              >
                {valueText()}
                <ChevronIcon open={isOpen()} />
              </__MorphView>
            }
          >
            <__MorphScroll class="shrink" scrollbar={false}>
              <Each of={props.items} key={(item) => item.value}>
                {(item) => (
                  <__MorphMenuItem
                    disabled={item().disabled}
                    checked={item().value === props.value}
                    indicator={<__MorphView />}
                    indicatorClass="hidden"
                    testID={props.testID ? `${props.testID}-item-${item().value}` : undefined}
                    onSelect={() => props.onChange?.(item().value)}
                    class={`mx-2 rounded-[3px] ${CONTINUOUS} px-2 py-2.5 hover:bg-hover focus:bg-hover disabled:opacity-50`}
                  >
                    <__MorphText class="text-sm text-(--text-sm) leading-(--leading-20) text-foreground">
                      {item().label}
                    </__MorphText>
                    <If when={item().description}>
                      <__MorphText class="text-xs text-(--text-xs) text-muted-foreground">
                        {item().description}
                      </__MorphText>
                    </If>
                  </__MorphMenuItem>
                )}
              </Each>
            </__MorphScroll>
          </__MorphMenu>
        </If>
        <If when={isMobileSheet}>
          <__MorphView class="absolute left-0 top-0 size-0" style={{ pointerEvents: "box-none" }}>
            <__MorphSheet
              open={sheetOpen() && !props.disabled}
              side="bottom"
              closeOnSwipe
              accessibilityLabel={name()}
              backdropClass="bg-scrim"
              popupClass="w-full items-center px-3 pt-2"
              popupStyle={{ paddingBottom: Math.max(12, (__morphSafeArea().bottom || 0) + 8) }}
              onOpenChange={({ open: next }) => {
                if (!next) sheetOpen.set(false);
              }}
            >
              <__MorphView
                testID={props.testID ? `${props.testID}-sheet` : undefined}
                class={`w-full max-w-[560px] max-h-80 overflow-hidden ${DIALOG_CORNERS} border border-line-faint bg-dialog py-2`}
                style={{ boxShadow: popupShadow() }}
              >
                <If when={name()}>
                  <__MorphView class="border-b border-line-faint px-4 pb-2 pt-1">
                    <__MorphText class="text-xs text-(--text-xs) font-medium text-muted-foreground">
                      {name()}
                    </__MorphText>
                  </__MorphView>
                </If>
                <__MorphScroll class="shrink" role="listbox" accessibilityLabel={name()}>
                  <Each of={props.items} key={(item) => item.value}>
                    {(item) => (
                      <__MorphPress
                        role="option"
                        disabled={item().disabled}
                        selected={item().value === props.value}
                        accessibilityLabel={item().label}
                        accessibilityState={{
                          selected: item().value === props.value,
                          disabled: Boolean(item().disabled),
                        }}
                        testID={props.testID ? `${props.testID}-item-${item().value}` : undefined}
                        onPress={() => {
                          if (item().disabled) return;
                          props.onChange?.(item().value);
                          sheetOpen.set(false);
                        }}
                        class={`mx-2 min-h-11 justify-center rounded-[9px] ${CONTINUOUS} px-3 py-2 hover:bg-hover active:bg-press selected:bg-selection disabled:opacity-50`}
                      >
                        <__MorphText class="text-sm text-(--text-sm) leading-(--leading-20) text-foreground">
                          {item().label}
                        </__MorphText>
                        <If when={item().description}>
                          <__MorphText class="text-xs text-(--text-xs) text-muted-foreground">
                            {item().description}
                          </__MorphText>
                        </If>
                      </__MorphPress>
                    )}
                  </Each>
                </__MorphScroll>
              </__MorphView>
            </__MorphSheet>
          </__MorphView>
        </If>
      </__MorphView>
    );
  }

  /* ---------- SagRule & Tabs ---------- */

  const SAG_GLIDE_MS = 320;
  const SAG_GLIDE_EASE = __morphEasing.bezier(0.3, 0.7, 0.2, 1);
  const SAG_TRAVEL_DEPTH = 0.55;
  const SAG_DEPTH = 3;
  const SAG_SPAN = 0.7;
  const SAG_STEPS = 48;
  const SAG_PROFILE = Array.from({ length: SAG_STEPS + 1 }, (_, k) => {
    const u = -1 + (2 * k) / SAG_STEPS;
    return [u, (1 - u * u) ** 2];
  });
  const TAB_REVEAL_MARGIN = 16;
  const TAB_OVERFLOW_SLACK = 0.5;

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
          if (shown) void deep.timing(0, { duration, easing: SAG_GLIDE_EASE });
          shown = false;
          return;
        }
        if (!shown) {
          at.set(c);
          span.set(h);
          void deep.timing(depth, { duration, easing: SAG_GLIDE_EASE });
          shown = true;
          return;
        }
        void at.timing(c, { duration, easing: SAG_GLIDE_EASE });
        void span.timing(h, { duration, easing: SAG_GLIDE_EASE });
        if (duration > 0) {
          void deep.keyframes(
            [
              { offset: 0, value: depth },
              { offset: 0.4, value: depth * SAG_TRAVEL_DEPTH, easing: "easeOut" },
              { offset: 1, value: depth, easing: "easeInOut" },
            ],
            { duration },
          );
        }
      });
    });
    __morphCleanup(() => {
      for (const value of [at, span, deep]) void value.stop();
    });
    return { at, span, deep };
  }

  function dipGradient(cx, half) {
    const blue = String(token("blue") ?? token("primary") ?? "#3f6793");
    const gradient = cx.createLinearGradient(-half, 0, half, 0);
    gradient.addColorStop(0, withAlpha(blue, 0));
    gradient.addColorStop(0.5, withAlpha(blue, 1));
    gradient.addColorStop(1, withAlpha(blue, 0));
    return gradient;
  }

  function SagRule(props) {
    const depth = __morphUntracked(() => props.depth ?? SAG_DEPTH);
    const y = __morphUntracked(() => props.line ?? 0.7);
    const sag = createSag(props.center, () => props.half, depth);
    return (
      <__MorphCanvas
        accessibilityElementsHidden
        class={props.class}
        style={{ pointerEvents: "none" }}
        draw={(cx, size) => {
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
        }}
      />
    );
  }

  function SegmentedTabs(props) {
    return (
      <__MorphView
        role="tablist"
        accessibilityLabel={props.accessibilityLabel}
        class={`flex-row items-center ${CONTROL_CORNERS} bg-muted p-1 ${props.class ?? ""}`}
        testID={props.testID}
      >
        <Each of={props.items} key={(item) => item.id}>
          {(item) => (
            <__MorphPress
              role="tab"
              selected={props.value === item().id}
              disabled={item().disabled}
              accessibilityLabel={item().label}
              testID={item().testID ?? (props.testID ? `${props.testID}-${item().id}` : undefined)}
              class={`flex-1 min-h-9 flex-row items-center justify-center gap-1.5 ${CONTROL_CORNERS} px-2.5 selected:bg-card disabled:opacity-50`}
              onPress={() => !item().disabled && props.onChange(item().id)}
            >
              <__MorphText
                class={`text-sm text-(--text-sm) font-medium ${
                  props.value === item().id ? "text-foreground" : "text-muted-foreground"
                }`}
              >
                {item().label}
              </__MorphText>
              <If when={item().count !== undefined && item().count !== ""}>
                <__MorphText class="font-mono text-xs text-(--text-xs) text-muted-foreground">
                  {String(item().count)}
                </__MorphText>
              </If>
            </__MorphPress>
          )}
        </Each>
      </__MorphView>
    );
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
      const box = { x: event.bounds.origin.x, w: event.bounds.size.width };
      const old = __morphUntracked(boxes)[id];
      if (!old || old.x !== box.x || old.w !== box.w) {
        boxes.set({ ...__morphUntracked(boxes), [id]: box });
      }
    };

    const reveal = (id, animated) => {
      const box = __morphUntracked(boxes)[id];
      if (!box || !scroller || !__morphUntracked(scrolls)) return;
      const next = tabRevealOffset(
        box,
        __morphUntracked(viewport),
        __morphUntracked(content),
        Math.min(offset, maxOffset()),
      );
      if (Math.abs(next - offset) <= TAB_OVERFLOW_SLACK) return;
      scroller.scrollTo({ x: next, animated: animated && !__morphUntracked(__morphReduceMotion) });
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

    const Options = () => (
      <__MorphView
        class="relative grow shrink-0 flex-row items-center"
        style={{ paddingBottom: 6 }}
        onLayout={(event) => {
          const w = event.bounds.size.width;
          if (w !== __morphUntracked(content)) content.set(w);
        }}
      >
        <Each of={props.items} key={(item) => item.id}>
          {(item) => (
            <__MorphView
              role="tab"
              accessibilityLabel={item().label}
              accessibilityState={{
                selected: props.value === item().id,
                disabled: Boolean(item().disabled),
              }}
              disabled={item().disabled}
              testID={item().testID ?? (props.testID ? `${props.testID}-${item().id}` : undefined)}
              onPress={() => !item().disabled && props.onChange(item().id)}
              onFocus={() => reveal(item().id, true)}
              onLayout={(event) => setBox(item().id, event)}
              class={`group h-9 shrink-0 flex-row items-center justify-center ${CONTROL_CORNERS} transition-colors duration-180 focus-visible:bg-hover disabled:opacity-50`}
            >
              <__MorphView
                class={`h-9 flex-row items-center justify-center gap-1.5 ${narrow() ? "px-2" : "px-3"}`}
              >
                <__MorphText
                  class={`${
                    narrow()
                      ? "text-xs text-(--text-xs) leading-(--leading-16-8)"
                      : "text-sm text-(--text-sm) leading-(--leading-19-6)"
                  } font-medium transition-colors duration-120 ${
                    props.value === item().id
                      ? "text-ink"
                      : "text-muted-foreground group-hover:text-foreground"
                  }`}
                  style={{ numberOfLines: 1 }}
                >
                  {item().label}
                </__MorphText>
                <If when={item().count !== undefined && item().count !== ""}>
                  <__MorphText class="font-mono text-xs text-(--text-xs) text-muted-foreground">
                    {String(item().count)}
                  </__MorphText>
                </If>
              </__MorphView>
            </__MorphView>
          )}
        </Each>
        <SagRule
          center={() => (current() ? current().x + current().w / 2 : null)}
          half={sagHalf(Math.min(current()?.w ?? 38, 64))}
          class="absolute bottom-0 left-0 right-0 h-[7px]"
        />
      </__MorphView>
    );

    return (
      <__MorphView
        class={`relative flex-row items-center self-start max-w-full ${props.class ?? ""}`}
        role="tablist"
        accessibilityLabel={props.accessibilityLabel}
        testID={props.testID}
      >
        <If
          when={scrolls()}
          else={
            <__MorphView
              class="-mb-[6px] min-w-0 shrink grow flex-row overflow-hidden"
              ref={() => {
                scroller = undefined;
                offset = 0;
              }}
              onLayout={setViewport}
            >
              <Options />
            </__MorphView>
          }
        >
          <__MorphScroll
            horizontal
            scrollbar={false}
            keyboardShouldPersistTaps="handled"
            testID={props.testID ? `${props.testID}-scroll` : undefined}
            class="-mb-[6px] min-w-0 shrink grow"
            contentClass="grow"
            scrollEventThrottle={16}
            ref={(node) => {
              scroller = node;
              offset = 0;
              laidOut = false;
            }}
            onLayout={(event) => {
              setViewport(event);
              if (!laidOut) {
                laidOut = true;
                scrollerReady.update((n) => n + 1);
              }
            }}
            onScroll={(event) => {
              offset = event.offset.x;
            }}
          >
            <Options />
          </__MorphScroll>
        </If>
      </__MorphView>
    );
  }

  function Tabs(props) {
    return (
      <If when={props.variant === "segmented"} else={<LineTabs {...props} />}>
        <SegmentedTabs {...props} />
      </If>
    );
  }

  /* ---------- Checkbox, Progress, Empty, Media ---------- */

  function Checkbox(props) {
    return (
      <__MorphPress
        class={`flex-row items-center gap-3 min-h-11 hover:bg-hover ${props.class ?? ""}`}
        accessibilityLabel={props.label}
        role="checkbox"
        accessibilityState={{ checked: props.checked }}
        disabled={props.disabled}
        testID={props.testID}
        onPress={() => props.onChange(!props.checked)}
      >
        <__MorphView
          class={`size-5 rounded-full border items-center justify-center ${
            props.checked ? "bg-primary border-primary" : "border-line"
          }`}
        >
          <If when={props.checked}>
            <__MorphText class="text-(--text-xs) text-primary-foreground">✓</__MorphText>
          </If>
        </__MorphView>
        <__MorphText
          class={`flex-1 text-(--text-sm) ${props.checked ? "text-muted-foreground" : "text-foreground"}`}
        >
          {props.label}
        </__MorphText>
      </__MorphPress>
    );
  }

  function Progress(props) {
    return (
      <__MorphView class={`h-1 rounded-full overflow-hidden bg-muted ${props.class ?? ""}`} testID={props.testID}>
        <__MorphView
          class="h-full rounded-full bg-primary"
          style={{ width: `${100 * Math.min(1, Math.max(0, props.value || 0))}%` }}
        />
      </__MorphView>
    );
  }

  function Empty(props) {
    return (
      <__MorphText
        class={`text-center p-6 text-(--text-sm) text-muted-foreground ${props.class ?? ""}`}
        testID={props.testID}
      >
        {props.title}
      </__MorphText>
    );
  }

  async function playMedia(kind, source) {
    if (typeof source === "string" && source.startsWith("blob:")) {
      source = await (await fetch(source)).blob();
    }
    // A bridge message is limited to 64 KiB. Split embedded media on base64 boundaries.
    const limit = 8 * 1024 * 1024;
    let src = source;
    if (typeof source !== "string") {
      if (source.size > limit * 0.75) throw new Error("Embedded media exceeds 6 MiB");
      const bytes = new Uint8Array(await source.arrayBuffer());
      const parts = [];
      for (let i = 0; i < bytes.length; i += 12288) {
        parts.push(btoa(String.fromCharCode(...bytes.subarray(i, i + 12288))));
      }
      src = `data:${source.type};base64,${parts.join("")}`;
    }
    if (src.startsWith("data:") && src.length > 60000) {
      if (src.length > limit + 128) throw new Error("Embedded media exceeds 6 MiB");
      for (let i = 0; i < src.length; i += 60000) {
        __morphHost.post(
          "canvas.message",
          JSON.stringify({
            type: "media_play",
            kind,
            src: src.slice(i, i + 60000),
            offset: i,
            more: i + 60000 < src.length,
          }),
        );
      }
      return;
    }
    const message = JSON.stringify({ type: "media_play", kind, src });
    if (message.length > 65536) throw new Error("Media exceeds the Canvas message limit");
    __morphHost.post("canvas.message", message);
  }

  function stopMedia() {
    __morphHost.post("canvas.message", '{"type":"media_stop"}');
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
    token,
  };
})();

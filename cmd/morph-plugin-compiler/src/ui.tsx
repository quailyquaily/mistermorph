// Linked into the page by the compiler. No Console stores, credentials or
// additional host methods are available in this module.
import {
  host as __morphHost, signal as __morphSignal, setTheme as __morphSetTheme,
  setColorScheme as __morphSetScheme, View as __MorphView, Text as __MorphText,
} from "nsh";
import { Button as __MorphPress, Input as __MorphInput } from "nsh/base";

const __morphUI = (() => {
  const appearance = __morphSignal(null);
  __morphHost.on("canvas.message", (raw) => {
    const message = JSON.parse(raw);
    if (message.type !== "init" && message.type !== "appearance") return;
    const next = message.appearance;
    if (!next) return;
    const bottomInset = typeof next.bottomInset === "number" && Number.isFinite(next.bottomInset) && next.bottomInset > 0
      ? next.bottomInset : 0;
    const insetPx = `${bottomInset}px`;
    const vars = next.cssVars ?? {};
    const cssVars = {
      ...vars,
      theme: { ...vars.theme, "bottom-inset": insetPx, "morph-bottom-inset": insetPx },
    };
    __morphSetTheme({ cssVars });
    __morphSetScheme(next.scheme);
    appearance.set({ ...next, bottomInset, cssVars });
  });

  function token(name) {
    const current = appearance();
    return current?.cssVars?.[current.scheme]?.[name] ?? current?.cssVars?.theme?.[name];
  }

  const buttons = {
    primary: ["bg-primary hover:bg-primary-hover active:bg-primary-press", "text-primary-foreground"],
    outlined: ["bg-outline-bg border border-line hover:bg-outline-bg-hover", "text-foreground"],
    plain: ["hover:bg-hover active:bg-press", "text-subtle"],
    danger: ["bg-danger hover:bg-danger-hover active:bg-danger-press", "text-on-accent"],
  };
  function Button(props) {
    const look = () => buttons[props.variant] ?? buttons.primary;
    return (
      <__MorphPress class={`min-h-11 px-4 py-2 rounded-(--radius-control) items-center justify-center disabled:opacity-50 ${look()[0]} ${props.class ?? ""}`}
        disabled={props.disabled} onPress={props.onPress} testID={props.testID} accessibilityLabel={props.label}>
        <__MorphText class={`text-(--text-sm) font-medium ${look()[1]}`}>{props.label}</__MorphText>
      </__MorphPress>
    );
  }

  function Card(props) {
    return <__MorphView class={`rounded-(--radius-card) border border-line-faint bg-card ${props.class ?? ""}`}
      testID={props.testID}>{props.children}</__MorphView>;
  }

  function Input(props) {
    return (
      <__MorphView class={`flex-row items-center min-h-11 rounded-(--radius-control) border border-input bg-field ${props.class ?? ""}`}>
        <__MorphInput class="min-w-0 flex-1 self-stretch px-3 py-2 text-(--text-sm) text-foreground placeholder:text-placeholder caret-blue"
          value={props.value} placeholder={props.placeholder} readonly={props.readonly} maxLength={props.maxLength}
          accessibilityLabel={props.accessibilityLabel ?? props.placeholder} testID={props.testID}
          onChange={props.onChange} onSubmit={props.onSubmit} submitBehavior={props.submitBehavior} />
      </__MorphView>
    );
  }

  function Tabs(props) {
    return (
      <__MorphView class={`flex-row items-center rounded-(--radius-control) bg-muted p-1 ${props.class ?? ""}`} testID={props.testID}>
        <Each of={props.items} key={(item) => item.id}>
          {(item) => (
            <__MorphPress selected={props.value === item().id} accessibilityLabel={item().label}
              class="flex-1 min-h-9 items-center justify-center rounded-(--radius-control) selected:bg-card"
              onPress={() => props.onChange(item().id)}>
              <__MorphText class={`text-(--text-sm) font-medium ${props.value === item().id ? "text-foreground" : "text-muted-foreground"}`}>{item().label}</__MorphText>
            </__MorphPress>
          )}
        </Each>
      </__MorphView>
    );
  }

  function Checkbox(props) {
    return (
      <__MorphPress class={`flex-row items-center gap-3 min-h-11 hover:bg-hover ${props.class ?? ""}`}
        accessibilityLabel={props.label} role="checkbox" accessibilityState={{ checked: props.checked }}
        disabled={props.disabled} testID={props.testID} onPress={() => props.onChange(!props.checked)}>
        <__MorphView class={`size-5 rounded-full border items-center justify-center ${props.checked ? "bg-primary border-primary" : "border-line"}`}>
          <If when={props.checked}><__MorphText class="text-(--text-xs) text-primary-foreground">✓</__MorphText></If>
        </__MorphView>
        <__MorphText class={`flex-1 text-(--text-sm) ${props.checked ? "text-muted-foreground" : "text-foreground"}`}>{props.label}</__MorphText>
      </__MorphPress>
    );
  }

  function Progress(props) {
    return (
      <__MorphView class={`h-1 rounded-full overflow-hidden bg-muted ${props.class ?? ""}`} testID={props.testID}>
        <__MorphView class="h-full rounded-full bg-primary" style={{ width: `${100 * Math.min(1, Math.max(0, props.value || 0))}%` }} />
      </__MorphView>
    );
  }

  function Empty(props) {
    return <__MorphText class={`text-center p-6 text-(--text-sm) text-muted-foreground ${props.class ?? ""}`} testID={props.testID}>{props.title}</__MorphText>;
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
        __morphHost.post("canvas.message", JSON.stringify({
          type: "media_play", kind, src: src.slice(i, i + 60000), offset: i, more: i + 60000 < src.length,
        }));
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

  return { playMedia, stopMedia, Button, Card, Input, Tabs, Checkbox, Progress, Empty, theme: () => appearance(), token };
})();

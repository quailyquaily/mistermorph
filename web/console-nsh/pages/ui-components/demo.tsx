// What the UI component gallery's demos share (pages/ui-components): a demo's shape, the labelled
// variant rows, synthetic text, and the local action log. A demo mounts the production component
// with props made here: nothing in a demo reads a live store or calls the console API, and every
// callback ends in `act(...)`, which only notes what was pressed.
import type { JSX } from "nsh";
import { Scroll, signal, Text, View } from "nsh";
import { translate } from "../../lib/i18n/index.js";
import { GALLERY_INSIDE, type GalleryCard, type GalleryEntry } from "./inventory.js";

export interface Demo {
  render: () => JSX.Element;
  /** Takes the whole row whatever the window's width (a pane, a table, a composer). */
  wide?: boolean;
}
export type DemoMap = Record<string, Demo>;

/** The console's strings (the one catalog, lib/i18n): the gallery's own keys start with `uig_`. */
export function t(key: string, vars?: Record<string, unknown>): string {
  return String(translate(key, (vars ?? null) as never));
}

const lastAction = signal("");
const actionCount = signal(0);
/** What a demo's control did last: shown in the gallery's head, kept in memory only. */
export const galleryAction = () => lastAction();
export const galleryActionCount = () => actionCount();
/** A demo callback: notes the action and does nothing else. */
export function act(name: string, detail?: unknown) {
  lastAction.set(detail === undefined || detail === "" ? name : `${name}: ${String(detail)}`);
  actionCount.update((n) => n + 1);
}
/** A callback that notes `name` with whatever it was called with. */
export const acts =
  (name: string) =>
  (detail?: unknown): void =>
    act(name, typeof detail === "object" ? "" : detail);

/** Mixed-script text that does not fit a line, for wrapping and truncation. */
export const LONG_TEXT =
  "A deliberately long synthetic line that keeps going well past the edge of a narrow phone screen, 然后继续用中文写下去，看看换行和截断是否正常，さらに日本語でも続けて、折り返しと省略の表示を確かめます。";
export const LONG_WORD = "an_unbroken_identifier_without_any_spaces_that_cannot_wrap_at_a_word_boundary_0123456789";
/** A fixed moment for anything a demo dates (never the clock). */
export const FIXED_ISO = "2026-03-14T09:26:53Z";
export const FIXED_MS = Date.parse(FIXED_ISO);

const STATES = ["default", "selected", "disabled", "loading", "empty", "error", "long", "open", "closed", "readonly", "on", "off", "busy", "filled"] as const;
export type DemoState = (typeof STATES)[number];

/**
 * One variant of a component: a small label over it. `s` is a state the gallery names in the
 * page's language; `l` is a literal label (a prop value such as `primary`).
 */
export function V(props: { s?: DemoState; l?: string; row?: boolean; class?: string; children?: JSX.Element }) {
  const label = () => [props.s ? t(`uig_state_${props.s}`) : "", props.l ?? ""].filter(Boolean).join(" · ");
  return (
    <View class={`min-w-0 gap-1.5 ${props.class ?? ""}`}>
      <Text class="font-mono text-(--text-10) uppercase tracking-[0.6px] text-muted-foreground">{label()}</Text>
      <View class={props.row ? "flex-row flex-wrap items-center gap-2" : "gap-2"}>{props.children}</View>
    </View>
  );
}

/** Variants side by side, wrapping on narrow screens. */
export function Row(props: { class?: string; children?: JSX.Element }) {
  return <View class={`flex-row flex-wrap items-start gap-x-5 gap-y-4 ${props.class ?? ""}`}>{props.children}</View>;
}

/** Variants one under another. */
export function Col(props: { class?: string; children?: JSX.Element }) {
  return <View class={`gap-4 ${props.class ?? ""}`}>{props.children}</View>;
}

/** A local on/off value for a demo's own state. */
export function useFlag(initial = false) {
  const value = signal(initial);
  return { on: () => value(), set: (next: boolean) => value.set(next), toggle: () => value.update((v) => !v) };
}

/** A local string for a demo's own state. */
export function useText(initial = "") {
  const value = signal(initial);
  return { get: () => value(), set: (next: string) => value.set(String(next ?? "")) };
}

/**
 * A demo wider than its card (a table, or a variant whose text does not wrap): it scrolls sideways
 * inside the card, so the page itself never does.
 */
export function Wide(props: { class?: string; children?: JSX.Element }) {
  return (
    <Scroll horizontal class={`max-w-full self-stretch ${props.class ?? ""}`} contentClass="flex-row items-start pb-2">
      {props.children}
    </Scroll>
  );
}

/**
 * A component's part of a family's card: its name over its demo, and its file where the card's
 * components are not all in one (the card's head names the file otherwise). `named` false: the
 * card's title is its name already (the same component in three files), and the file alone tells
 * the parts apart.
 */
export function Part(props: { entry: GalleryEntry; named: boolean; file: boolean; first: boolean; children?: JSX.Element }) {
  return (
    <View class={`min-w-0 gap-3 ${props.first ? "" : "border-t border-line-soft pt-4"}`} testID={`uig-part-${props.entry.id}`}>
      <View class="flex-row flex-wrap items-baseline gap-x-2">
        <If when={props.named}>
          <Text class="font-mono text-xs text-(--text-xs) font-medium text-foreground" role="header">{props.entry.name}</Text>
        </If>
        <If when={props.file}>
          <Text class={`font-mono text-(--text-11) ${props.named ? "text-muted-foreground" : "text-foreground"}`}>{props.entry.file}</Text>
        </If>
      </View>
      {props.children}
    </View>
  );
}

/**
 * A card's demo from its components' own (`parts`, by component id): a card of one component is
 * that component's; a family's are its components' one under another, each under its name. The
 * component a family is named after stands first with no name of its own (the card's head has
 * it), and one drawn inside another's demo has no part (inventory.js, `inside`).
 */
export function cardDemo(card: GalleryCard, parts: DemoMap): Demo | undefined {
  if (card.entries.length === 1) return parts[card.entries[0].id];
  const shown = card.entries.filter((entry) => !GALLERY_INSIDE.includes(entry.id) && parts[entry.id]);
  if (shown.length === 0) return undefined;
  const rows = shown.map((entry, index) => ({
    entry,
    first: index === 0,
    // Named by the card's head: no name of its own.
    plain: index === 0 && entry.name === card.title && card.files.length === 1,
  }));
  return {
    wide: shown.some((entry) => parts[entry.id].wide === true),
    render: () => (
      <View class="min-w-0 gap-4">
        <Each of={rows} key={(row) => row.entry.id}>
          {(row) => (
            <If when={!row().plain} else={<View class="min-w-0">{parts[row().entry.id].render()}</View>}>
              <Part entry={row().entry} named={row().entry.name !== card.title || card.files.length === 1} file={card.files.length > 1} first={row().first}>
                {parts[row().entry.id].render()}
              </Part>
            </If>
          )}
        </Each>
      </View>
    ),
  };
}

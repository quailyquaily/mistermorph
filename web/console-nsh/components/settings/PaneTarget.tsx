// Where a settings panel's side pane goes (the Vue panels' `paneTarget`, a Teleport target).
//
// A page with a pane column makes one target and puts its outlet last in the row that holds the
// list and the pane:
//
//   const pane = createPaneTarget();
//   <View class="flex-1 flex-row">
//     <Scroll class="flex-1">... <MCPSettingsPanel paneTarget={pane} ... /> ...</Scroll>
//     <PaneOutlet target={pane} />
//   </View>
//
// A panel given a target (and not `mobile`) shows its pane there; without one it shows the pane
// beside its own list, and on phones (`mobile`) as a drawer.
import type { JSX } from "nsh";
import { cleanup, context, effect, type Signal, signal, Scroll, Text, untracked, View } from "nsh";
import { Button, DropdownMenu, type MenuEntry, MenuIconTrigger, SidePane } from "../ui";
import { t } from "./DialogShell";
import { SCROLLBAR } from "../motion";
import { PaneHead } from "../settings-page/parts";
import { InSidePane } from "./SettingFields";

/** What a panel puts in the outlet: an id (a new id rebuilds the pane) and how to draw it. */
export interface PaneContent {
  key: string;
  render: () => JSX.Element;
}

export interface PaneTarget {
  content: Signal<PaneContent | null>;
}

export function createPaneTarget(): PaneTarget {
  return { content: signal<PaneContent | null>(null) };
}

/** The page's pane column: shows what a panel put in `target`, nothing otherwise. */
export function PaneOutlet(props: { target: PaneTarget }) {
  const items = () => {
    const content = props.target.content();
    return content ? [content] : [];
  };
  return (
    <Each of={items()} key={(item) => item.key}>
      {(item) => untracked(() => item().render())}
    </Each>
  );
}

/**
 * Puts a panel's pane in `target` while `active()` is true, and takes it out when it closes or the
 * panel goes. `key()` names the pane: a new key rebuilds it (the Vue pane's `paneKey`).
 */
export function usePaneTarget(
  target: () => PaneTarget | undefined,
  active: () => boolean,
  key: () => string,
  render: () => JSX.Element,
) {
  let placed: { target: PaneTarget; content: PaneContent } | null = null;
  const remove = () => {
    if (placed && untracked(() => placed!.target.content()) === placed.content) {
      placed.target.content.set(null);
    }
    placed = null;
  };
  effect(() => {
    const to = target();
    const on = active();
    const id = key();
    untracked(() => {
      if (!to || !on) {
        remove();
        return;
      }
      if (placed && placed.target === to && placed.content.key === id) return;
      remove();
      const content = { key: id, render };
      to.content.set(content);
      placed = { target: to, content };
    });
  });
  cleanup(remove);
}

/** A pane's draft that the Settings page's save bar saves, as it saves a channel's or a profile's. */
export interface PaneSave {
  key: string;
  /** What the bar lists while the draft is unsaved. */
  label: () => string;
  dirty: () => boolean;
  /** Saves the draft; false when it could not (the pane says why). */
  save: () => Promise<boolean>;
}

/** Provided by the Settings page: what panes hand their drafts to (the page's save bar). */
export interface PaneSaves {
  register(entry: PaneSave): void;
  unregister(key: string): void;
  /** The save bar is up: a pane leaves room at its foot, where the bar covers it on a phone. */
  barShown(): boolean;
}

export const PaneSavesContext = context<PaneSaves | null>(null);

/** Hands `entry` to the page's save bar while the calling component is mounted. */
export function usePaneSave(entry: PaneSave) {
  const saves = PaneSavesContext();
  if (!saves) return;
  saves.register(entry);
  cleanup(() => saves.unregister(entry.key));
}

/**
 * A settings pane (the Vue AppSidePane with an AppSection inside), framed as the channel's pane: a
 * head with the pane's other actions in a ⋯ menu and a close button, and a scrolling body. It has
 * no action row: what is edited in it is a draft the page's floating save bar saves (`usePaneSave`).
 * `title` names it for assistive tech; it is not drawn.
 */
export function SettingsPane(props: {
  open: boolean;
  title: string;
  label?: string;
  closeLabel: string;
  onClose: () => void;
  children?: JSX.Element;
  /** The pane's other actions, in the ⋯ menu before the close button. */
  menu?: MenuEntry[];
  /** A button at the head's start (Back). */
  lead?: JSX.Element;
  /** Why the last action failed, at the top of the body. */
  error?: string;
  /** Drawn over the pane (a drop mark, a dialog of its own). */
  overlay?: JSX.Element;
  /** Props for the pane's root (a drop target). */
  rootProps?: Record<string, unknown>;
  testID?: string;
}) {
  const saves = PaneSavesContext();
  const id = (part: string) => (props.testID ? `${props.testID}-${part}` : undefined);
  return (
    <SidePane open={props.open} onClose={props.onClose} label={props.label || props.title}>
      <InSidePane.Provider value={true}>
      <View class="relative flex-1" testID={props.testID} {...(props.rootProps ?? {})}>
        <PaneHead
          lead={props.lead}
          actions={
            <>
              <If when={props.menu?.length}>
                <DropdownMenu trigger={<MenuIconTrigger label={t("todo_action_more")} testID={id("menu")} />} items={props.menu ?? []} testID={id("menu")} />
              </If>
              <Button variant="plain" size="xs" iconOnly icon="PhX" title={props.closeLabel} onPress={props.onClose} testID={id("close")} />
            </>
          }
        />
        <Scroll class="flex-1" contentClass={`gap-4 px-4 pt-4 ${saves?.barShown() ? "pb-[88px]" : "pb-6"}`} scrollbar={SCROLLBAR}>
          <If when={props.error}>
            <Text class="text-xs text-(--text-xs) leading-(--leading-18) text-danger" testID={id("error")}>
              {props.error}
            </Text>
          </If>
          {props.children}
        </Scroll>
        {props.overlay}
      </View>
      </InSidePane.Provider>
    </SidePane>
  );
}

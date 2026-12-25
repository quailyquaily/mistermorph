// Stacked sections that fold under their headings, each on its own: any number are open at once. The
// app owns which (`open`, by the sections' ids): nothing opens or shuts here as what is in them changes.
// nsh/base's Accordion does the parts (a heading, the button in it that says whether it is expanded,
// a region named by the title); this is their look: a caret that turns, the title, how many there are,
// and a hairline.
//
// A panel comes and goes at once: what is in a shut one is out of the layout, of the keyboard's way and
// of the screen reader's from that moment on. (The caret alone moves, and not with reduced motion.)
import type { JSX, ViewRef } from "nsh";
import { reduceMotion, Text, untracked, View } from "nsh";
import { Accordion as BaseAccordion, AccordionHeader, AccordionItem, AccordionPanel, AccordionTrigger } from "nsh/base";
import { CONTROL_CORNERS } from "../corners";
import { Icon } from "../ui";

/** How far in a heading's title begins, in points: its `px-3`, the caret, and the `gap-2` after it. */
export const ACCORDION_TITLE_INSET = 31;

export interface AccordionSection {
  /** What identifies it: never its title, which changes with the language. */
  id: string;
  title: string;
  /** How many there are, as shown beside the title ("" for not known). */
  count?: string;
  /** The count as it is said, after the title (`count` without it). */
  countLabel?: string;
}

/** For what takes the keyboard's focus in a section: it says so (a view's `onFocus` and `onBlur`). */
export interface AccordionFocus {
  onFocus: () => void;
  onBlur: () => void;
}

export function Accordion(props: {
  sections: AccordionSection[];
  /** The open sections' ids. */
  open: readonly string[];
  onChange: (open: string[]) => void;
  /** What a section shows; what is in it that can have the focus tells it through `focus`. */
  content: (id: string, focus: AccordionFocus) => JSX.Element;
  /** A finger's target. */
  mobile?: boolean;
  /** The headings' level among the page's. */
  level?: number;
  /** A section's button is `<testID>-<id>`, what it shows `<testID>-<id>-panel`. */
  testID: string;
  class?: string;
}) {
  const triggers = new Map<string, ViewRef>();
  /** The section the focus is in, "" for none. */
  let focused = "";
  const focusOf = (id: string): AccordionFocus => ({
    onFocus: () => {
      focused = id;
    },
    onBlur: () => {
      if (focused === id) focused = "";
    },
  });
  const change = (next: string[]) => {
    // The focus in what is shut goes to the heading that shut it (a pointer and a screen reader press it
    // without taking the focus there): it would be lost. Anywhere else it stays.
    if (focused && !next.includes(focused)) {
      const id = focused;
      focused = "";
      triggers.get(id)?.focus();
    }
    props.onChange(next);
  };
  const name = (section: AccordionSection) => [section.title, section.countLabel || section.count].filter(Boolean).join(", ");
  const content = (id: string) => props.content(id, focusOf(id));
  return (
    <BaseAccordion multiple value={[...props.open]} onChange={({ value }) => change(value)} class={props.class ?? ""}>
      <Each of={props.sections} key={(section) => section.id}>
        {(section) => (
          <AccordionItem value={section().id}>
            <AccordionHeader level={props.level ?? 3}>
              <AccordionTrigger
                ref={(node: ViewRef) => {
                  triggers.set(untracked(() => section().id), node);
                }}
                accessibilityLabel={name(section())}
                testID={`${props.testID}-${section().id}`}
                class={`group ${props.mobile ? "min-h-11" : "min-h-8"} flex-row items-center gap-2 ${CONTROL_CORNERS} px-3 py-1.5 transition-colors duration-[180ms] hover:bg-hover-soft focus-visible:bg-hover`}
              >
                <View
                  class={`group-aria-expanded:rotate-90 ${reduceMotion() ? "" : "transition-transform duration-160"}`}
                  accessibilityElementsHidden
                >
                  <Icon name="PhCaretRight" size={11} color="muted-foreground" />
                </View>
                <Text class="min-w-0 shrink text-xs text-(--text-xs) font-medium leading-(--leading-16) text-muted-foreground">{section().title}</Text>
                <If when={section().count}>
                  <Text class="font-mono text-(--text-11) leading-(--leading-16) text-muted-foreground" testID={`${props.testID}-${section().id}-count`}>
                    {section().count}
                  </Text>
                </If>
                <View class="h-px min-w-2 flex-1 bg-linear-to-r from-line-soft to-transparent" />
              </AccordionTrigger>
            </AccordionHeader>
            <AccordionPanel accessibilityLabel={section().title}>
              <View testID={`${props.testID}-${section().id}-panel`}>{content(untracked(() => section().id))}</View>
            </AccordionPanel>
          </AccordionItem>
        )}
      </Each>
    </BaseAccordion>
  );
}

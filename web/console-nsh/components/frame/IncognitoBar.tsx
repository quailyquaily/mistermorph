// The mark of an incognito conversation: a bar across the top of the window, in the theme's ink
// (dark on a light theme, light on a dark one), with the frame below it on its paper under two
// rounded corners (components/Shell.tsx). The chat page says when one is on screen
// (pages/chat/chatController.ts); the bar's cross does what the incognito button does there.
import { signal, untracked } from "nsh";
import { translate } from "../../lib/core/context.js";
import { easeTopBar, TopBar } from "./TopBar";

const t = translate as (key: string) => string;

interface Shown {
  owner: object;
  /** The cross's label and press: the page's incognito button (turn it off, or leave the topic). */
  label: () => string;
  leave: () => void;
}

const shown = signal<Shown | null>(null);

/** Whether an incognito conversation is on screen. */
export const incognitoBarShown = () => shown() !== null;

/** `owner`'s page shows an incognito conversation (`on`), or no longer does. */
export function showIncognitoBar(owner: object, on: Pick<Shown, "label" | "leave"> | null) {
  const current = untracked(shown);
  const next = on ? (current?.owner === owner ? current : { owner, ...on }) : current?.owner === owner ? null : current;
  if (next === current) return;
  // The bar slides in and out, and the frame under it moves in the same motion.
  if ((current === null) !== (next === null)) easeTopBar();
  shown.set(next);
}

/** The radius of the frame's top corners under the bar. */
export const INCOGNITO_CORNER = "rounded-t-[16px]";

/** The bar's height while it shows. */
const BAR_HEIGHT = 36;

export function IncognitoBar() {
  return (
    <TopBar
      shown={shown() !== null}
      height={BAR_HEIGHT}
      fill="bg-foreground"
      inkClass="text-paper"
      ink="paper"
      pressClass="hover:bg-paper/15 active:bg-paper/25"
      icon="PhDetective"
      text={t("chat_incognito")}
      closeLabel={shown()?.label() ?? ""}
      onClose={() => untracked(shown)?.leave()}
      testID="chat-incognito-bar"
      closeTestID="chat-incognito-bar-leave"
    />
  );
}

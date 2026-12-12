// The mark of an incognito conversation: a bar across the top of the window, in the theme's ink
// (dark on a light theme, light on a dark one), with the frame below it on its paper under two
// rounded corners (components/Shell.tsx). The chat page says when one is on screen
// (pages/chat/chatController.ts); the bar's cross does what the incognito button does there.
import { LayoutAnimation, signal, Text, untracked, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { translate } from "../../lib/core/context.js";
import { Icon } from "../ui";
import { MOTION_SLOW, motionMs } from "../motion/tokens";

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
  const duration = motionMs(MOTION_SLOW);
  if ((current === null) !== (next === null) && duration > 0) {
    LayoutAnimation.configureNext({ duration, update: { type: "easeInEaseOut" } });
  }
  shown.set(next);
}

/** The radius of the frame's top corners under the bar. */
export const INCOGNITO_CORNER = "rounded-t-[16px]";

/** The bar's height while it shows. */
const BAR_HEIGHT = 36;

export function IncognitoBar() {
  // Always there (0 tall while off), so its height eases as the mode comes and goes.
  return (
    <View class="overflow-hidden bg-foreground" style={{ height: shown() !== null ? BAR_HEIGHT : 0 }}>
      <If when={shown() !== null}>
        <View class="flex-row items-center gap-2 pl-4 pr-1.5" style={{ height: BAR_HEIGHT }} testID="chat-incognito-bar">
          <Icon name="PhDetective" size={15} color="paper" />
          <Text class="min-w-0 flex-1 text-sm text-(--text-sm) font-medium text-paper" style={{ numberOfLines: 1 }}>
            {t("chat_incognito")}
          </Text>
          <BaseButton
            onPress={() => untracked(shown)?.leave()}
            accessibilityLabel={shown()?.label() ?? ""}
            class="size-7 items-center justify-center rounded-full hover:bg-paper/15 active:bg-paper/25"
            testID="chat-incognito-bar-leave"
          >
            <Icon name="PhX" size={14} color="paper" />
          </BaseButton>
        </View>
      </If>
    </View>
  );
}

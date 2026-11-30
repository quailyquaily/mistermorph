// The phone's "Jump to latest" button: a small round surface with a chevron, at the right of the
// conversation's column over the footer. Whether it shows is historyJump.ts's; nothing here lays
// the history or the footer out, so showing and hiding it moves neither.
//
// What is seen and what is pressed are two views. The face fades and takes no presses, no focus and
// no screen reader, ever; the button over it is there only while it shows, so from the moment it
// hides nothing of it is in the way, fade or not.
import { signal, untracked, View } from "nsh";
import { MOTION_EASE_CSS, motionMs } from "../motion/tokens";
import { shadowColor, SOLID_SHADOWS } from "../solidLook";
import { Icon } from "../ui";
import { chatGutter } from "./ChatHistoryList";

/** The button's side: what takes the press. */
export const JUMP_TARGET = 44;
/** The round face's side, in the middle of it. */
export const JUMP_FACE = 38;
const JUMP_INSET = (JUMP_TARGET - JUMP_FACE) / 2;
/** How long the face fades, either way (no time with reduced motion). */
export const JUMP_FADE_MS = 150;

export function JumpToLatest(props: {
  shown: boolean;
  /** The room of what it lies over, from the bottom of the column's box: the measured footer. */
  bottom: number;
  label: string;
  /** `byKeyboard`: pressed while it had the keyboard's focus, which must go somewhere. */
  onPress: (byKeyboard: boolean) => void;
}) {
  const focused = signal(false);
  return (
    // The composer's column, so the face ends where the composer does; only the button takes presses.
    <View class="absolute left-0 right-0" style={{ bottom: props.bottom, pointerEvents: "box-none" }}>
      <View
        class="w-full max-w-[832px] items-end self-center"
        style={{ paddingLeft: chatGutter(), paddingRight: chatGutter() - JUMP_INSET, pointerEvents: "box-none" }}
      >
        <View class="relative" style={{ width: JUMP_TARGET, height: JUMP_TARGET, pointerEvents: "box-none" }}>
          <View
            accessibilityElementsHidden
            importantForAccessibility="no-hide-descendants"
            class="absolute items-center justify-center rounded-full border border-line bg-popover"
            style={{
              left: JUMP_INSET,
              top: JUMP_INSET,
              width: JUMP_FACE,
              height: JUMP_FACE,
              pointerEvents: "none",
              opacity: props.shown ? 1 : 0,
              transitionProperty: "opacity",
              transitionDuration: motionMs(JUMP_FADE_MS),
              transitionTimingFunction: MOTION_EASE_CSS,
              ...(SOLID_SHADOWS ? { boxShadow: `0 4px 14px ${shadowColor(0.12)}, 0 1px 3px ${shadowColor(0.08)}` } : {}),
            }}
            testID={`chat-jump-latest-face.${props.shown ? "shown" : "hidden"}`}
          >
            <Icon name="PhCaretDown" size={16} color="foreground" />
          </View>
          <If when={props.shown}>
            <View
              role="button"
              accessibilityLabel={props.label}
              onFocus={() => focused.set(true)}
              onBlur={() => focused.set(false)}
              onPress={() => {
                const byKeyboard = untracked(focused);
                // It goes as it is pressed, and may not hear its blur.
                focused.set(false);
                props.onPress(byKeyboard);
              }}
              class="group absolute inset-0 rounded-full"
              testID="chat-jump-latest"
            >
              <View
                accessibilityElementsHidden
                class="absolute rounded-full border-2 border-transparent transition-colors duration-120 group-hover:bg-hover group-active:bg-press group-focus-visible:border-blue"
                style={{ left: JUMP_INSET, top: JUMP_INSET, width: JUMP_FACE, height: JUMP_FACE, pointerEvents: "none" }}
              />
            </View>
          </If>
        </View>
      </View>
    </View>
  );
}

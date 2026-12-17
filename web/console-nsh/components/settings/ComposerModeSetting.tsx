// The composer's mode in Settings › General, under the Chat mode row and made as it is
// (ChatModeSetting.tsx): one quiet row (the Composer mode label, the current mode's name, its line
// and its drawing) that opens a dialog as a whole, and the dialog, with the two modes as cards
// (components/shared/ModeCard.tsx). Choosing a mode applies at once and is kept on this device
// (lib/stores/composerModeStore.js). Both cards always show, whatever this device and the agent
// can do: where voice input is not to be had the composer stays the text one, and the choice stays.
// Settings is the only place the mode is chosen.
import type { CanvasRenderingContext2D } from "nsh";
import { Canvas, signal, Text, token, View } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { translate } from "../../lib/core/context.js";
import { composerModeState } from "../../lib/stores/index.js";
import { Icon, Modal } from "../ui";
import { cornersClass } from "../corners";
import { withAlpha } from "../motion/color";
import { MODE_ART_HEIGHT, MODE_ART_WIDTH, ModeCards } from "../shared/ModeCard";
import { useRevealRow } from "../settings-page/reveal";

const t = translate as (key: string, vars?: Record<string, unknown> | null) => string;

export type ComposerMode = "text" | "voice";

const c = (name: string) => String(token(name as never));

/** The composer's pill, as both drawings have it: its frame, the add button's ring and Send's disc. */
function drawComposer(cx: CanvasRenderingContext2D) {
  cx.fillStyle = c("card");
  cx.strokeStyle = c("ring");
  cx.lineWidth = 1;
  cx.beginPath();
  cx.roundRect(8.5, 20.5, 101, 25, 12.5);
  cx.fill();
  cx.stroke();
  cx.strokeStyle = c("line-soft");
  cx.beginPath();
  cx.arc(21, 33, 6.5, 0, Math.PI * 2);
  cx.stroke();
  cx.fillStyle = c("primary");
  cx.beginPath();
  cx.arc(97, 33, 6.5, 0, Math.PI * 2);
  cx.fill();
}

/** Text: the composer with a line of typed words and the caret after them. */
function drawText(cx: CanvasRenderingContext2D) {
  drawComposer(cx);
  cx.fillStyle = c("muted-foreground");
  cx.beginPath();
  cx.roundRect(33, 31.2, 22, 3.6, 1.8);
  cx.fill();
  cx.fillStyle = withAlpha(c("placeholder"), 0.7);
  cx.beginPath();
  cx.roundRect(58, 31.2, 13, 3.6, 1.8);
  cx.fill();
  cx.fillStyle = c("primary");
  cx.fillRect(74, 27, 1.4, 12);
}

/** Voice: the composer with the speak bar in the field's place, a row of the voice's bars. */
function drawVoice(cx: CanvasRenderingContext2D) {
  drawComposer(cx);
  cx.fillStyle = c("selection-strong");
  cx.beginPath();
  cx.roundRect(32, 26.5, 54, 13, 6.5);
  cx.fill();
  const heights = [3, 6, 9, 5, 8, 4, 7, 9, 4, 6, 3];
  cx.fillStyle = c("primary");
  heights.forEach((h, i) => {
    cx.beginPath();
    cx.roundRect(38.2 + i * 4, 33 - h / 2, 1.8, h, 0.9);
    cx.fill();
  });
}

/** A mode's drawing on its plate (the cards', and the row's). */
export function ComposerModeArt(props: { mode: ComposerMode }) {
  return (
    <View class={`shrink-0 ${cornersClass(8)} border border-line-faint bg-paper`} style={{ width: MODE_ART_WIDTH, height: MODE_ART_HEIGHT }}>
      <Canvas
        accessibilityElementsHidden
        style={{ position: "absolute", left: -1, top: -1, width: MODE_ART_WIDTH, height: MODE_ART_HEIGHT, pointerEvents: "none" }}
        draw={(cx) => (props.mode === "voice" ? drawVoice(cx) : drawText(cx))}
      />
    </View>
  );
}

const MODES = [
  { id: "text" as const, label: () => t("settings_composer_mode_text"), note: () => t("settings_composer_mode_text_note"), art: () => <ComposerModeArt mode="text" /> },
  { id: "voice" as const, label: () => t("settings_composer_mode_voice"), note: () => t("settings_composer_mode_voice_note"), art: () => <ComposerModeArt mode="voice" /> },
];

const chosen = (mode: ComposerMode) => (composerModeState.mode === "voice" ? mode === "voice" : mode === "text");

export function ComposerModeSetting() {
  const open = signal(false);
  const mode = () => MODES[chosen("voice") ? 1 : 0];
  // Found by the settings search under "Composer mode", and ringed when it leads here.
  const reveal = useRevealRow(() => t("settings_composer_mode_title"));
  return (
    <View
      ref={reveal.ref}
      style={reveal.style()}
      class={`rounded-(--radius) border-t border-line-soft ${reveal.ringed() ? "ring-2 ring-blue" : ""}`}
      testID="settings-composer-mode"
    >
      <BaseButton
        onPress={() => open.set(true)}
        accessibilityLabel={`${t("settings_composer_mode_title")}, ${mode().label()}`}
        testID="settings-composer-mode-row"
        class="-mx-2 flex-row items-center gap-4 rounded-(--radius) px-2 py-3 transition-colors duration-120 hover:bg-hover focus-visible:bg-hover active:bg-selection"
      >
        <View class="min-w-0 flex-1 gap-1">
          <Text class="text-sm text-(--text-sm) font-medium leading-(--leading-18-9) text-foreground">{t("settings_composer_mode_title")}</Text>
          <Text class="text-(--text-13) leading-(--leading-17) text-foreground" testID="settings-composer-mode-name">
            {mode().label()}
          </Text>
          <Text class="text-xs text-(--text-xs) leading-(--leading-16) text-muted-foreground">{mode().note()}</Text>
        </View>
        <View class="shrink-0 flex-row items-center gap-3">
          <Each of={[mode().id]} key={(id) => id}>
            {(id) => <ComposerModeArt mode={id()} />}
          </Each>
          <Icon name="PhCaretRight" size={14} color="muted-foreground" />
        </View>
      </BaseButton>
      <Modal open={open()} onClose={() => open.set(false)} title={t("settings_composer_mode_title")} size="md" testID="settings-composer-modes">
        <ModeCards
          modes={MODES}
          chosen={chosen}
          onChoose={(id) => composerModeState.setMode(id)}
          label={t("settings_composer_mode_title")}
          testID="settings-composer-mode"
          groupTestID="settings-composer-mode-cards"
        />
      </Modal>
    </View>
  );
}

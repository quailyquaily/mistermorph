// The parts a channel's sign-in panel is made of (PluginLoginPanel.tsx): the QR code, the row of
// the bound account, the notice and error lines, and the press-twice confirmation.
import type { JSX } from "nsh";
import { Canvas, cleanup, computed, signal, Text, untracked, View } from "nsh";
import { create as createQRCode } from "../../lib/vendor/qrcode.js";
import { CARD_CORNERS } from "../corners";

/** How the panels reach the runtime: `endpointApiFetch` from lib/core/context.js. */
export type ChannelRequest = (endpointRef: string, path: string, options?: { method?: string; body?: unknown }) => Promise<any>;

/** The QR modules of `text` (error correction M), or null when it cannot be encoded. */
function qrModules(text: string): { size: number; dark: (row: number, col: number) => boolean } | null {
  try {
    const qr = createQRCode(text, { errorCorrectionLevel: "M" }) as { modules: { size: number; data: ArrayLike<number> } };
    const { size, data } = qr.modules;
    return { size, dark: (row, col) => Boolean(data[row * size + col]) };
  } catch (error) {
    console.warn("could not draw the QR code:", (error as Error)?.message || error);
    return null;
  }
}

/**
 * The two colours of a QR code. They are the same in every theme: a scanner looks for dark modules
 * on a light ground, and a theme's own foreground on its own ground is light on dark in a dark one,
 * which some scanners do not read.
 */
export const QR_DARK = "#000000";
export const QR_LIGHT = "#ffffff";

/** A QR code drawn dark on light in every theme, so a phone can read it. */
export function QRCode(props: { text: string; size?: number; label?: string; testID?: string }) {
  const modules = computed(() => (props.text ? qrModules(props.text) : null));
  return (
    <View
      class="items-center justify-center p-2"
      accessibilityLabel={props.label}
      role="image"
      testID={props.testID ?? "channel-login-qr"}
      style={{ width: props.size ?? 196, height: props.size ?? 196, backgroundColor: QR_LIGHT }}
    >
      <Canvas
        class="flex-1 self-stretch"
        draw={(cx, size) => {
          const qr = modules();
          if (!qr) return;
          const margin = 1;
          const cells = qr.size + margin * 2;
          const cell = Math.min(size.width, size.height) / cells;
          const left = (size.width - cell * cells) / 2;
          const top = (size.height - cell * cells) / 2;
          cx.fillStyle = QR_DARK;
          for (let row = 0; row < qr.size; row += 1) {
            for (let col = 0; col < qr.size; col += 1) {
              if (qr.dark(row, col)) {
                // A hair wider than the cell, so neighbours meet without seams.
                cx.fillRect(left + (col + margin) * cell, top + (row + margin) * cell, cell + 0.5, cell + 0.5);
              }
            }
          }
        }}
      />
    </View>
  );
}

/** The bound account row: its label and id, and the panel's actions. */
export function BoundRow(props: { label: string; id: string; children?: JSX.Element }) {
  return (
    <View class={`min-h-11 flex-row flex-wrap items-center justify-between gap-2 ${CARD_CORNERS} border border-line-faint py-1.5 pl-3 pr-1.5`}>
      <View class="shrink gap-0.5">
        <Text class="text-xs text-(--text-xs) text-muted-foreground">{props.label}</Text>
        <If when={props.id}>
          <View selectable>
            <Text class="font-mono text-sm text-(--text-sm) text-foreground line-clamp-1">{props.id}</Text>
          </View>
        </If>
      </View>
      <View class="flex-row flex-wrap items-center gap-1">{props.children}</View>
    </View>
  );
}

export function Messages(props: { notice: string; error: string }) {
  return (
    <>
      <If when={props.notice}>
        <Text class="text-xs text-(--text-xs) text-ok" testID="channel-login-notice">
          {props.notice}
        </Text>
      </If>
      <If when={props.error}>
        <Text class="text-xs text-(--text-xs) text-danger" role="alert" testID="channel-login-error">
          {props.error}
        </Text>
      </If>
    </>
  );
}

/** A second press within 4 seconds confirms (the panels' unbind and logout). */
export function useConfirmPress() {
  const confirming = signal(false);
  let timer: ReturnType<typeof setTimeout> | null = null;
  const clear = () => {
    if (timer) clearTimeout(timer);
    timer = null;
  };
  cleanup(clear);
  return {
    confirming,
    /** True when this press confirms; otherwise arms the confirmation. */
    press() {
      if (!untracked(confirming)) {
        confirming.set(true);
        clear();
        timer = setTimeout(() => confirming.set(false), 4000);
        return false;
      }
      clear();
      confirming.set(false);
      return true;
    },
  };
}

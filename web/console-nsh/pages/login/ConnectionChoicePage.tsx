// The desktop app's first launch: its local core, or a remote console server. The app's host
// opens the Console here on a fresh installation, before it starts anything (desktop/nsh
// src/connection.rs), and `awaitingConnectionChoice` says the choice is still to make. A title and
// what the choice is, the two places as cards and Next: nothing is chosen at first, and Next waits for a choice.
//
// The local core: the host saves the choice, starts the core and opens the app again on it
// (lib/platform.ts `useLocalServer`), where the automatic login leads into Setup as on any first
// run. A remote server: on to onboarding's Remote server page (RemoteServerPage.tsx), which takes
// the address, checks it, saves it and goes on to the login page (docs/console/onboarding.md); the
// local core is never started on the way, and nothing is saved before an address was checked, so
// Back there comes here again with the choice open.
//
// `preview` (`/__onboarding_route_choice`): the page in any Console, the web one included, which
// never redirects and starts nothing: the remote server goes on to the Remote server page's preview,
// and the local core to "/", where the Console it runs in stands in for a started local core.
//
// The cards are the chat mode's (components/shared/ModeCard.tsx) without their second line: a
// drawing, the name, and the tick on the chosen one.
import type { CanvasRenderingContext2D } from "nsh";
import { Canvas, effect, Scroll, signal, Text, token, untracked, View, windowSize } from "nsh";
import { Button as BaseButton } from "nsh/base";
import { Button, Icon } from "../../components/ui";
import { cornersClass } from "../../components/corners";
import { MODE_ART_HEIGHT, MODE_ART_WIDTH, modeCardClass, modeCardHalo } from "../../components/shared/ModeCard";
import { withAlpha } from "../../components/motion/color";
import { configureApiBase, translate as t } from "../../lib/core/context.js";
import { awaitingConnectionChoice, useLocalServer } from "../../lib/platform";
import { navigate } from "../../lib/router";
import { ONBOARDING_PREVIEW, REMOTE_SERVER_PATH } from "./RemoteServerPage";

/** Where the app connects: its own local core, or a remote console server. */
export type ConnectionPlace = "local" | "remote";

const PLACES: { id: ConnectionPlace; label: () => string }[] = [
  { id: "local", label: () => t("login_server_local") },
  { id: "remote", label: () => t("login_server_remote") },
];

const color = (name: string) => String(token(name as never));

/** A pill of `h` points at (`x`, `y` its middle) `w` long. */
function bar(cx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, fill: string) {
  cx.fillStyle = fill;
  cx.beginPath();
  cx.roundRect(x, y - h / 2, w, h, h / 2);
  cx.fill();
}

function dot(cx: CanvasRenderingContext2D, x: number, y: number, r: number, fill: string) {
  cx.fillStyle = fill;
  cx.beginPath();
  cx.arc(x, y, r, 0, Math.PI * 2);
  cx.fill();
}

/** A computer: its screen (`w` by `h` at `x`, `y`), a neck and a foot under it. */
function computer(cx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number) {
  cx.fillStyle = color("muted");
  cx.strokeStyle = color("ring");
  cx.lineWidth = 1;
  cx.beginPath();
  cx.roundRect(x + 0.5, y + 0.5, w, h, 4);
  cx.fill();
  cx.stroke();
  const middle = x + 0.5 + w / 2;
  cx.strokeStyle = color("muted-foreground");
  cx.lineWidth = 1.2;
  cx.lineCap = "round";
  cx.beginPath();
  cx.moveTo(middle, y + h + 1.5);
  cx.lineTo(middle, y + h + 5.5);
  cx.stroke();
  bar(cx, middle - w * 0.22, y + h + 7, w * 0.44, 3, color("muted-foreground"));
}

/** This computer: one computer, the core running inside it. */
function drawLocal(cx: CanvasRenderingContext2D) {
  computer(cx, 36, 9, 46, 34);
  // The core: a filled centre in a ring.
  cx.strokeStyle = withAlpha(color("primary"), 0.45);
  cx.lineWidth = 1.2;
  cx.beginPath();
  cx.arc(59.5, 26.5, 9.5, 0, Math.PI * 2);
  cx.stroke();
  dot(cx, 59.5, 26.5, 5, color("primary"));
}

/** A remote server: this computer, a line out of it, and the server it reaches. */
function drawRemote(cx: CanvasRenderingContext2D) {
  computer(cx, 10, 15, 34, 25);
  bar(cx, 16, 23.5, 14, 3, withAlpha(color("placeholder"), 0.7));
  bar(cx, 16, 31.5, 21, 3, withAlpha(color("placeholder"), 0.45));
  // The connection.
  cx.strokeStyle = color("primary");
  cx.lineWidth = 1.2;
  cx.lineCap = "round";
  cx.beginPath();
  cx.moveTo(45, 27.5);
  cx.lineTo(71, 27.5);
  cx.stroke();
  dot(cx, 58, 27.5, 2.4, color("primary"));
  // The server: three units, each with its light.
  const lights = [color("primary"), color("ok"), color("ok")];
  lights.forEach((light, i) => {
    const y = 10 + i * 15.5;
    cx.fillStyle = color("card");
    cx.strokeStyle = color("line-soft");
    cx.lineWidth = 1;
    cx.beginPath();
    cx.roundRect(71.5, y + 0.5, 36, 12, 4);
    cx.fill();
    cx.stroke();
    dot(cx, 78, y + 6.5, 1.8, light);
    bar(cx, 83.5, y + 6.5, 17, 3, withAlpha(color("placeholder"), 0.7));
  });
}

/** A place's drawing on its plate, the chat mode's plate (components/chat/ChatModeMenu.tsx `ChatModeArt`). */
function ConnectionArt(props: { place: ConnectionPlace }) {
  return (
    <View class={`shrink-0 ${cornersClass(8)} border border-line-faint bg-paper`} style={{ width: MODE_ART_WIDTH, height: MODE_ART_HEIGHT }}>
      <Canvas
        accessibilityElementsHidden
        style={{ position: "absolute", left: -1, top: -1, width: MODE_ART_WIDTH, height: MODE_ART_HEIGHT, pointerEvents: "none" }}
        draw={(cx) => (props.place === "local" ? drawLocal(cx) : drawRemote(cx))}
      />
    </View>
  );
}

export function ConnectionChoicePage(props: { preview?: boolean }) {
  const choice = signal<ConnectionPlace | null>(null);
  const busy = signal(false);
  const err = signal("");

  // Only the desktop app's first launch has this choice to make: anywhere else, and once it is
  // made, the address opens the app as "/" does.
  effect(() =>
    untracked(() => {
      if (!props.preview && !awaitingConnectionChoice()) void navigate("/", { replace: true });
    }),
  );

  async function next() {
    const place = choice();
    if (!place || busy()) return;
    err.set("");
    if (props.preview) {
      await navigate(place === "remote" ? ONBOARDING_PREVIEW.remote : "/");
      return;
    }
    if (place === "remote") {
      // Nothing is saved yet: the Remote server page asks for the address, and comes back here on Back.
      await navigate(REMOTE_SERVER_PATH, { replace: true });
      return;
    }
    busy.set(true);
    try {
      if ((await useLocalServer()) === "here") {
        configureApiBase();
        busy.set(false);
        await navigate("/", { replace: true });
      }
      // Otherwise the host starts the local core and opens the app again on it: Next stays busy.
    } catch (e) {
      // The choice is kept: Next asks again.
      busy.set(false);
      err.set((e as Error)?.message || String(e));
    }
  }

  const phone = () => windowSize().width <= 480;
  return (
    <Scroll class="flex-1" contentClass="grow" testID="connection-choice">
      <View
        class={`grow items-center px-4 ${phone() ? "" : "justify-center"}`}
        style={phone() ? { paddingTop: windowSize().height * 0.12, paddingBottom: 24 } : { paddingTop: 24, paddingBottom: windowSize().height * 0.1 }}
      >
        <View class="w-full gap-5" style={{ maxWidth: 400 }}>
          <View class="gap-2">
            <Text role="header" class="text-center text-lg text-(--text-lg) font-semibold leading-(--leading-24) text-foreground" testID="connection-choice-title">
              {t("onboarding_choice_title")}
            </Text>
            <Text class="text-center text-sm text-(--text-sm) leading-normal text-muted-foreground" testID="connection-choice-description">
              {t("onboarding_choice_description")}
            </Text>
          </View>
          <View role="radiogroup" accessibilityLabel={t("onboarding_choice_title")} class="gap-2.5" testID="connection-choice-options">
            {PLACES.map((place) => (
              <BaseButton
                role="radio"
                selected={choice() === place.id}
                disabled={busy()}
                accessibilityLabel={place.label()}
                onPress={() => {
                  choice.set(place.id);
                  err.set("");
                }}
                testID={`connection-choice-option-${place.id}`}
                class={`${modeCardClass(choice() === place.id)} active:bg-hover`}
                style={modeCardHalo(choice() === place.id)}
              >
                <ConnectionArt place={place.id} />
                <Text class="min-w-0 flex-1 text-(--text-15) leading-(--leading-22) font-semibold text-foreground">{place.label()}</Text>
                {/* The mode cards' tick: on the chosen card only, its place kept on the other. */}
                <View
                  accessibilityElementsHidden
                  class={`size-5 shrink-0 items-center justify-center rounded-full bg-primary transition-opacity duration-120 ${choice() === place.id ? "opacity-100" : "opacity-0"}`}
                  testID={choice() === place.id ? `connection-choice-chosen-${place.id}` : undefined}
                >
                  <Icon name="PhCheck" size={12} color="primary-foreground" />
                </View>
              </BaseButton>
            ))}
          </View>
          <If when={err()}>
            <Text role="alert" class="text-xs text-(--text-xs) leading-(--leading-17-4) text-danger" testID="connection-choice-error">
              {err()}
            </Text>
          </If>
          <Button
            variant="primary"
            size="md"
            block
            label={t("action_next")}
            loading={busy()}
            disabled={busy() || choice() === null}
            testID="connection-choice-next"
            onPress={() => void next()}
          />
        </View>
      </View>
    </Scroll>
  );
}

// The overview of every agent this console reaches (the Vue console's OverviewView): the console
// itself on top, its agents below, each joined to it by a line drawn in like a pen plotter, with
// traffic running along the lines of the online ones. Each online agent has a small datasheet:
// model, running channels, cost, requests, tokens, uptime and the prompt-cache hit rate. Addresses
// are masked until the eye button shows them (remembered). Pressing an online agent opens its chat;
// the last node adds an agent in the console's settings. The list refreshes every minute.
import type { AnimatedNode, AnimatedValue, CanvasRenderingContext2D, ImageAsset, ViewRef } from "nsh";
import {
  batch,
  Canvas,
  cleanup,
  computed,
  createAnimatedValue,
  Easing,
  effect,
  Image,
  Path2D,
  reduceMotion,
  Scroll,
  signal,
  Text,
  token,
  untracked,
  View,
  platform,
  windowSize,
} from "nsh";
import { PHONE_BAR_SIDE, PHONE_BAR_TOP } from "../../components/frame/phoneBar";
import { BackButton, Button, Icon, ProgressBar, Tip, usePageError } from "../../components/ui";
import { RollingNumber } from "../../components/shared/RollingNumber";
import { CutoutProfileImage } from "../../components/shared/CutoutProfileImage";
import { APP_LOGO_STROKES } from "./app-logo";
import { summarizeAgentReadout } from "../../lib/core/agent-readout.js";
import { formatCompactCost, formatExactCost } from "../../lib/core/cost-format.js";
import {
  currentLocale,
  endpointState,
  ensureEndpointsLoaded,
  loadEndpoints,
  runtimeApiFetchForEndpoint,
  toBool,
  translate,
} from "../../lib/core/context.js";
import { endpointDisplayItem, isConsoleLocalEndpoint, visibleEndpoints } from "../../lib/core/endpoints.js";
import { endpointRoutePath } from "../../lib/core/endpoint-routes.js";
import { goBack, localStore } from "../../lib/platform";
import { isMobile } from "../../lib/shell";
import { textEnlarged, textScale } from "../../lib/stores/index.js";
import { currentPath, goBackTo, locationOf, navigate, previousHistoryLocation, stepBackInBrowser } from "../../lib/router";
import { onSystemBack } from "../../lib/systemBack";
import telegramLogo from "../../assets/images/channels/telegram.svg";
import slackLogo from "../../assets/images/channels/slack.svg";
import lineLogo from "../../assets/images/channels/line.svg";
import larkLogo from "../../assets/images/channels/lark.svg";
import mixinLogo from "../../assets/images/channels/mixin.svg";
import discordLogo from "../../assets/images/channels/discord.svg";
import wechatLogo from "../../assets/images/channels/wechat.svg";
import whatsappLogo from "../../assets/images/channels/whatsapp.svg";
import blueskyLogo from "../../assets/images/channels/bluesky.svg";
import xLogo from "../../assets/images/channels/x.svg";
import { CARD_CORNERS } from "../../components/corners";

const t = translate as (key: string, vars?: Record<string, unknown>) => string;

const SHOW_ADDRESSES_STORAGE_KEY = "mistermorph_console_overview_show_addresses";
const CHANNEL_LOGOS: Record<string, ImageAsset> = {
  telegram: telegramLogo,
  slack: slackLogo,
  line: lineLogo,
  lark: larkLogo,
  mixin: mixinLogo,
  discord: discordLogo,
  wechat: wechatLogo,
  whatsapp: whatsappLogo,
  bluesky: blueskyLogo,
  x: xLogo,
};
// Only the web draws a filter blur (GPUI draws none).
const CAN_BLUR = platform.os === "web";
const SMEAR: Record<string, string> = { foreground: "bg-foreground", subtle: "bg-subtle", primary: "bg-primary" };
const METER_SEGMENTS = 16;
const REFRESH_MS = 60000;
const ADD_KEY = "add-console";
// The draw-in: nodes appear in order, then each line is drawn along its path.
const NODE_STEP_MS = 110;
const NODE_IN_MS = 420;
// Vue's overview-node-in curve.
const NODE_EASE = "cubic-bezier(0.25, 1, 0.5, 1)" as const;
const PLOT_START_MS = 380;
const PLOT_STEP_MS = 150;
const PLOT_MS = 900;
const TRAFFIC_START_MS = 1600;
const TRAFFIC_PERIOD_MS = 3000;
// The length of a quarter turn drawn as a quadratic curve, per unit of its radius.
const QUAD_CORNER = 1.6232;

export interface EndpointRow {
  endpoint_ref: string;
  local: boolean;
  title: string;
  maskTitle: boolean;
  maskDetail: boolean;
  detail: string;
  profile_image_url: string;
  connected: boolean;
  pending: boolean;
  statusLabel: string;
  route?: string;
}

/** The rows as the overview lists them: the console first, then online, checking, offline, by name. */
export function overviewRows(items: unknown[]): EndpointRow[] {
  return (visibleEndpoints(items) as Record<string, any>[])
    .map((item) => {
      const display = endpointDisplayItem(item, t);
      const connected = toBool(item.connected, false);
      const pending = !connected && toBool(item.health_pending, false);
      const local = isConsoleLocalEndpoint(item);
      const name = String(item.agent_name || "").trim() || String(item.name || "").trim();
      const hasAddress = !local && Boolean(String(item.url || "").trim());
      return {
        endpoint_ref: String(item.endpoint_ref),
        local,
        title: name || display.title,
        maskTitle: hasAddress && !name,
        maskDetail: hasAddress,
        detail: local ? t("overview_current_console") : display.meta,
        profile_image_url: String(item.profile_image_url || "").trim(),
        connected,
        pending,
        statusLabel: t(
          pending ? "overview_status_checking" : connected ? "endpoint_switcher_online" : "endpoint_switcher_offline",
        ),
        route: connected ? endpointRoutePath(item.endpoint_ref, "/chat") : undefined,
      };
    })
    .sort(
      (left, right) =>
        Number(right.local) - Number(left.local) ||
        Number(right.connected) - Number(left.connected) ||
        Number(right.pending) - Number(left.pending) ||
        left.title.localeCompare(right.title, undefined, { numeric: true, sensitivity: "base" }),
    );
}

interface Target {
  endpoint_ref: string;
  connected: boolean;
  pending: boolean;
  add: boolean;
  x: number;
  y: number;
  portraitY: number;
  radius: number;
}

export interface Connection extends Target {
  path: string;
  length: number;
}

/**
 * The lines from the console's portrait to the others: the first row branches from a bar halfway
 * down; later rows from an outer rail, clear of earlier profile images and labels. The lengths are exact
 * for the straight runs and the quadratic corners, for drawing them in.
 */
export function layoutConnections(source: { x: number; y: number }, targets: Target[]): Connection[] {
  if (targets.length === 0) return [];
  const sourceX = source.x;
  const sourceY = source.y;
  const firstRowY = Math.min(...targets.map((target) => target.y));
  const branchY = (sourceY + firstRowY) / 2;
  const railX = 8;
  return targets
    .map((target) => {
      let path: string;
      let length: number;
      if (Math.abs(target.y - firstRowY) < 1) {
        const direction = Math.sign(target.x - sourceX);
        const radius = Math.min(12, Math.abs(target.x - sourceX) / 2);
        if (direction === 0) {
          path = `M ${sourceX} ${sourceY} V ${target.y}`;
          length = Math.abs(target.y - sourceY);
        } else {
          path = `M ${sourceX} ${sourceY} V ${branchY - radius} Q ${sourceX} ${branchY} ${sourceX + direction * radius} ${branchY} H ${
            target.x - direction * radius
          } Q ${target.x} ${branchY} ${target.x} ${branchY + radius} V ${target.y}`;
          length =
            Math.abs(branchY - radius - sourceY) +
            2 * QUAD_CORNER * radius +
            Math.abs(target.x - sourceX - 2 * direction * radius) +
            Math.abs(target.y - branchY - radius);
        }
      } else {
        const rowY = target.y - 24;
        path = `M ${sourceX} ${sourceY} V ${branchY - 12} Q ${sourceX} ${branchY} ${sourceX - 12} ${branchY} H ${railX + 12} Q ${railX} ${branchY} ${railX} ${
          branchY + 12
        } V ${rowY - 12} Q ${railX} ${rowY} ${railX + 12} ${rowY} H ${target.x - 12} Q ${target.x} ${rowY} ${target.x} ${rowY + 12} V ${target.y}`;
        length =
          Math.abs(branchY - 12 - sourceY) +
          4 * QUAD_CORNER * 12 +
          Math.abs(sourceX - 12 - (railX + 12)) +
          Math.abs(rowY - 12 - (branchY + 12)) +
          Math.abs(target.x - 12 - (railX + 12)) +
          Math.abs(target.y - (rowY + 12));
      }
      return { ...target, path, length };
    })
    .sort((left, right) => Number(left.connected) - Number(right.connected));
}

interface Readout {
  model: string;
  cost: string;
  costExact: string;
  requests: string;
  tokens: string;
  tokensExact: string;
  uptime: string;
  cache: { percent: string; lit: number; value: number } | null;
  channels: { key: string; logo?: ImageAsset; title: string }[];
}

function color(name: Parameters<typeof token>[0]) {
  return token(name) as string;
}

/** `color-mix(in srgb, a share, b)` for two #rrggbb[aa] tokens, as an opaque #rrggbb. */
function mix(a: string, share: number, b: string) {
  const rgb = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) || 0);
  const [x, y] = [rgb(a), rgb(b)];
  return `#${x.map((v, i) => Math.round(v * share + y[i] * (1 - share)).toString(16).padStart(2, "0")).join("")}`;
}

const LOGO_STROKES = APP_LOGO_STROKES.map((d) => new Path2D(d));

/** The app logo (the profile image of an agent without one), drawn from its SVG's shapes. */
function paintLogo(cx: CanvasRenderingContext2D, size: number) {
  cx.save();
  cx.scale(size / 100, size / 100);
  cx.fillStyle = "#F1F4F8";
  cx.beginPath();
  cx.arc(50, 50, 49, 0, Math.PI * 2);
  cx.fill();
  cx.strokeStyle = "#2463AE";
  cx.lineWidth = 3;
  cx.lineCap = "round";
  for (const path of LOGO_STROKES) cx.stroke(path);
  cx.strokeStyle = "#D5DFEC";
  cx.lineWidth = 1;
  cx.beginPath();
  cx.arc(50, 50, 48.5, 0, Math.PI * 2);
  cx.stroke();
  cx.restore();
}

/** The animated values of one line: its draw-in (0 to 1), and its traffic's phase (0 to 1, looping). */
interface LineMotion {
  plot: AnimatedValue;
  phase: AnimatedValue;
  started: boolean;
}

export function OverviewPage() {
  const err = signal("");
  const loading = signal(false);
  const readouts = signal<Map<string, ReturnType<typeof summarizeAgentReadout>>>(new Map());
  const hovered = signal("");
  const focused = signal("");
  const showAddresses = signal(localStore.getItem(SHOW_ADDRESSES_STORAGE_KEY) === "true");
  const failedProfileImages = signal<Record<string, boolean>>({});
  usePageError(() => err());

  // Tracks the path of an in-flight Back navigation started here, so a quick second Android Back
  // stays handled as a no-op until the previous page commits instead of falling through to the
  // system, without swallowing Back while a tapped agent or other forward navigation loads.
  const leavingBackTo = signal("");
  effect(() => {
    const path = currentPath();
    const target = untracked(leavingBackTo);
    if (target && path !== target) leavingBackTo.set("");
  });
  const canGoBack = () => {
    const path = currentPath();
    if (path === "/overview") return Boolean(previousHistoryLocation());
    return leavingBackTo() !== "" && path === leavingBackTo();
  };
  function back() {
    if (untracked(currentPath) !== "/overview") return;
    batch(() => {
      if (goBack()) {
        const next = untracked(currentPath);
        if (next !== "/overview") leavingBackTo.set(next);
        return;
      }
      const prev = previousHistoryLocation();
      if (prev) {
        void goBackTo(prev);
        const next = untracked(currentPath);
        if (next !== "/overview") leavingBackTo.set(next);
      } else {
        stepBackInBrowser();
      }
    });
  }
  onSystemBack(canGoBack, back);

  const endpointRows = computed(() => overviewRows(endpointState.items));
  const controller = () => endpointRows().find((item) => item.local) || null;
  const controllerSettingsLocation = () => {
    const local = controller();
    return local ? locationOf(endpointRoutePath(local.endpoint_ref, "/settings/console"), { add: "agent" }) : "";
  };

  /* ---------- live readings ---------- */

  async function loadReadouts() {
    const targets = untracked(endpointRows).filter((item) => item.connected);
    const results = await Promise.all(
      targets.map(async (item) => {
        const [overview, usage] = await Promise.allSettled([
          runtimeApiFetchForEndpoint(item.endpoint_ref, "/overview"),
          runtimeApiFetchForEndpoint(item.endpoint_ref, "/stats/llm/usage"),
        ]);
        return [
          item.endpoint_ref,
          summarizeAgentReadout(
            overview.status === "fulfilled" ? overview.value : null,
            usage.status === "fulfilled" ? usage.value : null,
          ),
        ] as const;
      }),
    );
    readouts.set(new Map(results));
  }

  const readoutFor = (item: EndpointRow): Readout | null => {
    const readout = item.connected ? readouts().get(item.endpoint_ref) : null;
    if (!readout) return null;
    const rate = readout.cacheRate;
    return {
      model: readout.model,
      cost: readout.cost === null ? "—" : formatCompactCost(readout.cost, readout.currency),
      costExact: readout.cost === null ? "" : formatExactCost(readout.cost, readout.currency),
      requests: readout.requests === null ? "—" : readout.requests.toLocaleString(),
      tokens:
        readout.tokens === null
          ? "—"
          : new Intl.NumberFormat(currentLocale(), { notation: "compact", maximumFractionDigits: 2 }).format(readout.tokens),
      tokensExact: readout.tokens === null ? "" : readout.tokens.toLocaleString(),
      uptime: readout.uptime || "—",
      cache:
        rate === null
          ? null
          : { percent: `${Math.round(rate * 100)}%`, lit: Math.round(rate * METER_SEGMENTS), value: Math.round(rate * 100) },
      channels: readout.channels.map((key: string) => ({ key, logo: CHANNEL_LOGOS[key], title: t(`endpoint_channel_${key}`) })),
    };
  };

  async function load(options: { force?: boolean } = {}) {
    if (untracked(loading)) return;
    batch(() => {
      loading.set(true);
      err.set("");
    });
    try {
      if (options.force === true) {
        await loadEndpoints();
      } else {
        await ensureEndpointsLoaded();
      }
    } catch (error) {
      err.set((error as Error)?.message || t("msg_load_failed"));
    } finally {
      loading.set(false);
    }
    void loadReadouts().catch((error: Error) => console.warn("overview readouts:", error?.message || error));
  }

  function toggleAddresses() {
    const next = !untracked(showAddresses);
    showAddresses.set(next);
    localStore.setItem(SHOW_ADDRESSES_STORAGE_KEY, String(next));
  }

  effect(() => untracked(() => void load()));
  const timer = setInterval(() => void load({ force: true }), REFRESH_MS);
  cleanup(() => clearInterval(timer));

  /* ---------- the connection map ---------- */

  let mapRef: ViewRef | undefined;
  const portraits = new Map<string, ViewRef>();
  const connections = signal<Connection[]>([]);
  let measureSeq = 0;
  let measureQueued = false;
  let disposed = false;
  cleanup(() => {
    disposed = true;
  });

  // While the page is hidden (a background tab, a headless capture) the browser runs no animation
  // frames, and the web runtime steps animated values only at their deadlines: an entrance on an
  // animated value is caught part-way and stays there until the page shows again (the overview
  // read ~25% opaque, its lower nodes nearly invisible). So the nodes fade in with a style
  // transition (a CSS transition on the web, which runs on the clock, not on frames), and the
  // lines, which a canvas draws from animated values, are set to drawn once they should be: a
  // timer runs in a hidden page too, and a canvas redraws on `set` without a frame.
  const still = () => untracked(reduceMotion);
  const landTimers: ReturnType<typeof setTimeout>[] = [];
  cleanup(() => landTimers.forEach((id) => clearTimeout(id)));
  function landAt(value: AnimatedValue, to: number, afterMs: number) {
    landTimers.push(
      setTimeout(() => {
        if (!disposed) value.set(to);
      }, afterMs + 60),
    );
  }

  async function updateConnections() {
    measureQueued = false;
    if (disposed) return;
    const seq = ++measureSeq;
    const rows = untracked(endpointRows);
    const local = rows.find((item) => item.local);
    const controllerPortrait = local ? portraits.get(local.endpoint_ref) : undefined;
    const map = mapRef ? await mapRef.measure() : null;
    if (!map || !local || !controllerPortrait) {
      if (seq === measureSeq) connections.set([]);
      return;
    }
    const others: { endpoint_ref: string; connected: boolean; pending: boolean; add: boolean }[] = [
      ...rows.filter((item) => !item.local).map((item) => ({ ...item, add: false })),
      { endpoint_ref: ADD_KEY, connected: false, pending: false, add: true },
    ];
    const source = await controllerPortrait.measure();
    const measured = await Promise.all(others.map((item) => portraits.get(item.endpoint_ref)?.measure() ?? null));
    if (seq !== measureSeq || !source || disposed) return;
    const origin = map.pagePosition;
    const targets: Target[] = [];
    others.forEach((item, index) => {
      const box = measured[index];
      if (!box) return;
      const { width, height } = box.bounds.size;
      targets.push({
        endpoint_ref: item.endpoint_ref,
        connected: item.connected,
        pending: item.pending,
        add: item.add,
        x: box.pagePosition.x + width / 2 - origin.x,
        y: box.pagePosition.y - origin.y - 8,
        portraitY: box.pagePosition.y + height / 2 - origin.y,
        radius: width / 2 + 5,
      });
    });
    const { width, height } = source.bounds.size;
    connections.set(
      layoutConnections(
        { x: source.pagePosition.x + width / 2 - origin.x, y: source.pagePosition.y + height - origin.y + 10 },
        targets,
      ),
    );
  }

  function queueConnections() {
    if (measureQueued) return;
    measureQueued = true;
    setTimeout(() => void updateConnections(), 0);
  }

  // Readouts arrive after the first layout and can move the console's portrait.
  effect(() => {
    void endpointRows();
    void readouts();
    untracked(queueConnections);
  });

  const activeKey = () => hovered() || focused();

  // Each line keeps its animated values while it stays: the draw-in plays once, the traffic loops.
  const motions = new Map<string, LineMotion>();
  function motionFor(key: string, index: number): LineMotion {
    let motion = motions.get(key);
    if (!motion) {
      motion = { plot: createAnimatedValue(0), phase: createAnimatedValue(0), started: false };
      motions.set(key, motion);
    }
    if (!motion.started) {
      motion.started = true;
      if (still()) {
        motion.plot.set(1);
      } else {
        void motion.plot.timing(1, {
          duration: PLOT_MS,
          delay: PLOT_START_MS + index * PLOT_STEP_MS,
          easing: Easing.bezier(0.55, 0, 0.25, 1),
        });
        landAt(motion.plot, 1, PLOT_START_MS + index * PLOT_STEP_MS + PLOT_MS);

        // Traffic starts once the lines are drawn; each line's pulse runs a little behind the last.
        void motion.phase.keyframes([0, 1], {
          duration: TRAFFIC_PERIOD_MS,
          delay: TRAFFIC_START_MS + ((index * 450) % TRAFFIC_PERIOD_MS),
          easing: Easing.linear,
          iterations: "infinite",
        });
      }
    }
    return motion;
  }
  cleanup(() => {
    for (const motion of motions.values()) {
      void motion.plot.stop();
      void motion.phase.stop();
    }
  });

  function drawConnections(cx: CanvasRenderingContext2D) {
    const list = connections();
    const active = activeKey();
    // Vue: lines are the accent 30% into the page; pending ones the orange 65%.
    const accent = color("primary");
    const paper = color("background");
    const soft = mix(accent, 0.3, paper);
    const offline = color("muted-foreground");
    const pending = mix(color("warn"), 0.65, paper);

    list.forEach((connection, index) => {
      const motion = motionFor(connection.endpoint_ref, index);
      const path = new Path2D(connection.path);
      cx.save();
      cx.lineCap = "round";
      cx.lineJoin = "round";
      if (connection.add || (!connection.connected && !connection.pending)) {
        // Dashed lines keep their own dash pattern: they fade in instead.
        cx.globalAlpha = motion.plot;
        cx.strokeStyle = connection.add ? soft : offline;
        cx.lineWidth = connection.add ? 1.5 : 1;
        cx.setLineDash(connection.add ? [4, 6] : [3, 6]);
      } else if (connection.pending) {
        cx.globalAlpha = motion.plot;
        cx.strokeStyle = pending;
        cx.lineWidth = 1.5;
        cx.setLineDash([2, 5]);
      } else {
        cx.strokeStyle = soft;
        cx.lineWidth = 1.5;
        cx.setLineDash([connection.length, connection.length]);
        cx.lineDashOffset = motion.plot.interpolate({ inputRange: [0, 1], outputRange: [connection.length, 0] });
      }
      cx.stroke(path);
      cx.restore();
    });
    const highlighted = list.find((connection) => (connection.connected || connection.add) && connection.endpoint_ref === active);
    if (highlighted) {
      cx.save();
      cx.lineCap = "round";
      cx.lineJoin = "round";
      cx.strokeStyle = accent;
      cx.lineWidth = 1.5;
      if (highlighted.add) cx.setLineDash([4, 6]);
      cx.stroke(new Path2D(highlighted.path));
      cx.restore();
    }
    if (untracked(reduceMotion)) return;
    list.forEach((connection, index) => {
      if (!connection.connected) return;
      const motion = motionFor(connection.endpoint_ref, index);
      const path = new Path2D(connection.path);
      // A tapered pulse runs from the console to the agent, fading in and out at the ends.
      const visible: AnimatedNode = motion.phase.interpolate({ inputRange: [0, 0.05, 0.95, 1], outputRange: [0, 1, 1, 0] });
      for (let part = 1; part <= 6; part += 1) {
        const pulse = 19 - part * 3;
        cx.save();
        cx.lineCap = "round";
        cx.lineJoin = "round";
        cx.strokeStyle = accent;
        cx.lineWidth = 0.4 + part * 0.6;
        cx.globalAlpha = visible.mul(part / 6);
        cx.setLineDash([pulse, connection.length]);
        cx.lineDashOffset = motion.phase.interpolate({
          inputRange: [0, 1],
          outputRange: [pulse / 2, pulse / 2 - connection.length],
        });
        cx.stroke(path);
        cx.restore();
      }
      // Its arrival rings round the agent's portrait.
      cx.save();
      cx.strokeStyle = accent;
      cx.lineWidth = 1;
      cx.globalAlpha = motion.phase.interpolate({ inputRange: [0, 0.28, 1], outputRange: [0.5, 0, 0] });
      cx.beginPath();
      cx.arc(
        connection.x,
        connection.portraitY,
        motion.phase.interpolate({
          inputRange: [0, 0.28, 1],
          outputRange: [connection.radius * 0.96, connection.radius * 1.16, connection.radius * 1.16],
        }),
        0,
        Math.PI * 2,
      );
      cx.stroke();
      cx.restore();
    });
  }

  /* ---------- the nodes ---------- */

  const portraitRef = (key: string) => (node: ViewRef) => {
    portraits.set(key, node);
  };

  function Portrait(props: { row: EndpointRow; size: number }) {
    const src = () => (props.row.profile_image_url && !failedProfileImages()[props.row.profile_image_url] ? props.row.profile_image_url : null);
    const offline = () => !props.row.connected && !props.row.pending;
    return (
      <View ref={portraitRef(props.row.endpoint_ref)} class="relative rounded-full">
        {/* The status mark sits in a notch cut out of the profile image, 2pt clear of it (the mark's 13pt
            box, rounded 3, at the lower right 2pt up), rather than on a plate painted over it. */}
        <CutoutProfileImage
          size={props.size}
          src={src()}
          paint={paintLogo}
          background={token("card") as string}
          notch={{ x: props.size - 13, y: props.size - 15, w: 13, h: 13, radius: 3 }}
          onError={() => {
            if (props.row.profile_image_url) failedProfileImages.update((map) => ({ ...map, [props.row.profile_image_url]: true }));
          }}
          style={{ filter: offline() ? "grayscale(1)" : undefined, opacity: offline() ? 0.65 : 1 }}
        />
        <View
          role="image"
          accessibilityLabel={props.row.statusLabel}
          tooltip={
            <Tip text={props.row.statusLabel} />
          }
          class="absolute bottom-0.5 right-0 items-center justify-center"
          style={{ width: 13, height: 13 }}
        >
          <View
            class={`size-2.25 rounded-[1px] border ${
              props.row.connected
                ? "border-info bg-info"
                : props.row.pending
                  ? "border-dashed border-status-pending"
                  : "border-status-off"
            }`}
          />
        </View>
      </View>
    );
  }

  function Identity(props: { row: EndpointRow }) {
    const titleMasked = () => !showAddresses() && props.row.maskTitle;
    const detailMasked = () => !showAddresses() && props.row.maskDetail;
    return (
      <View class="w-full items-center gap-1.5">
        <Private
          masked={titleMasked()}
          text={props.row.title}
          class={`text-center text-base text-(--text-base) font-semibold ${props.row.connected || props.row.pending ? "text-foreground" : "text-subtle"}`}
        />
        <If when={props.row.detail}>
          <Private masked={detailMasked()} text={props.row.detail} class={`text-center text-xs text-(--text-xs) ${props.row.local ? "text-primary" : "text-subtle"}`} />
        </If>
      </View>
    );
  }

  /** An address that blurs while addresses are hidden (Vue .is-private / .is-masked: filter
   * blur(6px), transitioned over 240ms). Filters don't transition in nsh, so a sharp copy and a
   * blurred one cross-fade on opacity. Outside the web nothing draws a blur, so there the masked
   * copy is a soft smear of the text's colour over the text's box instead (the text stays hidden). */
  function Private(props: { masked: boolean; text: string; class: string }) {
    const fade = { transitionProperty: "opacity", transitionDuration: 240, transitionTimingFunction: NODE_EASE } as const;
    return (
      <View class="relative max-w-full">
        <Text class={props.class} accessibilityElementsHidden={props.masked} style={{ ...fade, opacity: props.masked ? 0 : 1 }}>
          {props.text}
        </Text>
        <View accessibilityElementsHidden class="absolute inset-0" style={{ ...fade, opacity: props.masked ? 1 : 0, pointerEvents: "none" }}>
          <If
            when={CAN_BLUR}
            else={
              <View class="flex-1 items-center justify-center px-0.5">
                <View class={`h-[58%] w-full rounded-full opacity-25 ${SMEAR[/text-(foreground|subtle|primary)/.exec(props.class)?.[1] ?? "subtle"]}`} />
              </View>
            }
          >
            <Text class={props.class} style={{ filter: "blur(6px)" }}>
              {props.text}
            </Text>
          </If>
        </View>
      </View>
    );
  }

  function SpecRow(props: { label: string; value: string; exact?: string }) {
    return (
      <View
        class="flex-row items-end"
        tooltip={
          props.exact ? (
            <Tip text={props.exact} />
          ) : undefined
        }
      >
        <Text class="pr-1.25 font-mono text-(--text-11) uppercase leading-(--leading-15-4) tracking-[0.12em] text-muted-foreground">{props.label}</Text>
        <View class="mb-1 flex-1 border-b border-dotted border-muted-foreground/55" style={{ minWidth: 8 }} />
        <View class="pl-1.25">
          <RollingNumber value={props.value} class="font-mono text-(--text-11) leading-(--leading-15-4) text-foreground" />
        </View>
      </View>
    );
  }

  function ReadoutCard(props: { readout: Readout; leader: "top" | "left"; short?: boolean }) {
    return (
      <View class={`relative w-full ${CARD_CORNERS} border border-line-soft bg-card`} testID="overview-readout">
        <View
          accessibilityElementsHidden
          class={
            props.leader === "top"
              ? "absolute -top-3.75 left-1/2 h-3.5 border-l border-dashed border-line"
              : props.short
                ? "absolute bottom-10 -left-4.25 w-4 border-t border-dashed border-line"
                : "absolute bottom-10 -left-6.25 w-6 border-t border-dashed border-line"
          }
        />
        <View class="flex-row items-center gap-1.75 border-b border-line-soft px-2 py-1.5">
          <View class="size-1.5 rounded-[1px] bg-ink" />
          <If when={props.readout.model}>
            <View
              class="shrink flex-row gap-1"
              tooltip={
                <Tip text={props.readout.model} />
              }
            >
              <Text class="font-mono text-(--text-11) leading-(--leading-14-3) text-ink opacity-55">[</Text>
              <Text class="shrink font-mono text-(--text-11) leading-(--leading-14-3) text-foreground line-clamp-1">{props.readout.model}</Text>
              <Text class="font-mono text-(--text-11) leading-(--leading-14-3) text-ink opacity-55">]</Text>
            </View>
          </If>
          <View class="ml-auto flex-row gap-1">
            <Each of={props.readout.channels} key={(channel) => channel.key}>
              {(channel) => (
                <If when={channel().logo}>
                  <Image class="overflow-hidden"
                    src={channel().logo}
                    accessibilityLabel={channel().title}
                    tooltip={
                      <Tip text={channel().title} />
                    }
                    style={{ width: 12, height: 12 }}
                  />
                </If>
              )}
            </Each>
          </View>
        </View>
        <View class="gap-0.75 px-2 pb-1.75 pt-2">
          <SpecRow label={t("overview_readout_cost")} value={props.readout.cost} exact={props.readout.costExact} />
          <SpecRow label={t("overview_readout_requests")} value={props.readout.requests} />
          <SpecRow label={t("overview_readout_tokens")} value={props.readout.tokens} exact={props.readout.tokensExact} />
          <SpecRow label={t("overview_readout_uptime_label")} value={props.readout.uptime} />
        </View>
        <If when={props.readout.cache}>
          {(cache) => (
            <View
              role="progressbar"
              accessibilityLabel={t("overview_readout_cache")}
              accessibilityValue={{ min: 0, max: 100, now: cache().value }}
              tooltip={
                <Tip text={t("overview_readout_cache_hint")} />
              }
              class="flex-row items-center gap-1.5 border-t border-line-soft px-2 pb-2 pt-1.75"
            >
              <Text class="font-mono text-(--text-11) uppercase leading-(--leading-15-4) tracking-[0.12em] text-muted-foreground">{t("overview_readout_cache")}</Text>
              <View class="flex-1 flex-row gap-0.5" style={{ height: 7 }} accessibilityElementsHidden>
                <Each of={Array.from({ length: METER_SEGMENTS }, (_, i) => i + 1)}>
                  {(segment) => <View class={`flex-1 ${segment() <= cache().lit ? "bg-primary" : "bg-line-soft"}`} />}
                </Each>
              </View>
              <RollingNumber value={cache().percent} class="font-mono text-(--text-11) leading-(--leading-15-4) text-foreground" />
            </View>
          )}
        </If>
      </View>
    );
  }

  /** The press target of a node: portrait and identity; a plain node when it cannot be opened. */
  function NodeLink(props: { row: EndpointRow }) {
    const label = () => (!showAddresses() && props.row.maskTitle ? t("overview_address_hidden") : props.row.title);
    const open = () => {
      if (props.row.route) void navigate(props.row.route);
    };
    return (
      <View
        role={props.row.connected ? "link" : undefined}
        accessibilityLabel={label()}
        accessibilityState={props.row.connected ? undefined : { disabled: true }}
        onPress={props.row.connected ? open : undefined}
        focusable={props.row.connected}
        onFocus={() => focused.set(props.row.endpoint_ref)}
        onBlur={() => focused.set("")}
        onMouseEnter={() => hovered.set(props.row.endpoint_ref)}
        onMouseLeave={() => hovered.set("")}
        testID={`overview-node-${props.row.endpoint_ref}`}
        class={`items-center gap-4 ${CARD_CORNERS} px-2 py-4 ${props.row.local ? "flex-col-reverse" : ""} ${props.row.connected ? "group" : ""}`}
        style={{ cursor: props.row.connected ? "pointer" : "default" }}
      >
        <If
          when={props.row.local}
          else={
            // Vue's outline: 2px, 5px clear of the profile image, taking no room (hence the negative margin).
            <View
              class={`-m-1.75 rounded-full border-2 border-transparent p-1.25 transition-colors duration-150 ${
                props.row.connected ? "group-hover:border-primary group-focus:border-primary group-active:border-primary" : ""
              }`}
            >
              <Portrait row={props.row} size={72} />
            </View>
          }
        >
          {/* The console: a pale ring 5px clear of the profile image and an accent ring 9px out. */}
          <View class="-m-2.25 rounded-full border border-primary p-0.5">
            <View class="rounded-full border border-primary/35 p-1.25">
              <Portrait row={props.row} size={80} />
            </View>
          </View>
        </If>
        <Identity row={props.row} />
      </View>
    );
  }

  /**
   * The nodes come in one after another, opacity only (the connection lines are measured from the
   * nodes' positions, so they must not move): Vue's overview-node-in, 420ms, 110ms apart. The
   * style starts at 0 and turns to 1 a moment after the node is laid out, which the transition
   * (with the node's delay) carries; reduced motion starts at 1.
   */
  function nodeEntrance(index: number) {
    const shown = signal(still());
    if (!still()) landTimers.push(setTimeout(() => shown.set(true), 32));
    return () => ({
      opacity: shown() ? 1 : 0,
      transitionProperty: "opacity",
      transitionDuration: still() ? 0 : NODE_IN_MS,
      transitionDelay: still() ? 0 : index * NODE_STEP_MS,
      transitionTimingFunction: NODE_EASE,
    });
  }

  // Vue's row gap: clamp(48px, 7vw, 80px).
  const rowGap = () => Math.min(80, Math.max(48, Math.round(windowSize().width * 0.07)));
  // Too narrow for a centred portrait with the card beside it: the two sit side by side as a pair.
  const narrow = () => windowSize().width <= 600;
  // Enlarged, a readout needs a row of its own on a phone: the nodes and their cards lie one under another.
  const stacked = () => textEnlarged() && isMobile();
  /** A node's and a readout's width, with the text in it. */
  const nodeStyle = () => ({ width: 208 * Math.max(1, textScale()), maxWidth: stacked() ? ("100%" as const) : ("45%" as const) });

  /** A node, with its readout below it, or beside it for the console. */
  function Node(props: { row: EndpointRow; index: number }) {
    const entrance = nodeEntrance(untracked(() => props.index));
    return (
      <If
        when={props.row.local}
        else={
          <View
            style={{ ...entrance(), ...nodeStyle() }}
            onLayout={queueConnections}
            testID={`overview-item-${props.row.endpoint_ref}`}
          >
            <NodeLink row={props.row} />
            <If when={readoutFor(props.row)}>{(readout) => <ReadoutCard readout={readout()} leader="top" />}</If>
          </View>
        }
      >
        <View
          class={`w-full ${stacked() ? "items-center" : `flex-row items-end justify-center ${narrow() ? "gap-4" : "gap-6"}`}`}
          style={entrance()}
          onLayout={queueConnections}
          testID={`overview-item-${props.row.endpoint_ref}`}
        >
          <If when={!narrow() && !stacked()}>
            <View class="flex-1" />
          </If>
          <View style={{ maxWidth: stacked() ? "100%" : 192 }}>
            <NodeLink row={props.row} />
          </View>
          <View
            testID={stacked() ? "overview-console-below" : "overview-console-beside"}
            class={stacked() ? "max-w-full" : narrow() ? "shrink items-start" : "flex-1 items-start"}
            style={narrow() && !stacked() ? { flexBasis: 208 } : undefined}
          >
            <If when={readoutFor(props.row)}>
              {(readout) => (
                <View style={{ ...nodeStyle(), maxWidth: "100%" }}>
                  <ReadoutCard readout={readout()} leader={stacked() ? "top" : "left"} short={narrow()} />
                </View>
              )}
            </If>
          </View>
        </View>
      </If>
    );
  }

  function AddNode(props: { index: number }) {
    const entrance = nodeEntrance(untracked(() => props.index));

    return (
      <View style={{ ...entrance(), ...nodeStyle() }} onLayout={queueConnections}>
        <View
          role="link"
          accessibilityLabel={t("overview_add_console")}
          onPress={() => void navigate(controllerSettingsLocation())}
          focusable
          onFocus={() => focused.set(ADD_KEY)}
          onBlur={() => focused.set("")}
          onMouseEnter={() => hovered.set(ADD_KEY)}
          onMouseLeave={() => hovered.set("")}
          testID="overview-add"
          class={`group items-center gap-4 ${CARD_CORNERS} px-2 py-4`}
          style={{ cursor: "pointer" }}
        >
          <View class="-m-1.75 rounded-full border-2 border-transparent p-1.25 transition-colors duration-150 group-hover:border-primary group-focus:border-primary">
            <View
              ref={portraitRef(ADD_KEY)}
              class="items-center justify-center rounded-full border-[1.5px] border-dashed border-primary bg-secondary"
              style={{ width: 72, height: 72 }}
            >
              <Icon name="PhPlus" size={28} color="primary" />
            </View>
          </View>
          <View class="w-full items-center gap-1.5">
            <Text class="text-center text-base text-(--text-base) font-semibold text-foreground group-hover:text-primary">
              {t("overview_add_console")}
            </Text>
            <Text class="text-center text-xs text-(--text-xs) text-subtle">{t("overview_add_console_hint")}</Text>
          </View>
        </View>
      </View>
    );
  }

  return (
    <View class="relative flex-1" testID="overview-page">
      <Scroll class="flex-1" contentClass="grow items-center justify-center px-6 pb-16 pt-16">
        <Text role="header" class="absolute size-px overflow-hidden opacity-0">
          {t("nav_overview")}
        </Text>
        <If when={loading() && endpointRows().length === 0}>
          <ProgressBar indeterminate class="w-full max-w-md" label={t("nav_overview")} />
        </If>
        <If
          when={endpointRows().length > 0}
          else={
            <If when={!loading() && !err()}>
              <Text class="text-center text-base text-(--text-base) text-subtle" testID="overview-empty">
                {t("no_endpoints")}
              </Text>
            </If>
          }
        >
          <View
            ref={(node: ViewRef) => {
              mapRef = node;
            }}
            class="relative w-full"
            style={{ maxWidth: 1152 }}
            onLayout={queueConnections}
          >
            <If when={connections().length > 0}>
              <Canvas
                class="absolute inset-0"
                accessibilityElementsHidden
                style={{ pointerEvents: "none" }}
                draw={(cx) => drawConnections(cx)}
              />
            </If>
            <View
              class="flex-row flex-wrap justify-center px-6"
              style={{ rowGap: rowGap(), columnGap: 24 }}

              testID="overview-endpoints"
            >
              <Each of={endpointRows()} key={(row) => row.endpoint_ref}>
                {(row, index) => <Node row={row()} index={index()} />}
              </Each>
              <If when={controller()}>
                <AddNode index={endpointRows().length} />
              </If>
            </View>
          </View>
        </If>
      </Scroll>
      <View
        class="absolute"
        style={{ left: isMobile() ? PHONE_BAR_SIDE : 20, top: isMobile() ? PHONE_BAR_TOP : 12 }}
      >
        <BackButton title={t("overview_back")} onPress={back} testID="overview-back" />
      </View>
      <If when={endpointRows().length > 0}>
        <View
          class="absolute"
          style={{ right: isMobile() ? PHONE_BAR_SIDE : 20, top: isMobile() ? PHONE_BAR_TOP : 12 }}
        >
          <Button
            variant="plain"
            size="md"
            iconOnly
            icon={showAddresses() ? "PhEye" : "PhEyeSlash"}
            title={t(showAddresses() ? "overview_hide_addresses" : "overview_show_addresses")}
            selected={showAddresses()}
            testID="overview-address-toggle"
            onPress={toggleAddresses}
          />
        </View>
      </If>
    </View>
  );
}

// PluginLogo renders a plugin's validated square logo (a rounded square, or a circle where the
// caller asks for one: a Canvas tab) fetched from GET /plugins/logo through the
// Console's authenticated download proxy, with a bounded LRU cache cleared on logout and a
// PhPuzzlePiece fallback shown until the image decodes (or whenever it is absent or fails).
import { Buffer } from "buffer";
import type { JSX } from "nsh";
import { cleanup, computed, effect, platform, signal, untracked, View } from "nsh";
import { cornersClass, fittingRadius, RADIUS } from "../corners";
import { Icon } from "../ui";
import { createImageUse, ImageOf, type ImageSource } from "../shared/usableImage";
import { runtimeApiDownloadForEndpoint } from "../../lib/core/context.js";

export interface PluginLogoProps {
  /** Endpoint that owns the plugin (logo is fetched through /api/proxy/download). */
  endpointRef: string;
  /** Installed plugin name (used when `previewId` is not set). */
  name?: string;
  /** Active install preview ID (takes precedence over `name` when set). */
  previewId?: string;
  /** Content hash reported in plugin metadata (`logo_hash`); empty skips fetching. */
  logoHash?: string;
  /** Side length in points (default 32). */
  size?: number;
  /**
   * The plate's shape: a rounded square (the default, everywhere but a Canvas tab) or a circle (a
   * Canvas tab, whose circle the logo fills).
   */
  shape?: PluginLogoShape;
  /**
   * Optional caller-controlled fallback element. On a square, the plate (`bg-logo border
   * border-line`) appears only once the image is usable, so the fallback stands bare until then. On
   * a circle the round `bg-logo` plate is always there, under the fallback (a Canvas tab's 16pt
   * PhPuzzlePiece in `logo-foreground`) and then under the image: nothing changes shape when the
   * image arrives.
   */
  fallback?: JSX.Element;
  /** Optional layout callback for parent layout probes (e.g. HeadTabs). */
  onLayout?: (event: any) => void;
  /**
   * Extra style for the logo's root view, over its size: how a caller quiets the whole logo, its
   * fallback glyph included (an unselected Canvas tab's grayscale and opacity).
   */
  style?: Record<string, unknown>;
  class?: string;
  testID?: string;
}

export type PluginLogoShape = "square" | "circle";

/**
 * The corners of a logo's plate, image clip and hairline: a circle's are fully round (and not a
 * squircle's), a square's the control radius fitted to its side.
 */
export function pluginLogoCornersClass(shape: PluginLogoShape | undefined, size: number): string {
  return shape === "circle" ? "rounded-full" : cornersClass(fittingRadius(RADIUS.control, size));
}

const CACHE_LIMIT = 200;
// endpointRef + "\u0000" + (p:<previewId> | n:<name>) + "\u0000" + logoHash -> object/data URL, oldest first.
const downloaded = new Map<string, string>();
// Keys whose last download failed to decode: next fetch bypasses browser cache.
const broken = new Set<string>();

async function blobToURL(blob: Blob): Promise<string> {
  if (platform.os === "web") return URL.createObjectURL(blob);
  return `data:${blob.type || "image/png"};base64,${Buffer.from(await blob.arrayBuffer()).toString("base64")}`;
}

function release(url: string) {
  if (url.startsWith("blob:")) URL.revokeObjectURL(url);
}

function remember(key: string, url: string) {
  downloaded.delete(key);
  downloaded.set(key, url);
  while (downloaded.size > CACHE_LIMIT) {
    const oldest = downloaded.keys().next().value as string;
    const stale = downloaded.get(oldest);
    downloaded.delete(oldest);
    if (stale) release(stale);
  }
}

function forget(key: string, url: ImageSource) {
  if (!key || downloaded.get(key) !== url) return;
  downloaded.delete(key);
  broken.add(key);
  release(String(url));
}

/** Releases all cached plugin logo URLs and clears failure state (called on session logout). */
export function clearPluginLogoCache() {
  for (const url of downloaded.values()) release(url);
  downloaded.clear();
  broken.clear();
}

export function PluginLogo(props: PluginLogoProps) {
  const source = signal({ key: "", url: "" });
  let requestID = 0;

  const endpoint = computed(() => String(props.endpointRef || "").trim());
  const hash = computed(() => String(props.logoHash || "").trim());
  const previewId = computed(() => String(props.previewId || "").trim());
  const pluginName = computed(() => String(props.name || "").trim());

  const logoPath = computed(() => {
    const v = hash();
    if (!v) return "";
    const pid = previewId();
    if (pid) return `/plugins/logo?preview_id=${encodeURIComponent(pid)}&v=${encodeURIComponent(v)}`;
    const name = pluginName();
    if (name) return `/plugins/logo?name=${encodeURIComponent(name)}&v=${encodeURIComponent(v)}`;
    return "";
  });

  const downloadKey = computed(() => {
    const ep = endpoint();
    const v = hash();
    if (!ep || !v) return "";
    const pid = previewId();
    if (pid) return `${ep}\u0000p:${pid}\u0000${v}`;
    const name = pluginName();
    if (name) return `${ep}\u0000n:${name}\u0000${v}`;
    return "";
  });

  const image = createImageUse(
    () => (downloadKey() && source().key === downloadKey() ? source().url : ""),
    {
      scope: downloadKey,
      onFailed: (src) => forget(untracked(source).key, src),
    },
  );
  const loaded = () => Boolean(image.usable());
  const dimension = () => props.size ?? 32;
  const circle = () => props.shape === "circle";
  const corners = () => pluginLogoCornersClass(props.shape, dimension());
  const fillClass = () => `${corners()} bg-logo overflow-hidden`;
  const hairlineClass = () => `absolute left-0 top-0 ${corners()} border border-line`;
  const defaultFallbackSize = () => Math.max(12, Math.round(dimension() * 0.5));
  const imageTestID = () => (props.testID ? `${props.testID}-image` : undefined);

  async function load(key: string, endpointRef: string, path: string, ticket: number) {
    const cached = downloaded.get(key);
    if (cached) {
      // Refresh LRU order on hit.
      downloaded.delete(key);
      downloaded.set(key, cached);
      source.set({ key, url: cached });
      return;
    }
    try {
      const blob = (await runtimeApiDownloadForEndpoint(endpointRef, path, { cache: broken.has(key) ? "reload" : "force-cache" })) as Blob;
      if (!(blob?.size > 0)) throw new Error("the plugin logo is empty");
      broken.delete(key);
      const url = await blobToURL(blob);
      remember(key, url);
      if (ticket === requestID) source.set({ key, url });
    } catch (error) {
      if (ticket === requestID) console.warn("plugin logo", path, (error as Error)?.message);
    }
  }

  effect(() => {
    const key = downloadKey();
    const ep = endpoint();
    const path = logoPath();
    untracked(() => {
      requestID += 1;
      source.set({ key: "", url: "" });
      if (key && ep && path) void load(key, ep, path, requestID);
    });
  });
  cleanup(() => {
    requestID += 1;
  });

  if (props.fallback !== undefined) {
    return (
      <View
        testID={props.testID}
        accessibilityElementsHidden
        onLayout={props.onLayout}
        // A circle's plate is the container's own, so the fallback sits on it and the image over it.
        class={`relative shrink-0 items-center justify-center ${circle() ? fillClass() : ""} ${props.class ?? ""}`}
        style={{ width: dimension(), height: dimension(), minWidth: dimension(), ...(props.style ?? {}) }}
      >
        <If when={!loaded()}>{props.fallback}</If>
        <View
          class={circle() ? `${corners()} overflow-hidden` : loaded() ? fillClass() : "overflow-hidden"}
          style={{ position: "absolute", left: 0, top: 0, width: dimension(), height: dimension(), pointerEvents: "none" }}
        >
          <ImageOf use={image} testID={imageTestID()} class="absolute left-0 top-0" style={{ width: dimension(), height: dimension(), objectFit: "cover" }} />
          <If when={loaded()}>
            <View accessibilityElementsHidden class={hairlineClass()} style={{ width: dimension(), height: dimension(), pointerEvents: "none" }} />
          </If>
        </View>
      </View>
    );
  }

  return (
    <View
      testID={props.testID}
      accessibilityElementsHidden
      onLayout={props.onLayout}
      class={`relative shrink-0 items-center justify-center ${fillClass()} ${props.class ?? ""}`}
      style={{ width: dimension(), height: dimension(), minWidth: dimension(), ...(props.style ?? {}) }}
    >
      <If when={!loaded()}>
        <Icon name="PhPuzzlePiece" size={defaultFallbackSize()} color="logo-foreground" />
      </If>
      <ImageOf use={image} testID={imageTestID()} class="absolute left-0 top-0" style={{ width: dimension(), height: dimension(), objectFit: "cover" }} />
      <View accessibilityElementsHidden class={hairlineClass()} style={{ width: dimension(), height: dimension(), pointerEvents: "none" }} />
    </View>
  );
}

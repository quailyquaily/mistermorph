// Whether a profile image's image can be shown. Its URL does not say, nor does a download that answered:
// the image may not load, its bytes may not be an image, or a broken one. So a profile image keeps its
// default until a view has decoded the image, and goes back to it when the image fails; each profile image
// keeps the default of its own (an initial, an empty disc, the app's logo), this only says when.
//
// The evidence is the `onLoad` of an Image: every native platform sends it once the picture is
// decoded, with its size. `Image.getSize` is no such evidence: natively it reads the size in the
// file's header, which a truncated or damaged file still has. Browsers decode late, so on the web
// `onLoad` too comes for a damaged PNG, which then paints nothing: there a picture is also drawn
// small offscreen once, and one that leaves the drawing empty is not usable.
import type { ImageAsset, StyleProp, ImageStyle } from "nsh";
import { cleanup, computed, Image, OffscreenCanvas, platform, signal, untracked } from "nsh";

export type ImageSource = string | ImageAsset;

/** An image that was decoded, and its size in pixels. */
export interface UsableImage {
  src: ImageSource;
  width: number;
  height: number;
}

/** One source's turn: what a view reports belongs to the turn it was made for. */
interface Attempt {
  id: number;
  src: ImageSource;
  scope: unknown;
}

export interface ImageUse {
  /** The image once it can be shown: null while it loads, when it failed, without a source. */
  usable: () => UsableImage | null;
  /** The source's turn, while it has not failed (the view that loads it, `ImageOf`). */
  attempt: () => Attempt | null;
  loaded: (attempt: Attempt, size: { width: number; height: number } | undefined) => void;
  failed: (attempt: Attempt) => void;
}

export interface ImageUseOptions {
  /** What the image belongs to, besides its URL: a change of it loads the same URL anew. */
  scope?: () => unknown;
  /** The current source cannot be shown. */
  onFailed?: (src: ImageSource) => void;
  /** The current source can be shown, from now on. */
  onUsable?: (image: UsableImage) => void;
}

/**
 * Follows `source`'s image. A change of the source (or of `scope`) starts again from the default;
 * what an earlier source still reports then changes nothing. Show it with `ImageOf`, or mount that
 * hidden where the picture is drawn another way.
 */
export function createImageUse(source: () => ImageSource | null | undefined, options: ImageUseOptions = {}): ImageUse {
  let last: Attempt | null = null;
  let id = 0;
  let gone = false;
  const settled = signal<{ id: number; image: UsableImage | null } | null>(null);
  cleanup(() => {
    gone = true;
  });

  const current = computed(() => {
    const value = source();
    const src = typeof value === "string" ? value.trim() : value;
    const scope = options.scope?.();
    if (!src) last = null;
    else if (!last || last.src !== src || last.scope !== scope) last = { id: ++id, src, scope };
    return last;
  });
  const result = computed(() => {
    const attempt = current();
    const at = settled();
    return attempt && at?.id === attempt.id ? at : null;
  });

  function settle(attempt: Attempt, image: UsableImage | null) {
    if (gone || untracked(current)?.id !== attempt.id) return;
    const was = untracked(result);
    // A failed source stays failed; a second load of a usable one is no news.
    if (was && (!was.image || image)) return;
    settled.set({ id: attempt.id, image });
    if (image) options.onUsable?.(image);
    else options.onFailed?.(attempt.src);
  }

  return {
    usable: () => result()?.image ?? null,
    attempt: () => {
      const at = result();
      return at && !at.image ? null : current();
    },
    loaded(attempt, size) {
      const width = Number(size?.width) || 0;
      const height = Number(size?.height) || 0;
      if (!(width > 0 && height > 0)) return settle(attempt, null);
      const image = { src: attempt.src, width, height };
      const src = attempt.src;
      if (!checksPaint(src)) return settle(attempt, image);
      void paints(src).then((ok) => settle(attempt, ok ? image : null));
    },
    failed: (attempt) => settle(attempt, null),
  };
}

/**
 * The image of `use`, see-through until it can be shown (a profile image that draws the picture itself
 * keeps it so: `hidden`) and gone once it failed. A new source is a new view, so an event on its way
 * from the last one cannot be taken for the new one's.
 */
export function ImageOf(props: { use: ImageUse; hidden?: boolean; class?: string; style?: StyleProp<ImageStyle>; accessibilityLabel?: string; opacity?: number; testID?: string }) {
  const turns = computed(() => {
    const attempt = props.use.attempt();
    return attempt ? [attempt] : [];
  });
  return (
    <Each of={turns()} key={(attempt) => attempt.id}>
      {(attempt) => {
        const mine = untracked(attempt);
        return (
          <Image
            src={mine.src}
            testID={props.testID}
            accessibilityLabel={props.accessibilityLabel}
            accessibilityElementsHidden={!props.accessibilityLabel}
            onLoad={(event) => props.use.loaded(mine, event.size)}
            onError={() => props.use.failed(mine)}
            class={`overflow-hidden ${props.class ?? ""}`}
            style={[props.style, { opacity: !props.hidden && props.use.usable() ? (props.opacity ?? 1) : 0 }]}
          />
        );
      }}
    </Each>
  );
}

/* ---------- what a browser paints ---------- */

const CHECK_SIZE = 16;
/** Renders at once (nsh takes 16 from an app in all). */
const CHECKS_AT_ONCE = 4;
const KNOWN_LIMIT = 200;
/** In-memory images known to paint, the oldest first. */
const known = new Set<string>();
let running = 0;
const waiting: (() => void)[] = [];

/** An image whose bytes the app holds; another server's cannot be read back without its leave. */
function checksPaint(src: ImageSource): src is string {
  return platform.os === "web" && typeof src === "string" && /^(data|blob):/i.test(src) && !known.has(src);
}

async function rendered(src?: string) {
  const canvas = new OffscreenCanvas(CHECK_SIZE, CHECK_SIZE);
  const cx = canvas.getContext("2d");
  if (src) cx.drawImage(src, 0, 0, CHECK_SIZE, CHECK_SIZE);
  const blob = await canvas.convertToBlob({ scale: 1 });
  return new Uint8Array(await blob.arrayBuffer());
}

let empty: Promise<Uint8Array> | null = null;

/** Whether drawing `src` leaves any mark. A check that cannot be made leaves the image its `onLoad`. */
async function paints(src: string) {
  if (running >= CHECKS_AT_ONCE) await new Promise<void>((resolve) => waiting.push(resolve));
  running += 1;
  try {
    empty ??= rendered();
    const [blank, drawn] = await Promise.all([empty, rendered(src)]);
    if (drawn.length === blank.length && drawn.every((byte, index) => byte === blank[index])) return false;
  } catch {
    empty = null;
    return true;
  } finally {
    running -= 1;
    waiting.shift()?.();
  }
  known.add(src);
  if (known.size > KNOWN_LIMIT) known.delete(known.values().next().value as string);
  return true;
}
